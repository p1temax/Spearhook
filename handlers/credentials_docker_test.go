package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"
)

func openDockerCredentialTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if err := utils.InitEncryption("docker-credential-test-key"); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "docker-cred.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	config.DB = db
	return db
}

func TestCreateCredentialPreservesFieldsAndPushesRobots(t *testing.T) {
	db := openDockerCredentialTestDB(t)

	var mu sync.Mutex
	var webhookPayloads []map[string]any
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		webhookPayloads = append(webhookPayloads, payload)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer webhook.Close()

	project := models.Project{
		Name:           "docker-demo",
		RunMode:        models.ProjectRunModeDocker,
		LoginURL:       "https://origin.example/login",
		FrontendRoute:  "/",
		ContainerRoute: "/api/submit",
		BuildStatus:    models.BuildStatusSuccess,
		DockerImage:    utils.RuntimeImageName,
	}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	robot := models.Robot{
		Name:      "ops",
		Webhook:   webhook.URL,
		RobotType: models.RobotTypeDiscord,
		Locale:    "en",
	}
	if err := db.Create(&robot).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&project).Association("Robots").Append(&robot); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/credentials/", CreateCredential)

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/credentials/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Spearhook-Source", "docker")
		req.Header.Set("User-Agent", "docker-runtime")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	firstBody := `{"project_id":` + jsonUint(project.ID) + `,"username":"alice","password":"pw1","captchavalue":"123456","ip_address":"203.0.113.10","submission_id":"sub-1","event_id":"evt-1","stage":"captcha","custom_field":"keep-me","nested":{"k":"v"}}`
	rec := post(firstBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first submit status=%d body=%s", rec.Code, rec.Body.String())
	}

	var credential models.Credential
	if err := db.Where("project_id = ?", project.ID).First(&credential).Error; err != nil {
		t.Fatal(err)
	}
	if credential.Username != "alice" || credential.Password != "pw1" || credential.CaptchaValue != "123456" || credential.IPAddress != "203.0.113.10" {
		t.Fatalf("credential = %+v", credential)
	}

	var event models.CredentialSubmissionEvent
	if err := db.Where("event_id = ?", "evt-1").First(&event).Error; err != nil {
		t.Fatal(err)
	}
	decrypted, err := utils.Decrypt(event.PayloadEnc)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(decrypted), &fields); err != nil {
		t.Fatal(err)
	}
	if fields["custom_field"] != "keep-me" || fields["ip_address"] != "203.0.113.10" {
		t.Fatalf("event fields = %v", fields)
	}
	if nested, ok := fields["nested"].(string); !ok || !strings.Contains(nested, `"k":"v"`) {
		t.Fatalf("nested event field = %v", fields["nested"])
	}
	if event.Source != "docker" {
		t.Fatalf("event source = %q", event.Source)
	}
	var account models.CredentialAccount
	if err := db.Where("project_id = ?", project.ID).First(&account).Error; err != nil {
		t.Fatal(err)
	}
	if account.EventCount != 1 {
		t.Fatalf("account event count = %d", account.EventCount)
	}

	waitForPush := func(count int) map[string]any {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			if len(webhookPayloads) >= count {
				payload := webhookPayloads[count-1]
				mu.Unlock()
				return payload
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for webhook delivery #%d", count)
		return nil
	}
	firstPayload := waitForPush(1)
	content, _ := firstPayload["content"].(string)
	// English locale should be used immediately from the DB (no container rebuild).
	if !strings.Contains(content, "captcha") && !strings.Contains(content, "Verification") && !strings.Contains(content, "verification") {
		t.Fatalf("first webhook payload not localized in English: %v", firstPayload)
	}

	// Change robot locale and configuration; the next submission must pick it up.
	if err := db.Model(&robot).Update("locale", "zh-CN").Error; err != nil {
		t.Fatal(err)
	}
	rec = post(`{"project_id":` + jsonUint(project.ID) + `,"username":"bob","password":"pw2","ip_address":"203.0.113.11","event_id":"evt-2"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("second submit status=%d body=%s", rec.Code, rec.Body.String())
	}
	secondPayload := waitForPush(2)
	content2, _ := secondPayload["content"].(string)
	if !strings.Contains(content2, "账号密码") {
		t.Fatalf("second webhook payload did not use updated locale: %v", secondPayload)
	}

	var pushLogs int64
	db.Model(&models.RobotPushLog{}).Where("status = ?", models.RobotPushStatusSuccess).Count(&pushLogs)
	deadline := time.Now().Add(2 * time.Second)
	for pushLogs < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		db.Model(&models.RobotPushLog{}).Where("status = ?", models.RobotPushStatusSuccess).Count(&pushLogs)
	}
	if pushLogs < 2 {
		t.Fatalf("expected 2 successful push logs, got %d", pushLogs)
	}
}

func TestCreateCredentialRejectsBlacklistedIP(t *testing.T) {
	db := openDockerCredentialTestDB(t)
	if err := db.Create(&models.IPBlacklist{IPAddress: "203.0.113.99", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/credentials/", CreateCredential)

	req := httptest.NewRequest(http.MethodPost, "/credentials/", strings.NewReader(`{"project_id":1,"username":"blocked","password":"x","ip_address":"203.0.113.99"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var count int64
	db.Model(&models.Credential{}).Count(&count)
	if count != 0 {
		t.Fatalf("blacklisted submission created %d credentials", count)
	}
}

func jsonUint(value uint) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
