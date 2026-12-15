package utils

import "testing"

func TestNormalizeWebhookLocale(t *testing.T) {
	cases := map[string]string{
		"":        "zh-CN",
		"zh":      "zh-CN",
		"zh-Hans": "zh-CN",
		"zh-Hant": "zh-TW",
		"zh-HK":   "zh-TW",
		"en-US":   "en",
		"ja-JP":   "ja",
		"ko-KR":   "ko",
		"unknown": "zh-CN",
	}
	for input, want := range cases {
		if got := NormalizeWebhookLocale(input); got != want {
			t.Fatalf("NormalizeWebhookLocale(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestWebhookMessagesHaveEveryLocaleAndKey(t *testing.T) {
	keys := []string{
		"title.credentials", "title.captcha", "label.credentials",
		"label.captcha", "label.username", "label.login_url", "action.login",
		"test.title", "test.message", "test.time", "error.delivery", "error.unknown",
	}
	for _, locale := range SupportedWebhookLocales {
		table := WebhookMessages[locale]
		if table == nil {
			t.Fatalf("missing locale %q", locale)
		}
		for _, key := range keys {
			if table[key] == "" {
				t.Fatalf("locale %q missing key %q", locale, key)
			}
		}
	}
}

func TestWebhookTextReplacesPlaceholders(t *testing.T) {
	got := WebhookText("en", "title.credentials", map[string]string{"project": "demo"})
	if got != "[Spearhook] demo Credentials submitted" {
		t.Fatalf("WebhookText = %q", got)
	}
	got = WebhookText("ja", "title.captcha", map[string]string{"project": "demo", "account": "alice"})
	if got != "[Spearhook] demo alice 確認コードの送信" {
		t.Fatalf("WebhookText = %q", got)
	}
}
