package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeTestIndex(t *testing.T, html string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.html")
	if err := os.WriteFile(path, []byte(html), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func testRuntimeConfig(indexPath, backendURL string) runtimeConfig {
	return runtimeConfig{
		ProjectID:           42,
		ProjectName:         "demo",
		FrontendRoute:       "/login",
		ContainerRoute:      "/api/submit",
		BackendBaseURL:      backendURL,
		ContainerSecret:     "container-secret",
		IndexHTMLPath:       indexPath,
		CallbackTimeout:     2 * time.Second,
		MaxCallbackAttempts: 4,
		CallbackBackoff:     5 * time.Millisecond,
	}
}

func TestRuntimeServesLandingHealthAndCORS(t *testing.T) {
	indexPath := writeTestIndex(t, "<html><body>LANDING</body></html>")
	srv := newRuntimeServer(testRuntimeConfig(indexPath, ""))
	server := httptest.NewServer(srv.handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "<html><body>LANDING</body></html>" {
		t.Fatalf("landing status=%d body=%q", resp.StatusCode, string(body))
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("missing CORS header: %v", resp.Header)
	}

	resp, err = http.Get(server.URL + "/_fp_health")
	if err != nil {
		t.Fatal(err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || health["status"] != "ok" {
		t.Fatalf("health status=%d body=%v", resp.StatusCode, health)
	}
	if got, _ := health["project_id"].(float64); got != 42 {
		t.Fatalf("project_id = %v", health["project_id"])
	}

	req, _ := http.NewRequest(http.MethodOptions, server.URL+"/api/submit", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d", resp.StatusCode)
	}

	resp, err = http.Get(server.URL + "/missing")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing status = %d", resp.StatusCode)
	}
}

func TestRuntimeSubmitCallbacksWithTokenAndRetry(t *testing.T) {
	indexPath := writeTestIndex(t, "<html></html>")

	var mu sync.Mutex
	attempts := 0
	var captured map[string]any
	var gotAuth string
	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/container_token/":
			var payload map[string]string
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["secret"] != "container-secret" {
				http.Error(w, "bad secret", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "jwt-token"})
		case "/api/credentials/":
			mu.Lock()
			attempts++
			current := attempts
			gotAuth = r.Header.Get("Authorization")
			if current >= 2 {
				_ = json.NewDecoder(r.Body).Decode(&captured)
			}
			mu.Unlock()
			if current == 1 {
				http.Error(w, "restarting", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer controlPlane.Close()

	srv := newRuntimeServer(testRuntimeConfig(indexPath, controlPlane.URL))
	server := httptest.NewServer(srv.handler())
	defer server.Close()

	payload := `{"username":"alice","password":"secret","captchavalue":"123456","extra_field":"kept","nested":{"a":1}}`
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/submit", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	req.Header.Set("X-Real-IP", "198.51.100.4")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&result)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || result["message"] != submitResponseText {
		t.Fatalf("response status=%d body=%v", resp.StatusCode, result)
	}

	mu.Lock()
	defer mu.Unlock()
	if attempts != 2 {
		t.Fatalf("callback attempts = %d, want 2 (retry)", attempts)
	}
	if gotAuth != "Bearer jwt-token" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if captured["username"] != "alice" || captured["password"] != "secret" || captured["captchavalue"] != "123456" {
		t.Fatalf("captured fields = %v", captured)
	}
	if captured["extra_field"] != "kept" {
		t.Fatalf("extra field was dropped: %v", captured)
	}
	if captured["ip_address"] != "203.0.113.9" {
		t.Fatalf("ip_address = %v", captured["ip_address"])
	}
	if nested, _ := captured["nested"].(string); !strings.Contains(nested, `"a":1`) {
		t.Fatalf("nested field = %v", captured["nested"])
	}
}

func TestRuntimeSubmitSupportsFormAndMultipart(t *testing.T) {
	indexPath := writeTestIndex(t, "<html></html>")

	var mu sync.Mutex
	received := []map[string]any{}
	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/container_token/" {
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "token"})
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		received = append(received, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer controlPlane.Close()

	srv := newRuntimeServer(testRuntimeConfig(indexPath, controlPlane.URL))
	server := httptest.NewServer(srv.handler())
	defer server.Close()

	// URL-encoded form
	form := "username=bob&password=pw&captchavalue=999&custom=yes"
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/submit", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Real-IP", "198.51.100.7")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("form submit status = %d", resp.StatusCode)
	}

	// Multipart form
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("username", "carol")
	_ = w.WriteField("password", "mpw")
	_ = w.WriteField("multipart_extra", "preserved")
	_ = w.Close()
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/api/submit", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Forwarded-For", "2001:db8::1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("received %d submissions", len(received))
	}
	if received[0]["username"] != "bob" || received[0]["custom"] != "yes" || received[0]["ip_address"] != "198.51.100.7" {
		t.Fatalf("form payload = %v", received[0])
	}
	if received[1]["username"] != "carol" || received[1]["multipart_extra"] != "preserved" || received[1]["ip_address"] != "2001:db8::1" {
		t.Fatalf("multipart payload = %v", received[1])
	}
}

func TestRuntimeHealthcheckFlag(t *testing.T) {
	indexPath := writeTestIndex(t, "<html></html>")
	srv := newRuntimeServer(testRuntimeConfig(indexPath, ""))
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_fp_health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer health.Close()

	if code := runHealthcheck(health.URL + "/_fp_health"); code != 0 {
		t.Fatalf("healthcheck exit = %d, want 0", code)
	}
	if code := runHealthcheck(health.URL + "/other"); code != 1 {
		t.Fatalf("healthcheck failure exit = %d, want 1", code)
	}
	_ = srv
}

func TestLoadRuntimeConfigDefaultsNonPrivilegedHTTPSPort(t *testing.T) {
	t.Setenv("USE_HTTPS", "true")
	t.Setenv("PORT", "")
	cfg := loadRuntimeConfig()
	if cfg.Port != 8443 {
		t.Fatalf("default HTTPS port = %d, want 8443", cfg.Port)
	}
	if got := healthcheckURL(cfg); got != "https://127.0.0.1:8443/_fp_health" {
		t.Fatalf("healthcheckURL = %q", got)
	}
}
