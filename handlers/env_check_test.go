package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"spearhook/models"
	"spearhook/platform"

	"github.com/gin-gonic/gin"
)

func TestGetEnvironmentCheckReturnsDocker(t *testing.T) {
	platform.ClearEnvCheckCache()
	gin.SetMode(gin.TestMode)

	call := func(role models.UserRole) platform.RuntimeEnvReport {
		router := gin.New()
		router.GET("/api/system/env-check/", func(c *gin.Context) {
			c.Set("user", models.User{ID: 1, Username: "tester", Role: role})
			GetEnvironmentCheck(c)
		})
		req := httptest.NewRequest(http.MethodGet, "/api/system/env-check/?refresh=1", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var rep platform.RuntimeEnvReport
		if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return rep
	}

	adminRep := call(models.UserRoleAdmin)
	if adminRep.Docker.Summary == "" {
		t.Fatalf("expected docker summary, got %+v", adminRep)
	}

	opRep := call(models.UserRoleOperator)
	if opRep.Docker.Detail != "" {
		t.Fatalf("operator should not receive detail paths/errors: %+v", opRep)
	}
}
