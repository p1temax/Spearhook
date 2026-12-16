package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"spearhook/config"
	"spearhook/models"
	"spearhook/platform"
	"spearhook/utils"
)

type credentialPayload struct {
	ProjectID    uint   `json:"project_id" form:"project_id"`
	Project      uint   `json:"project" form:"project"`
	Username     string `json:"username" form:"username"`
	Password     string `json:"password" form:"password"`
	CaptchaValue string `json:"captchavalue" form:"captchavalue"`
	IPAddress    string `json:"ip_address" form:"ip_address"`
	SubmissionID string `json:"submission_id" form:"submission_id"`
	EventID      string `json:"event_id" form:"event_id"`
	Stage        string `json:"stage" form:"stage"`
}

func stringifyCredentialValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	default:
		if encoded, err := json.Marshal(typed); err == nil {
			return string(encoded)
		}
		return fmt.Sprint(typed)
	}
}

// parseCredentialRequest extracts every submitted field from JSON, URL-encoded
// form or multipart form requests so nothing is dropped from credential events.
func parseCredentialRequest(c *gin.Context) (map[string]string, error) {
	fields := map[string]string{}
	contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if strings.HasPrefix(contentType, "application/json") {
		var data map[string]any
		decoder := json.NewDecoder(io.LimitReader(c.Request.Body, 1<<20))
		decoder.UseNumber()
		if err := decoder.Decode(&data); err != nil {
			return nil, err
		}
		for key, value := range data {
			if value == nil {
				continue
			}
			fields[key] = stringifyCredentialValue(value)
		}
		return fields, nil
	}
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(32 << 20); err != nil && !errors.Is(err, multipart.ErrMessageTooLarge) {
			return nil, err
		}
	} else if err := c.Request.ParseForm(); err != nil {
		return nil, err
	}
	for key := range c.Request.Form {
		fields[key] = c.Request.FormValue(key)
	}
	if c.Request.MultipartForm != nil {
		for key, values := range c.Request.MultipartForm.Value {
			if len(values) > 0 {
				fields[key] = values[0]
			}
		}
	}
	return fields, nil
}

func credentialField(fields map[string]string, key string) string {
	return fields[key]
}

func credentialEventSource(c *gin.Context) string {
	switch source := strings.TrimSpace(c.GetHeader("X-Spearhook-Source")); source {
	case "docker", "native", "agent":
		return source
	default:
		return "direct"
	}
}

func normalizeSubmittedIP(value string) string {
	return platform.NormalizeSubmittedIP(value)
}

func fillCredentialLocation(credential *models.Credential) {
	if credential.IPLocation != "" || credential.IPAddress == "" {
		return
	}
	credential.IPLocation = utils.LookupIPLocation(credential.IPAddress)
}

func fillCredentialLocations(credentials []models.Credential) {
	for i := range credentials {
		fillCredentialLocation(&credentials[i])
	}
}

// CreateCredential accepts credential/captcha submissions from Docker project
// containers, integrations and the console, preserves every submitted field,
// records the immutable event/projections and pushes bound robots asynchronously.
func CreateCredential(c *gin.Context) {
	fields, err := parseCredentialRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}

	projectRaw := strings.TrimSpace(credentialField(fields, "project_id"))
	if projectRaw == "" {
		projectRaw = strings.TrimSpace(credentialField(fields, "project"))
	}
	projectID64, err := strconv.ParseUint(projectRaw, 10, 32)
	if err != nil || projectID64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Project ID is required"})
		return
	}
	projectID := uint(projectID64)

	username := credentialField(fields, "username")
	password := credentialField(fields, "password")
	captcha := credentialField(fields, "captchavalue")
	submissionID := credentialField(fields, "submission_id")
	eventID := credentialField(fields, "event_id")
	stage := credentialField(fields, "stage")

	sourceIP := normalizeSubmittedIP(credentialField(fields, "ip_address"))
	if sourceIP == "" {
		sourceIP = normalizeSubmittedIP(c.ClientIP())
	}

	db := config.GetDB()
	if isIPBlacklisted(db, sourceIP) {
		c.JSON(http.StatusForbidden, gin.H{"error": "IP is blacklisted"})
		return
	}

	ipLocation := utils.LookupIPLocation(sourceIP)
	credential := models.Credential{
		ProjectID:    projectID,
		Username:     username,
		Password:     password,
		IPAddress:    sourceIP,
		IPLocation:   ipLocation,
		CaptchaValue: captcha,
	}
	if err := db.Create(&credential).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create credential"})
		return
	}

	userAgent := credentialField(fields, "user_agent")
	if userAgent == "" {
		userAgent = c.Request.UserAgent()
	}
	referer := credentialField(fields, "referer")
	if referer == "" {
		referer = c.Request.Referer()
	}

	eventFields := make(map[string]any, len(fields)+8)
	for key, value := range fields {
		eventFields[key] = value
	}
	eventFields["username"] = username
	eventFields["password"] = password
	eventFields["captchavalue"] = captcha
	eventFields["ip_address"] = sourceIP
	eventFields["submission_id"] = submissionID
	eventFields["event_id"] = eventID
	eventFields["stage"] = stage

	event, err := recordCredentialSubmission(db, credentialSubmissionInput{
		ProjectID: projectID, SubmissionID: submissionID, EventID: eventID,
		Stage: stage, Fields: eventFields,
		IPAddress: sourceIP, IPLocation: ipLocation,
		UserAgent: userAgent, Referer: referer,
		Source: credentialEventSource(c), ContentType: c.ContentType(),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record credential event"})
		return
	}

	notifyProjectRobotsAsync(db, projectID, username, password, captcha)

	c.JSON(http.StatusCreated, gin.H{"credential": credential, "event": event})
}

func notifyProjectRobotsAsync(db *gorm.DB, projectID uint, username, password, captcha string) {
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("[Credentials] robot notification panic: %v", recovered)
			}
		}()
		notifyDB := config.GetDB()
		if notifyDB == nil {
			notifyDB = db
		}
		if notifyDB == nil {
			return
		}
		event := platform.RobotNotifyEvent{
			Username: username,
			Password: password,
			Captcha:  captcha,
		}
		var project models.Project
		if err := notifyDB.Select("id", "name", "login_url").First(&project, projectID).Error; err == nil {
			event.ProjectName = project.Name
			event.LoginURL = project.LoginURL
		}
		logs := platform.NotifyProjectRobots(notifyDB, projectID, event)
		for _, entry := range logs {
			if entry.Status != models.RobotPushStatusSuccess {
				log.Printf("[Credentials] webhook push failed for robot #%d (%s): %s", entry.RobotID, entry.RobotName, entry.ErrorMessage)
			}
		}
	}()
}

// GetCredentials retrieves all credentials
func GetCredentials(c *gin.Context) {
	db := config.GetDB()
	var credentials []models.Credential

	if err := db.Preload("Project").Find(&credentials).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve credentials"})
		return
	}

	fillCredentialLocations(credentials)
	c.JSON(http.StatusOK, credentials)
}

// GetCredential retrieves a single credential by ID
func GetCredential(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()
	var credential models.Credential

	if err := db.Preload("Project").First(&credential, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
		return
	}

	fillCredentialLocation(&credential)
	c.JSON(http.StatusOK, credential)
}

// UpdateCredential updates an existing credential
func UpdateCredential(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var credential models.Credential
	if err := db.First(&credential, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
		return
	}

	if err := c.ShouldBindJSON(&credential); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	fillCredentialLocation(&credential)

	if err := db.Save(&credential).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update credential"})
		return
	}

	c.JSON(http.StatusOK, credential)
}

// DeleteCredential deletes a credential
func DeleteCredential(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var credential models.Credential
	if err := db.First(&credential, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
		return
	}

	if err := db.Delete(&credential).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete credential"})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}
