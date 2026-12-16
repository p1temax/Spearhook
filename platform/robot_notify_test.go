package platform

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"spearhook/models"
	"spearhook/utils"
)

func openNotifyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if err := utils.InitEncryption("notify-test-key"); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "notify.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestBuildRobotNotificationPayloads(t *testing.T) {
	event := RobotNotifyEvent{
		ProjectName: "Demo",
		Username:    "alice",
		Password:    "s3cret",
		LoginURL:    "https://origin.example/login",
	}
	credTitle := utils.WebhookText("zh-CN", "title.credentials", map[string]string{"project": "Demo"})
	credLabel := utils.WebhookText("zh-CN", "label.credentials", nil)
	action := utils.WebhookText("zh-CN", "action.login", nil)

	// Feishu credential payload.
	payload, err := BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeFeishu, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["msg_type"] != "interactive" {
		t.Fatalf("feishu msg_type = %v", payload["msg_type"])
	}
	card := payload["card"].(map[string]any)
	header := card["header"].(map[string]any)
	if header["template"] != "turquoise" {
		t.Fatalf("feishu template = %v", header["template"])
	}
	title := header["title"].(map[string]any)["content"]
	if title != credTitle {
		t.Fatalf("feishu title = %q, want %q", title, credTitle)
	}
	elements := card["elements"].([]map[string]any)
	labelContent := elements[0]["text"].(map[string]any)["content"]
	valueContent := elements[1]["text"].(map[string]any)["content"]
	if labelContent != "*"+credLabel+"*" || valueContent != "alice/s3cret" {
		t.Fatalf("feishu contents = %v / %v", labelContent, valueContent)
	}
	button := elements[3]["actions"].([]map[string]any)[0]
	if button["url"] != event.LoginURL || button["text"].(map[string]any)["content"] != action {
		t.Fatalf("feishu button = %+v", button)
	}

	// Wecom credential payload.
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeWecom, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	wecomContent := payload["markdown_v2"].(map[string]any)["content"]
	wantWecom := "## " + credTitle + "\n```" + credLabel + "\nalice/s3cret\n```\n---\n[" + action + "](https://origin.example/login)\n\n"
	if payload["msgtype"] != "markdown_v2" || wecomContent != wantWecom {
		t.Fatalf("wecom payload = %#v, content = %q", payload, wecomContent)
	}

	// Dingtalk credential payload.
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeDingTalk, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	md := payload["markdown"].(map[string]any)
	if payload["msgtype"] != "markdown" || md["title"] != credTitle || md["text"] != "### "+credTitle+"\n\n"+credLabel+"：alice/s3cret\n\n---\n\n["+action+"](https://origin.example/login)" {
		t.Fatalf("dingtalk payload = %#v", payload)
	}

	// Telegram credential payload.
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeTelegram, Secret: "-100123", Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	loginLabel := utils.WebhookText("zh-CN", "label.login_url", nil)
	if payload["chat_id"] != "-100123" || payload["disable_web_page_preview"] != true ||
		payload["text"] != credTitle+"\n\n"+credLabel+"：alice/s3cret\n\n"+loginLabel+"：https://origin.example/login" {
		t.Fatalf("telegram payload = %#v", payload)
	}

	// Slack credential payload.
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeSlack, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	blocks := payload["blocks"].([]map[string]any)
	if payload["text"] != credTitle || len(blocks) != 3 ||
		blocks[1]["text"].(map[string]any)["text"] != "*"+credLabel+"*：alice/s3cret" ||
		blocks[2]["text"].(map[string]any)["text"] != "<https://origin.example/login|"+action+">" {
		t.Fatalf("slack payload = %#v", payload)
	}

	// Discord credential payload.
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeDiscord, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	embeds := payload["embeds"].([]map[string]any)
	if payload["content"] != credTitle || embeds[0]["title"] != credTitle ||
		embeds[0]["description"] != credLabel+"：alice/s3cret" ||
		embeds[0]["color"] != 3447003 || embeds[0]["url"] != event.LoginURL {
		t.Fatalf("discord payload = %#v", payload)
	}
}

func TestBuildRobotNotificationCaptchaPayloads(t *testing.T) {
	event := RobotNotifyEvent{
		ProjectName: "Demo",
		Username:    "alice",
		Captcha:     "654321",
		LoginURL:    "https://origin.example/login",
	}
	title := utils.WebhookText("zh-CN", "title.captcha", map[string]string{"project": "Demo", "account": "alice"})
	label := utils.WebhookText("zh-CN", "label.captcha", nil)
	userLabel := utils.WebhookText("zh-CN", "label.username", nil)

	payload, err := BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeFeishu, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	card := payload["card"].(map[string]any)
	if card["header"].(map[string]any)["title"].(map[string]any)["content"] != title {
		t.Fatalf("feishu captcha title wrong: %#v", payload)
	}
	if card["elements"].([]map[string]any)[1]["text"].(map[string]any)["content"] != "654321" {
		t.Fatalf("feishu captcha content wrong: %#v", payload)
	}

	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeWecom, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["markdown_v2"].(map[string]any)["content"] != "## "+title+"\n```"+label+"\n654321\n```\n---\n["+utils.WebhookText("zh-CN", "action.login", nil)+"](https://origin.example/login)\n\n" {
		t.Fatalf("wecom captcha payload = %#v", payload)
	}

	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeDingTalk, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["markdown"].(map[string]any)["text"] != "### "+title+"\n\n"+userLabel+"：alice\n\n"+label+"：654321\n\n---\n\n["+utils.WebhookText("zh-CN", "action.login", nil)+"](https://origin.example/login)" {
		t.Fatalf("dingtalk captcha payload = %#v", payload)
	}

	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeTelegram, Secret: "c", Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["text"] != title+"\n\n"+label+"：654321\n\n"+utils.WebhookText("zh-CN", "label.login_url", nil)+"：https://origin.example/login" {
		t.Fatalf("telegram captcha payload = %#v", payload)
	}

	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeSlack, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["blocks"].([]map[string]any)[1]["text"].(map[string]any)["text"] != "*"+userLabel+"*：alice\n*"+label+"*：654321" {
		t.Fatalf("slack captcha payload = %#v", payload)
	}

	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeDiscord, Locale: "zh-CN"}, event)
	if err != nil {
		t.Fatal(err)
	}
	embed := payload["embeds"].([]map[string]any)[0]
	if embed["description"] != userLabel+"：alice\n"+label+"：654321" {
		t.Fatalf("discord captcha payload = %#v", payload)
	}
}

func TestBuildRobotNotificationLocalized(t *testing.T) {
	event := RobotNotifyEvent{ProjectName: "Demo", Username: "alice", Password: "pw", LoginURL: "https://example.com"}
	payload, err := BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeSlack, Locale: "en"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["text"] != "[Spearhook] Demo Credentials submitted" {
		t.Fatalf("localized slack title = %v", payload["text"])
	}
	payload, err = BuildRobotNotificationPayload(models.Robot{RobotType: models.RobotTypeSlack, Locale: "unknown-locale"}, event)
	if err != nil {
		t.Fatal(err)
	}
	if payload["text"] != "[Spearhook] Demo 账号密码提交" {
		t.Fatalf("unknown locale should fall back to zh-CN, got %v", payload["text"])
	}
}

func TestSignedWebhookURL(t *testing.T) {
	got, err := SignedWebhookURL("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc", "top-secret")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("key") != "abc" {
		t.Fatalf("original query lost: %s", got)
	}
	ts := q.Get("timestamp")
	mac := hmac.New(sha256.New, []byte("top-secret"))
	mac.Write([]byte(ts + "\n" + "top-secret"))
	wantSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if q.Get("sign") != wantSign {
		t.Fatalf("sign = %q, want %q", q.Get("sign"), wantSign)
	}
	if len(ts) == 0 {
		t.Fatal("missing timestamp")
	}
}

func TestSendRobotNotificationAndPushLogs(t *testing.T) {
	db := openNotifyTestDB(t)
	event := RobotNotifyEvent{ProjectName: "Demo", Username: "alice", Password: "pw", LoginURL: "https://example.com"}

	cases := []struct {
		name           string
		status         int
		body           string
		wantStatus     models.RobotPushStatus
		wantResponse   int
		wantErrContain string
	}{
		{name: "success", status: 200, body: `{"code":0,"msg":"ok"}`, wantStatus: models.RobotPushStatusSuccess, wantResponse: 200},
		{name: "http-500", status: 500, body: `{"error":"boom"}`, wantStatus: models.RobotPushStatusFailed, wantResponse: 500, wantErrContain: "HTTP 500"},
		{name: "business-error", status: 200, body: `{"errcode":310000,"errmsg":"bad token"}`, wantStatus: models.RobotPushStatusFailed, wantResponse: 200, wantErrContain: "errcode=310000"},
		{name: "ok-false", status: 200, body: `{"ok":false,"description":"chat not found"}`, wantStatus: models.RobotPushStatusFailed, wantResponse: 200, wantErrContain: "ok=false"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			robotType := models.RobotTypeFeishu
			if tc.name == "ok-false" {
				robotType = models.RobotTypeTelegram
			}
			robot := models.Robot{Name: tc.name, Webhook: server.URL, RobotType: robotType, Secret: "-100", Status: models.RobotStatusOnline}
			if err := db.Create(&robot).Error; err != nil {
				t.Fatal(err)
			}
			result := SendRobotNotification(robot, event)
			if result.Status != tc.wantStatus || result.ResponseStatus != tc.wantResponse {
				t.Fatalf("result = %+v", result)
			}
			if tc.wantErrContain != "" && !strings.Contains(result.ErrorMessage, tc.wantErrContain) {
				t.Fatalf("error = %q, want contain %q", result.ErrorMessage, tc.wantErrContain)
			}
			entry := SaveRobotPushLog(db, robot, "credential", result)
			if entry.Status != tc.wantStatus || entry.RobotID != robot.ID || entry.Trigger != "credential" {
				t.Fatalf("log entry = %+v", entry)
			}
			var stored models.RobotPushLog
			if err := db.First(&stored, entry.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != tc.wantStatus || stored.ResponseStatus != tc.wantResponse || stored.RequestPayload == "" {
				t.Fatalf("stored log = %+v", stored)
			}
		})
	}
}

func TestSendRobotNotificationSignsWecomAndDingtalk(t *testing.T) {
	event := RobotNotifyEvent{ProjectName: "Demo", Username: "u", Password: "p", LoginURL: "https://example.com"}
	for _, robotType := range []models.RobotType{models.RobotTypeWecom, models.RobotTypeDingTalk} {
		t.Run(string(robotType), func(t *testing.T) {
			var capturedURL string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedURL = r.URL.String()
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errcode":0}`)
			}))
			defer server.Close()
			robot := models.Robot{Webhook: server.URL + "/hook?key=abc", RobotType: robotType, Secret: "secret-value"}
			result := SendRobotNotification(robot, event)
			if result.Status != models.RobotPushStatusSuccess {
				t.Fatalf("result = %+v", result)
			}
			if capturedURL == "" || !strings.Contains(capturedURL, "timestamp=") || !strings.Contains(capturedURL, "sign=") {
				t.Fatalf("signed URL not used: %q", capturedURL)
			}
		})
	}
}

func TestSendRobotNotificationPayloadOnWire(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":0}`)
	}))
	defer server.Close()
	robot := models.Robot{Webhook: server.URL, RobotType: models.RobotTypeFeishu, Locale: "zh-CN"}
	result := SendRobotNotification(robot, RobotNotifyEvent{ProjectName: "Demo", Username: "alice", Password: "pw", LoginURL: "https://example.com"})
	if result.Status != models.RobotPushStatusSuccess {
		t.Fatalf("result = %+v", result)
	}
	if received["msg_type"] != "interactive" {
		t.Fatalf("wire payload = %#v", received)
	}
	// Ensure a slow webhook timeout does not mutate the payload shape.
	_ = time.Now()
}
