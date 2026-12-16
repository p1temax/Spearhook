package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"spearhook/config"
	"spearhook/models"
	"spearhook/platform"
	"spearhook/utils"
)

// CreateRobot creates a new robot
func CreateRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	var robot models.Robot
	if err := c.ShouldBindJSON(&robot); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	locale, err := utils.ParseWebhookLocale(robot.Locale)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	robot.Locale = locale
	if err := validateRobot(robot); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	robot.CreatedBy = user.ID

	db := config.GetDB()
	if err := db.Create(&robot).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create robot"})
		return
	}

	c.JSON(http.StatusCreated, robot)
}

// GetRobots retrieves all robots
func GetRobots(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var robots []models.Robot

	if err := scopeByOwner(db, user).Preload("Projects").Find(&robots).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve robots"})
		return
	}

	c.JSON(http.StatusOK, robots)
}

// GetRobot retrieves a single robot by ID
func GetRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()
	var robot models.Robot

	if err := scopeByOwner(db, user).Preload("Projects").First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	c.JSON(http.StatusOK, robot)
}

// UpdateRobot updates an existing robot
func UpdateRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}
	ownerID := robot.CreatedBy

	if err := c.ShouldBindJSON(&robot); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	locale, err := utils.ParseWebhookLocale(robot.Locale)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	robot.Locale = locale
	if err := validateRobot(robot); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	robot.CreatedBy = ownerID

	if err := db.Save(&robot).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update robot"})
		return
	}

	c.JSON(http.StatusOK, robot)
}

// DeleteRobot deletes a robot
func DeleteRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	if err := db.Delete(&robot).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete robot"})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}

// TestRobot tests a robot's webhook
func TestRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	var req struct {
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}

	result := sendRobotTestMessage(robot, req.Message)
	logEntry := saveRobotPushLog(robot, "test", result)

	statusMessage := "Push channel test sent successfully"
	if result.Status == models.RobotPushStatusFailed {
		statusMessage = "Push channel test failed"
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  result.Status,
		"message": statusMessage,
		"log":     logEntry,
	})
}

// GetRobotPushLogs retrieves push logs for a robot.
func GetRobotPushLogs(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	limit := parsePushLogLimit(c.Query("limit"))

	db := config.GetDB()
	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}
	var logs []models.RobotPushLog
	if err := db.Where("robot_id = ?", robot.ID).Order("created_at DESC").Limit(limit).Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve push logs"})
		return
	}

	c.JSON(http.StatusOK, logs)
}

// CreateRobotPushLog records push logs sent by generated Flask runtimes.
func CreateRobotPushLog(c *gin.Context) {
	var req struct {
		RobotID        uint   `json:"robot_id" binding:"required"`
		Trigger        string `json:"trigger"`
		Status         string `json:"status" binding:"required"`
		Message        string `json:"message"`
		RequestPayload string `json:"request_payload"`
		ResponseStatus int    `json:"response_status"`
		ResponseBody   string `json:"response_body"`
		ErrorMessage   string `json:"error_message"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}

	db := config.GetDB()
	var robot models.Robot
	if err := db.First(&robot, req.RobotID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	status := models.RobotPushStatusFailed
	if req.Status == string(models.RobotPushStatusSuccess) {
		status = models.RobotPushStatusSuccess
	}
	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = "runtime"
	}

	logEntry := models.RobotPushLog{
		RobotID:        robot.ID,
		RobotName:      robot.Name,
		RobotType:      robot.RobotType,
		Trigger:        trigger,
		Status:         status,
		Message:        limitString(req.Message, 2000),
		RequestPayload: limitString(req.RequestPayload, 4000),
		ResponseStatus: req.ResponseStatus,
		ResponseBody:   limitString(req.ResponseBody, 4000),
		ErrorMessage:   limitString(req.ErrorMessage, 2000),
	}

	if err := db.Create(&logEntry).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create push log"})
		return
	}

	c.JSON(http.StatusCreated, logEntry)
}

// GetRobotMessages retrieves messages for a robot
func GetRobotMessages(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).Preload("Projects.Messages").First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	// Collect all messages from all projects
	var messages []models.Message
	for _, project := range robot.Projects {
		messages = append(messages, project.Messages...)
	}

	c.JSON(http.StatusOK, messages)
}

// StartRobot sets robot status to online
func StartRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	robot.Status = "online"
	if err := db.Save(&robot).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start robot"})
		return
	}

	c.JSON(http.StatusOK, robot)
}

// StopRobot sets robot status to offline
func StopRobot(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	id := c.Param("id")
	db := config.GetDB()

	var robot models.Robot
	if err := scopeByOwner(db, user).First(&robot, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Robot not found"})
		return
	}

	robot.Status = "offline"
	if err := db.Save(&robot).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to stop robot"})
		return
	}

	c.JSON(http.StatusOK, robot)
}

type robotPushResult = platform.RobotPushResult

func sendRobotTestMessage(robot models.Robot, customMessage string) robotPushResult {
	return platform.SendRobotTestMessage(robot, customMessage)
}

func buildRobotTestPayload(robot models.Robot, message string) (map[string]interface{}, error) {
	return platform.BuildRobotTestPayload(robot, message)
}

func postRobotWebhook(webhookURL string, payload map[string]interface{}, message string) robotPushResult {
	return platform.PostRobotWebhook(webhookURL, payload, message)
}

func webhookResponseSucceeded(statusCode int, body []byte) (bool, string) {
	return platform.WebhookResponseSucceeded(statusCode, body)
}

func validateRobot(robot models.Robot) error {
	switch robot.RobotType {
	case models.RobotTypeFeishu, models.RobotTypeWecom, models.RobotTypeSlack, models.RobotTypeDingTalk, models.RobotTypeDiscord:
	case models.RobotTypeTelegram:
		if strings.TrimSpace(robot.Secret) == "" {
			return errors.New("telegram chat ID is required")
		}
	default:
		return fmt.Errorf("unsupported robot type: %s", robot.RobotType)
	}
	if strings.TrimSpace(cleanRobotWebhook(robot.Webhook)) == "" {
		return errors.New("webhook URL is required")
	}
	return nil
}

func signedWecomWebhookURL(webhook string, secret string) (string, error) {
	return platform.SignedWebhookURL(webhook, secret)
}

func saveRobotPushLog(robot models.Robot, trigger string, result robotPushResult) models.RobotPushLog {
	return platform.SaveRobotPushLog(config.GetDB(), robot, trigger, result)
}

func parsePushLogLimit(value string) int {
	limit, err := strconv.Atoi(value)
	if err != nil || limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func stringifyPayload(payload map[string]interface{}) string {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func cleanRobotWebhook(value string) string {
	return platform.CleanRobotWebhook(value)
}

func limitString(value string, max int) string {
	if max <= 0 || len(value) <= max {
		return value
	}
	return value[:max]
}
