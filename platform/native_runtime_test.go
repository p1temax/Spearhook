package platform

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"
)

func nativeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if err := utils.InitEncryption("native-runtime-test-key"); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "native.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	config.DB = db
	t.Cleanup(ShutdownAll)
	return db
}

func nativeFreePort(t *testing.T) uint {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return uint(port)
}

func nativeCreateProject(t *testing.T, db *gorm.DB, name string, port uint, html string) models.Project {
	t.Helper()
	htmlPath := filepath.Join(t.TempDir(), name+".html")
	if err := os.WriteFile(htmlPath, []byte(html), 0644); err != nil {
		t.Fatal(err)
	}
	project := models.Project{
		Name:            name,
		RunMode:         models.ProjectRunModeLocal,
		FrontendRoute:   "/",
		ContainerRoute:  "/api/submit",
		HtmlFilePath:    htmlPath,
		Port:            port,
		LoginURL:        "https://origin.example/login",
		ContainerStatus: models.ContainerStatusStopped,
		BuildStatus:     models.BuildStatusSuccess,
	}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	return project
}

func nativeHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
}

func nativeGet(t *testing.T, client *http.Client, target string) (int, string, error) {
	t.Helper()
	resp, err := client.Get(target)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), nil
}

func TestNativeRuntimeRunsMultipleProjects(t *testing.T) {
	db := nativeTestDB(t)
	client := nativeHTTPClient()

	portA := nativeFreePort(t)
	portB := nativeFreePort(t)
	projectA := nativeCreateProject(t, db, "alpha", portA, "<html><body>ALPHA PAGE</body></html>")
	projectB := nativeCreateProject(t, db, "beta", portB, "<html><body>BETA PAGE</body></html>")

	if err := StartNativeProject(&projectA); err != nil {
		t.Fatal(err)
	}
	if err := StartNativeProject(&projectB); err != nil {
		t.Fatal(err)
	}
	if projectA.ContainerStatus != models.ContainerStatusRunning || projectA.ContainerID != MakeNativeContainerID(projectA.ID) {
		t.Fatalf("project A state = %s / %s", projectA.ContainerStatus, projectA.ContainerID)
	}
	if id, ok := ParseNativeContainerID(projectA.ContainerID); !ok || id != projectA.ID {
		t.Fatalf("native container id parse failed: %q", projectA.ContainerID)
	}

	status, body, err := nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portA)+"/")
	if err != nil || status != 200 || !strings.Contains(body, "ALPHA PAGE") {
		t.Fatalf("GET A: status=%d err=%v body=%q", status, err, body)
	}
	status, body, err = nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portB)+"/")
	if err != nil || status != 200 || !strings.Contains(body, "BETA PAGE") {
		t.Fatalf("GET B: status=%d err=%v body=%q", status, err, body)
	}

	status, body, err = nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portA)+"/_fp_health")
	if err != nil || status != 200 {
		t.Fatalf("health A: status=%d err=%v body=%q", status, err, body)
	}
	var health map[string]any
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" || uint(health["project_id"].(float64)) != projectA.ID || health["project_name"] != "alpha" {
		t.Fatalf("health A payload = %#v", health)
	}
	_, body, err = nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portB)+"/_fp_health")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, `"project_id":`+itoaUint(projectB.ID)) {
		t.Fatalf("health B payload = %q", body)
	}

	// Stopping A must not affect B.
	if err := StopNativeProject(projectA.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portA)+"/"); err == nil {
		t.Fatal("project A should be stopped")
	}
	status, body, err = nativeGet(t, client, "http://127.0.0.1:"+itoaUint(portB)+"/")
	if err != nil || status != 200 || !strings.Contains(body, "BETA PAGE") {
		t.Fatalf("GET B after stopping A: status=%d err=%v body=%q", status, err, body)
	}
	var stored models.Project
	if err := db.First(&stored, projectB.ID).Error; err != nil || stored.ContainerStatus != models.ContainerStatusRunning {
		t.Fatalf("project B DB state = %+v err=%v", stored, err)
	}
}

func TestNativeRuntimePortConflictKeepsRunningProject(t *testing.T) {
	db := nativeTestDB(t)
	client := nativeHTTPClient()
	port := nativeFreePort(t)
	first := nativeCreateProject(t, db, "first", port, "<html>first</html>")
	second := nativeCreateProject(t, db, "second", port, "<html>second</html>")

	if err := StartNativeProject(&first); err != nil {
		t.Fatal(err)
	}
	err := StartNativeProject(&second)
	if err == nil {
		t.Fatal("expected port conflict error")
	}
	if !strings.Contains(err.Error(), "port") {
		t.Fatalf("error = %v", err)
	}
	status, body, getErr := nativeGet(t, client, "http://127.0.0.1:"+itoaUint(port)+"/")
	if getErr != nil || status != 200 || !strings.Contains(body, "first") {
		t.Fatalf("running project broken after conflict: status=%d err=%v body=%q", status, getErr, body)
	}
	if IsNativeProjectRunning(second.ID) {
		t.Fatal("failed project must not be registered")
	}
}

func TestNativeRuntimeRestartRendersUpdatedHTML(t *testing.T) {
	db := nativeTestDB(t)
	client := nativeHTTPClient()
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "restart", port, "<html>VERSION-ONE</html>")

	if err := StartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	_, body, err := nativeGet(t, client, "http://127.0.0.1:"+itoaUint(port)+"/")
	if err != nil || !strings.Contains(body, "VERSION-ONE") {
		t.Fatalf("initial body = %q err=%v", body, err)
	}
	if err := os.WriteFile(project.HtmlFilePath, []byte("<html>VERSION-TWO</html>"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RestartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	_, body, err = nativeGet(t, client, "http://127.0.0.1:"+itoaUint(port)+"/")
	if err != nil || !strings.Contains(body, "VERSION-TWO") {
		t.Fatalf("restarted body = %q err=%v", body, err)
	}
}

func TestNativeRuntimeHTTPS(t *testing.T) {
	db := nativeTestDB(t)
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "secure", port, "<html>HTTPS PAGE</html>")
	certPath, keyPath := nativeWriteSelfSignedCert(t)
	project.UseHTTPS = true
	project.SSLCertPath = certPath
	project.SSLKeyPath = keyPath
	if err := db.Save(&project).Error; err != nil {
		t.Fatal(err)
	}

	if err := StartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	client := nativeHTTPClient()
	status, body, err := nativeGet(t, client, "https://127.0.0.1:"+itoaUint(port)+"/")
	if err != nil || status != 200 || !strings.Contains(body, "HTTPS PAGE") {
		t.Fatalf("HTTPS GET: status=%d err=%v body=%q", status, err, body)
	}
}

func TestNativeRuntimeSubmitWritesCredentialsAndNotifiesRobots(t *testing.T) {
	db := nativeTestDB(t)
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "submit", port, "<html>submit</html>")

	// Initialize a tiny QQWry database so IP geolocation is populated.
	initNativeTestQQWry(t)

	received := make(chan map[string]any, 4)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		received <- payload
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":0}`)
	}))
	defer webhook.Close()

	robot := models.Robot{Name: "feishu-bot", Webhook: webhook.URL, RobotType: models.RobotTypeFeishu, Status: models.RobotStatusOnline, Locale: "zh-CN"}
	if err := db.Create(&robot).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&project).Association("Robots").Append(&robot); err != nil {
		t.Fatal(err)
	}

	if err := StartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	client := nativeHTTPClient()
	submitURL := "http://127.0.0.1:" + itoaUint(port) + "/api/submit"

	// JSON submission -> credential + event + async webhook + push log.
	jsonBody := `{"username":"alice","password":"pw","submission_id":"sub-1","event_id":"evt-1","stage":"credentials"}`
	req, _ := http.NewRequest(http.MethodPost, submitURL, strings.NewReader(jsonBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "1.1.1.1")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	respBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(respBody), "服务繁忙 请稍后再试!") {
		t.Fatalf("json submit status=%d body=%s", resp.StatusCode, respBody)
	}

	credential := nativeWaitCredential(t, db, project.ID, 1)
	if credential.Username != "alice" || credential.Password != "pw" || credential.IPAddress != "1.1.1.1" {
		t.Fatalf("credential = %+v", credential)
	}
	if credential.IPLocation != "Country Area" {
		t.Fatalf("ip_location = %q, want Country Area", credential.IPLocation)
	}
	// Stored password must be encrypted at rest.
	var rawPassword string
	if err := db.Raw("SELECT password FROM credentials WHERE id = ?", credential.ID).Scan(&rawPassword).Error; err != nil {
		t.Fatal(err)
	}
	if rawPassword == "pw" || rawPassword == "" {
		t.Fatalf("password not encrypted at rest: %q", rawPassword)
	}

	select {
	case payload := <-received:
		if payload["msg_type"] != "interactive" {
			t.Fatalf("webhook payload = %#v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first webhook push")
	}
	nativeWaitPushLogs(t, db, robot.ID, 1)

	// Form submission (captcha stage) reuses the same submission_id.
	form := url.Values{
		"username":      {"alice"},
		"password":      {"pw"},
		"captchavalue":  {"654321"},
		"submission_id": {"sub-1"},
		"event_id":      {"evt-2"},
		"stage":         {"captcha"},
	}
	req, _ = http.NewRequest(http.MethodPost, submitURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("form submit status=%d", resp.StatusCode)
	}
	nativeWaitCredential(t, db, project.ID, 2)
	select {
	case payload := <-received:
		card := payload["card"].(map[string]any)
		elements := card["elements"].([]any)
		value := elements[1].(map[string]any)["text"].(map[string]any)["content"]
		if value != "654321" {
			t.Fatalf("captcha webhook payload = %#v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for captcha webhook push")
	}
	nativeWaitPushLogs(t, db, robot.ID, 2)

	var eventCount int64
	db.Model(&models.CredentialSubmissionEvent{}).Where("project_id = ?", project.ID).Count(&eventCount)
	if eventCount != 2 {
		t.Fatalf("submission events = %d, want 2", eventCount)
	}
	var attempt models.CredentialAttempt
	if err := db.Where("submission_id = ?", "sub-1").First(&attempt).Error; err != nil {
		t.Fatal(err)
	}
	if attempt.Status != "completed" {
		t.Fatalf("attempt status = %q", attempt.Status)
	}
}

func TestNativeRuntimeRejectsBlacklistedIP(t *testing.T) {
	db := nativeTestDB(t)
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "blocked", port, "<html>blocked</html>")
	if err := db.Create(&models.IPBlacklist{IPAddress: "203.0.113.55", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := StartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	client := nativeHTTPClient()
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+itoaUint(port)+"/api/submit", strings.NewReader("username=a&password=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", "203.0.113.55")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	var count int64
	db.Model(&models.Credential{}).Where("project_id = ?", project.ID).Count(&count)
	if count != 0 {
		t.Fatalf("blacklisted submission stored %d credentials", count)
	}
}

func TestRestoreRunningNativeProjects(t *testing.T) {
	db := nativeTestDB(t)
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "restore", port, "<html>RESTORED</html>")
	if err := db.Model(&project).Updates(map[string]any{
		"flask_status": models.ContainerStatusRunning,
		"container_id": MakeNativeContainerID(project.ID),
	}).Error; err != nil {
		t.Fatal(err)
	}
	restored := RestoreRunningNativeProjects()
	if restored != 1 {
		t.Fatalf("restored = %d, want 1", restored)
	}
	status, body, err := nativeGet(t, nativeHTTPClient(), "http://127.0.0.1:"+itoaUint(port)+"/")
	if err != nil || status != 200 || !strings.Contains(body, "RESTORED") {
		t.Fatalf("restored GET: status=%d err=%v body=%q", status, err, body)
	}
	// ShutdownAll keeps DB state so a real process restart can restore again.
	ShutdownAll()
	var stored models.Project
	if err := db.First(&stored, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.ContainerStatus != models.ContainerStatusRunning {
		t.Fatalf("DB state after ShutdownAll = %s", stored.ContainerStatus)
	}
	if restored := RestoreRunningNativeProjects(); restored != 1 {
		t.Fatalf("second restore = %d, want 1", restored)
	}
}

func nativeWriteSelfSignedCert(t *testing.T) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func initNativeTestQQWry(t *testing.T) {
	t.Helper()
	data := make([]byte, 64)
	binary.LittleEndian.PutUint32(data[0:4], 8)
	binary.LittleEndian.PutUint32(data[4:8], 8)
	binary.LittleEndian.PutUint32(data[8:12], 0x01010100)
	data[12] = 15
	binary.LittleEndian.PutUint32(data[15:19], 0x010101ff)
	copy(data[19:], []byte("Country\x00Area\x00"))
	if err := utils.InitIPLocationDB(data); err != nil {
		t.Fatal(err)
	}
}

func nativeWaitCredential(t *testing.T, db *gorm.DB, projectID uint, want int) models.Credential {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	next := 0
	for time.Now().Before(deadline) {
		var credentials []models.Credential
		if err := db.Where("project_id = ?", projectID).Order("id ASC").Find(&credentials).Error; err == nil && len(credentials) >= want {
			return credentials[want-1]
		}
		next++
		time.Sleep(20 * time.Millisecond)
		_ = next
	}
	t.Fatalf("timed out waiting for %d credentials", want)
	return models.Credential{}
}

func nativeWaitPushLogs(t *testing.T, db *gorm.DB, robotID uint, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var count int64
		if err := db.Model(&models.RobotPushLog{}).Where("robot_id = ?", robotID).Count(&count).Error; err == nil && int(count) >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d push logs", want)
}

func TestNativeRuntimeSameFrontendAndSubmitRoute(t *testing.T) {
	db := nativeTestDB(t)
	client := nativeHTTPClient()
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "same-route-proj", port, "<html><body>same-route</body></html>")
	project.FrontendRoute = "/login"
	project.ContainerRoute = "/login"
	if err := db.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	if err := StartNativeProject(&project); err != nil {
		t.Fatalf("StartNativeProject failed when routes match: %v", err)
	}
	t.Cleanup(func() { _ = StopNativeProject(project.ID) })

	status, body, err := nativeGet(t, client, "http://127.0.0.1:"+itoaUint(port)+"/login")
	if err != nil || status != 200 || !strings.Contains(body, "same-route") {
		t.Fatalf("GET /login status=%d body=%q err=%v", status, body, err)
	}

	resp, err := client.Post("http://127.0.0.1:"+itoaUint(port)+"/login", "application/json", strings.NewReader(`{"username":"sam","password":"pwd"}`))
	if err != nil {
		t.Fatalf("POST /login failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /login status=%d, want 200", resp.StatusCode)
	}
	cred := nativeWaitCredential(t, db, project.ID, 1)
	if cred.Username != "sam" {
		t.Fatalf("username = %q, want sam", cred.Username)
	}
}

func TestNativeRuntimeMultipartAndExtraFields(t *testing.T) {
	db := nativeTestDB(t)
	client := nativeHTTPClient()
	var received []string
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		received = append(received, string(raw))
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(webhook.Close)

	// New robots default to status="offline" in DB; bound robots must still be notified.
	robot := models.Robot{Name: "default-status-bot", Webhook: webhook.URL, RobotType: models.RobotTypeFeishu, Locale: "en"}
	if err := db.Create(&robot).Error; err != nil {
		t.Fatal(err)
	}
	port := nativeFreePort(t)
	project := nativeCreateProject(t, db, "mp-proj", port, "<html><body>mp</body></html>")
	if err := db.Model(&project).Association("Robots").Replace([]models.Robot{robot}); err != nil {
		t.Fatal(err)
	}
	if err := StartNativeProject(&project); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = StopNativeProject(project.ID) })

	var bodyBuf bytes.Buffer
	writer := multipart.NewWriter(&bodyBuf)
	_ = writer.WriteField("username", "mp-user")
	_ = writer.WriteField("password", "mp-pass")
	_ = writer.WriteField("phone", "13800000000")
	_ = writer.WriteField("remember", "true")
	_ = writer.Close()

	resp, err := client.Post("http://127.0.0.1:"+itoaUint(port)+"/api/submit", writer.FormDataContentType(), &bodyBuf)
	if err != nil {
		t.Fatalf("multipart POST failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("multipart POST status=%d, want 200", resp.StatusCode)
	}

	cred := nativeWaitCredential(t, db, project.ID, 1)
	if cred.Username != "mp-user" {
		t.Fatalf("username = %q", cred.Username)
	}
	var ev models.CredentialSubmissionEvent
	if err := db.Where("project_id = ?", project.ID).First(&ev).Error; err != nil {
		t.Fatal(err)
	}
	plain, err := utils.Decrypt(ev.PayloadEnc)
	if err != nil {
		t.Fatalf("decrypt payload failed: %v", err)
	}
	if !strings.Contains(plain, `"phone":"13800000000"`) || !strings.Contains(plain, `"remember":"true"`) {
		t.Fatalf("extra multipart fields were dropped: %s", plain)
	}

	nativeWaitPushLogs(t, db, robot.ID, 1)
	if len(received) != 1 || !strings.Contains(received[0], "mp-user/mp-pass") {
		t.Fatalf("expected webhook delivery for default-status bound robot, got %v", received)
	}
}

func itoaUint(value uint) string {
	return strconv.FormatUint(uint64(value), 10)
}
