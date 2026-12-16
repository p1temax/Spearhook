package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"spearhook/config"
	"spearhook/models"
	"spearhook/platform"
	"spearhook/utils"
)

type credentialSubmissionInput = platform.CredentialSubmissionInput

type credentialEventView struct {
	ID           uint64    `json:"id"`
	EventID      string    `json:"event_id"`
	SubmissionID string    `json:"submission_id"`
	Stage        string    `json:"stage"`
	Username     string    `json:"username"`
	Password     string    `json:"password"`
	CaptchaValue string    `json:"captchavalue"`
	IPAddress    string    `json:"ip_address"`
	IPLocation   string    `json:"ip_location"`
	UserAgent    string    `json:"user_agent"`
	Source       string    `json:"source"`
	CreatedAt    time.Time `json:"created_at"`
}

type credentialAccountView struct {
	ID           uint                 `json:"id"`
	ProjectID    uint                 `json:"project_id"`
	Username     string               `json:"username"`
	UsernameKey  string               `json:"username_key"`
	FirstSeenAt  time.Time            `json:"first_seen_at"`
	LastSeenAt   time.Time            `json:"last_seen_at"`
	EventCount   int64                `json:"event_count"`
	AttemptCount int64                `json:"attempt_count"`
	LatestIP     string               `json:"latest_ip"`
	LatestEvent  *credentialEventView `json:"latest_event,omitempty"`
}

func stringField(fields map[string]any, key string) string {
	if fields == nil {
		return ""
	}
	value, ok := fields[key]
	if !ok || value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func recordCredentialSubmission(db *gorm.DB, in credentialSubmissionInput) (*models.CredentialSubmissionEvent, error) {
	return platform.RecordCredentialSubmission(db, in)
}

func decodeCredentialEvent(event models.CredentialSubmissionEvent) credentialEventView {
	view := credentialEventView{
		ID: event.ID, EventID: event.EventID, SubmissionID: event.SubmissionID,
		Stage: event.Stage, IPAddress: event.IPAddress, IPLocation: event.IPLocation,
		UserAgent: event.UserAgent, Source: event.Source, CreatedAt: event.CreatedAt,
	}
	raw, err := utils.Decrypt(event.PayloadEnc)
	if err != nil {
		return view
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return view
	}
	view.Username = stringField(fields, "username")
	view.Password = stringField(fields, "password")
	view.CaptchaValue = stringField(fields, "captchavalue")
	return view
}

func loadProjectForUser(c *gin.Context, projectID string) (models.Project, models.User, bool) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return models.Project{}, models.User{}, false
	}
	var project models.Project
	if err := scopeByOwner(config.GetDB(), user).First(&project, projectID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return models.Project{}, models.User{}, false
	}
	return project, user, true
}

func GetCredentialAccounts(c *gin.Context) {
	project, _, ok := loadProjectForUser(c, c.Param("id"))
	if !ok {
		return
	}
	db := config.GetDB()
	var accounts []models.CredentialAccount
	if err := db.Where("project_id = ?", project.ID).Order("last_seen_at DESC").Find(&accounts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load credential accounts"})
		return
	}
	out := make([]credentialAccountView, 0, len(accounts))
	for _, account := range accounts {
		item := credentialAccountView{
			ID: account.ID, ProjectID: account.ProjectID, Username: account.UsernameRaw,
			UsernameKey: account.UsernameKey, FirstSeenAt: account.FirstSeenAt,
			LastSeenAt: account.LastSeenAt, EventCount: account.EventCount,
			AttemptCount: account.AttemptCount, LatestIP: account.LatestIP,
		}
		if account.LatestEventID != "" {
			var event models.CredentialSubmissionEvent
			if err := db.Where("event_id = ?", account.LatestEventID).First(&event).Error; err == nil {
				view := decodeCredentialEvent(event)
				item.LatestEvent = &view
			}
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, out)
}

func GetCredentialAccountAttempts(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var account models.CredentialAccount
	if err := db.First(&account, c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential account not found"})
		return
	}
	var project models.Project
	if err := scopeByOwner(db, user).First(&project, account.ProjectID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential account not found"})
		return
	}
	var attempts []models.CredentialAttempt
	if err := db.Where("account_id = ?", account.ID).Order("started_at DESC").Find(&attempts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load attempts"})
		return
	}
	c.JSON(http.StatusOK, attempts)
}

func GetCredentialAttemptEvents(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var attempt models.CredentialAttempt
	if err := db.First(&attempt, c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential attempt not found"})
		return
	}
	var project models.Project
	if err := scopeByOwner(db, user).First(&project, attempt.ProjectID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential attempt not found"})
		return
	}
	var events []models.CredentialSubmissionEvent
	if err := db.Where("submission_id = ?", attempt.SubmissionID).Order("created_at ASC").Find(&events).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load events"})
		return
	}
	out := make([]credentialEventView, 0, len(events))
	for _, event := range events {
		out = append(out, decodeCredentialEvent(event))
	}
	c.JSON(http.StatusOK, out)
}

func GetCredentialEvent(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var event models.CredentialSubmissionEvent
	if err := db.First(&event, c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential event not found"})
		return
	}
	var project models.Project
	if err := scopeByOwner(db, user).First(&project, event.ProjectID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential event not found"})
		return
	}
	c.JSON(http.StatusOK, decodeCredentialEvent(event))
}

// BackfillCredentialEvents converts legacy Credential rows into immutable
// submission events on first boot after the schema upgrade. It is idempotent.
func BackfillCredentialEvents(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	var rows []models.Credential
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		eventID := fmt.Sprintf("legacy-%d", row.ID)
		var count int64
		if err := db.Model(&models.CredentialSubmissionEvent{}).
			Where("event_id = ?", eventID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		stage := "credentials"
		if strings.TrimSpace(row.CaptchaValue) != "" {
			stage = "captcha"
		}
		if _, err := recordCredentialSubmission(db, credentialSubmissionInput{
			ProjectID: row.ProjectID, SubmissionID: fmt.Sprintf("legacy-%d", row.ID),
			EventID: eventID, Stage: stage,
			Fields: map[string]any{
				"username": row.Username, "password": row.Password,
				"captchavalue": row.CaptchaValue, "ip_address": row.IPAddress,
			},
			IPAddress: row.IPAddress, IPLocation: row.IPLocation,
			Source: "legacy", CreatedAt: row.CreatedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}
