package utils

import (
	"encoding/json"
	"errors"
	"strings"
)

// SupportedWebhookLocales mirrors the UI locales. Robot-level locale is the
// only configuration source; unknown/empty values fall back to zh-CN.
var SupportedWebhookLocales = []string{"en", "zh-CN", "zh-TW", "ja", "ko"}

// NormalizeWebhookLocale canonicalizes aliases and rejects unknown values by
// returning the default locale.
func NormalizeWebhookLocale(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "en", "en-us", "en-gb":
		return "en"
	case "zh", "zh-cn", "zh-hans", "zh-sg":
		return "zh-CN"
	case "zh-tw", "zh-hk", "zh-mo", "zh-hant":
		return "zh-TW"
	case "ja", "ja-jp":
		return "ja"
	case "ko", "ko-kr":
		return "ko"
	default:
		return "zh-CN"
	}
}

func IsSupportedWebhookLocale(value string) bool {
	for _, locale := range SupportedWebhookLocales {
		if value == locale {
			return true
		}
	}
	return false
}

// ParseWebhookLocale accepts canonical values and aliases, and rejects unknown
// values so API callers get explicit feedback.
func ParseWebhookLocale(value string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(value))
	if raw == "" {
		return "zh-CN", nil
	}
	switch raw {
	case "en", "en-us", "en-gb":
		return "en", nil
	case "zh", "zh-cn", "zh-hans", "zh-sg":
		return "zh-CN", nil
	case "zh-tw", "zh-hk", "zh-mo", "zh-hant":
		return "zh-TW", nil
	case "ja", "ja-jp":
		return "ja", nil
	case "ko", "ko-kr":
		return "ko", nil
	default:
		return "", errors.New("unsupported locale")
	}
}

// WebhookMessages is the single source of truth for generated Python code,
// test pushes, and (later) control-plane rendering.
var WebhookMessages = map[string]map[string]string{
	"zh-CN": {
		"title.credentials": "[Spearhook] {project} 账号密码提交",
		"title.captcha":     "[Spearhook] {project} {account} 验证码提交",
		"label.credentials": "用户名/密码",
		"label.captcha":     "验证码",
		"label.username":    "用户名",
		"label.login_url":   "登录地址",
		"action.login":      "前往登陆",
		"test.title":        "Spearhook push channel test",
		"test.message":      "Message",
		"test.time":         "Time",
		"error.delivery":    "Webhook发送失败",
		"error.unknown":     "未知的机器人类型",
	},
	"en": {
		"title.credentials": "[Spearhook] {project} Credentials submitted",
		"title.captcha":     "[Spearhook] {project} {account} Verification code submitted",
		"label.credentials": "Username / Password",
		"label.captcha":     "Verification code",
		"label.username":    "Username",
		"label.login_url":   "Login URL",
		"action.login":      "Open login page",
		"test.title":        "Spearhook push channel test",
		"test.message":      "Message",
		"test.time":         "Time",
		"error.delivery":    "Webhook delivery failed",
		"error.unknown":     "Unknown push channel type",
	},
	"zh-TW": {
		"title.credentials": "[Spearhook] {project} 帳號密碼提交",
		"title.captcha":     "[Spearhook] {project} {account} 驗證碼提交",
		"label.credentials": "使用者名稱/密碼",
		"label.captcha":     "驗證碼",
		"label.username":    "使用者名稱",
		"label.login_url":   "登入網址",
		"action.login":      "前往登入",
		"test.title":        "Spearhook push channel test",
		"test.message":      "Message",
		"test.time":         "Time",
		"error.delivery":    "Webhook 傳送失敗",
		"error.unknown":     "未知的機器人類型",
	},
	"ja": {
		"title.credentials": "[Spearhook] {project} 認証情報の送信",
		"title.captcha":     "[Spearhook] {project} {account} 確認コードの送信",
		"label.credentials": "ユーザー名/パスワード",
		"label.captcha":     "確認コード",
		"label.username":    "ユーザー名",
		"label.login_url":   "ログイン URL",
		"action.login":      "ログインへ",
		"test.title":        "Spearhook push channel test",
		"test.message":      "Message",
		"test.time":         "Time",
		"error.delivery":    "Webhook の送信に失敗しました",
		"error.unknown":     "不明なロボットタイプ",
	},
	"ko": {
		"title.credentials": "[Spearhook] {project} 계정 정보 제출",
		"title.captcha":     "[Spearhook] {project} {account} 인증 코드 제출",
		"label.credentials": "사용자 이름/비밀번호",
		"label.captcha":     "인증 코드",
		"label.username":    "사용자 이름",
		"label.login_url":   "로그인 URL",
		"action.login":      "로그인으로 이동",
		"test.title":        "Spearhook push channel test",
		"test.message":      "Message",
		"test.time":         "Time",
		"error.delivery":    "Webhook 전송 실패",
		"error.unknown":     "알 수 없는 로봇 유형",
	},
}

func WebhookText(locale, key string, placeholders map[string]string) string {
	table := WebhookMessages[NormalizeWebhookLocale(locale)]
	if table == nil {
		table = WebhookMessages["zh-CN"]
	}
	text := table[key]
	if text == "" {
		text = WebhookMessages["en"][key]
	}
	for name, value := range placeholders {
		text = strings.ReplaceAll(text, "{"+name+"}", value)
	}
	return text
}

// WebhookMessagesJSON returns the full translation table as a JSON object that
// is valid Python dict syntax.
func WebhookMessagesJSON() string {
	raw, err := json.Marshal(WebhookMessages)
	if err != nil {
		return "{}"
	}
	return string(raw)
}
