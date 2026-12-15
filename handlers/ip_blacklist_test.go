package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"spearhook/config"
	"spearhook/models"
)

func setupIPBlacklistTest(t *testing.T) (*gorm.DB, models.User) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "blacklist.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	config.DB = db
	user := models.User{Username: "admin", Role: models.UserRoleAdmin}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	return db, user
}

func postBlacklist(t *testing.T, router *gin.Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/ip-blacklist/", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	return rec
}

func TestCreateIPBlacklistEntrySupportsCustomPublicIP(t *testing.T) {
	db, user := setupIPBlacklistTest(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/ip-blacklist/", func(c *gin.Context) {
		c.Set("user", user)
	}, CreateIPBlacklistEntry)

	rec := postBlacklist(t, router, `{"ip_address":"203.0.113.10","reason":"manual","enabled":false}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var count int64
	if err := db.Model(&models.IPBlacklist{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("entries = %d, want 1", count)
	}

	rec = postBlacklist(t, router, `{"ip_address":"203.0.113.10","reason":"again","enabled":false}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCreateIPBlacklistEntryRejectsPrivateAndReserved(t *testing.T) {
	_, user := setupIPBlacklistTest(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/ip-blacklist/", func(c *gin.Context) {
		c.Set("user", user)
	}, CreateIPBlacklistEntry)

	for _, body := range []string{
		`{"ip_address":"10.0.0.1","enabled":false}`,
		`{"ip_address":"192.168.1.0/24","enabled":false}`,
		`{"ip_address":"0.0.0.0/0","enabled":false}`,
		`{"ip_address":"::1","enabled":false}`,
	} {
		rec := postBlacklist(t, router, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status = %d, want 400; response=%s", body, rec.Code, rec.Body.String())
		}
	}
}
