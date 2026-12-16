package handlers

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"spearhook/config"
	"spearhook/models"
	"spearhook/platform"
	"spearhook/utils"
)

type robotSummary struct {
	ID        uint               `json:"id"`
	Name      string             `json:"name"`
	RobotType models.RobotType   `json:"robot_type"`
	Status    models.RobotStatus `json:"status"`
}

type projectHealthResponse struct {
	ID              uint                       `json:"id"`
	ProjectID       uint                       `json:"project_id"`
	AgentID         string                     `json:"agent_id"`
	AgentName       string                     `json:"agent_name"`
	RunMode         models.ProjectRunMode      `json:"run_mode"`
	ContainerStatus models.ContainerStatus     `json:"container_status"`
	RuntimeOK       bool                       `json:"runtime_ok"`
	Status          models.ProjectHealthStatus `json:"status"`
	URL             string                     `json:"url"`
	HTTPStatus      int                        `json:"http_status"`
	LatencyMS       int64                      `json:"latency_ms"`
	Message         string                     `json:"message"`
	ErrorMessage    string                     `json:"error_message"`
	CheckedAt       time.Time                  `json:"checked_at"`
	CreatedAt       time.Time                  `json:"created_at"`
}

type projectListResponse struct {
	ID                 uint                   `json:"id"`
	Name               string                 `json:"name"`
	Description        string                 `json:"description"`
	RunMode            models.ProjectRunMode  `json:"run_mode"`
	FrontendRoute      string                 `json:"frontend_route"`
	ContainerRoute     string                 `json:"container_route"`
	UseHTTPS           bool                   `json:"use_https"`
	HasSSLCert         bool                   `json:"has_ssl_cert"`
	ContainerStatus    models.ContainerStatus `json:"container_status"`
	DockerImage        string                 `json:"docker_image"`
	ContainerID        string                 `json:"container_id"`
	Port               uint                   `json:"port"`
	LoginURL           string                 `json:"login_url"`
	QrRelayID          *uint                  `json:"qr_relay_id"`
	BuildStatus        models.BuildStatus     `json:"build_status"`
	DeploymentRevision int64                  `json:"deployment_revision"`
	TaskID             string                 `json:"task_id"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
	RobotIDs           []uint                 `json:"robot_ids"`
	Robots             []robotSummary         `json:"robots"`
	CredentialCount    int                    `json:"credential_count"`
	Health             *projectHealthResponse `json:"health,omitempty"`
	AgentIDs           []uint                 `json:"agent_ids"`
	Deployments        []deploymentResponse   `json:"deployments"`
}

type projectDetailResponse struct {
	ID                 uint                   `json:"id"`
	Name               string                 `json:"name"`
	Description        string                 `json:"description"`
	RunMode            models.ProjectRunMode  `json:"run_mode"`
	FrontendRoute      string                 `json:"frontend_route"`
	ContainerRoute     string                 `json:"container_route"`
	UseHTTPS           bool                   `json:"use_https"`
	HasSSLCert         bool                   `json:"has_ssl_cert"`
	ContainerCode      string                 `json:"container_code"`
	ContainerStatus    models.ContainerStatus `json:"container_status"`
	ContainerLog       string                 `json:"container_log"`
	HtmlFilePath       string                 `json:"html_file_path"`
	DockerImage        string                 `json:"docker_image"`
	ContainerID        string                 `json:"container_id"`
	Port               uint                   `json:"port"`
	LoginURL           string                 `json:"login_url"`
	QrRelayID          *uint                  `json:"qr_relay_id"`
	BuildStatus        models.BuildStatus     `json:"build_status"`
	DeploymentRevision int64                  `json:"deployment_revision"`
	TaskID             string                 `json:"task_id"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
	Robots             []robotSummary         `json:"robots"`
	RobotIDs           []uint                 `json:"robot_ids"`
	Health             *projectHealthResponse `json:"health,omitempty"`
	AgentIDs           []uint                 `json:"agent_ids"`
	Deployments        []deploymentResponse   `json:"deployments"`
}

type projectUpdateRequest struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	RunMode        string `json:"run_mode"`
	FrontendRoute  string `json:"frontend_route"`
	ContainerRoute string `json:"container_route"`
	LoginURL       string `json:"login_url"`
	UseHTTPS       bool   `json:"use_https"`
	Port           uint   `json:"port"`
	Robots         []uint `json:"robots"`
	AgentIDs       []uint `json:"agent_ids"`
	QrRelayID      *uint  `json:"qr_relay_id"`
}

func projectDeploymentResponses(deployments []models.ProjectDeployment) ([]uint, []deploymentResponse) {
	agentIDs := make([]uint, 0, len(deployments))
	items := make([]deploymentResponse, 0, len(deployments))
	for _, deployment := range deployments {
		if deployment.DesiredStatus == models.DeploymentStatusRemoved {
			continue
		}
		agentIDs = append(agentIDs, deployment.AgentID)
		items = append(items, toDeploymentResponse(deployment))
	}
	return agentIDs, items
}

type projectHealthReportRequest struct {
	ProjectID       uint                       `json:"project_id"`
	AgentID         string                     `json:"agent_id"`
	AgentName       string                     `json:"agent_name"`
	RunMode         models.ProjectRunMode      `json:"run_mode"`
	ContainerStatus models.ContainerStatus     `json:"container_status"`
	RuntimeOK       bool                       `json:"runtime_ok"`
	Status          models.ProjectHealthStatus `json:"status"`
	URL             string                     `json:"url"`
	HTTPStatus      int                        `json:"http_status"`
	LatencyMS       int64                      `json:"latency_ms"`
	Message         string                     `json:"message"`
	ErrorMessage    string                     `json:"error_message"`
	CheckedAt       time.Time                  `json:"checked_at"`
}

const (
	localContainerIDPrefix = platform.LocalContainerIDPrefix
	maxHTMLUploadSizeBytes = platform.MaxHTMLUploadSizeBytes
)

var errHTMLFileTooLarge = platform.ErrHTMLFileTooLarge

func toRobotSummaries(robots []models.Robot) []robotSummary {
	summaries := make([]robotSummary, 0, len(robots))
	for _, robot := range robots {
		summaries = append(summaries, robotSummary{
			ID:        robot.ID,
			Name:      robot.Name,
			RobotType: robot.RobotType,
			Status:    robot.Status,
		})
	}
	return summaries
}

func toRobotIDs(robots []models.Robot) []uint {
	ids := make([]uint, 0, len(robots))
	for _, robot := range robots {
		ids = append(ids, robot.ID)
	}
	return ids
}

func toProjectHealthResponse(health models.ProjectHealthCheck) projectHealthResponse {
	return projectHealthResponse{
		ID:              health.ID,
		ProjectID:       health.ProjectID,
		AgentID:         health.AgentID,
		AgentName:       health.AgentName,
		RunMode:         health.RunMode,
		ContainerStatus: health.ContainerStatus,
		RuntimeOK:       health.RuntimeOK,
		Status:          health.Status,
		URL:             health.URL,
		HTTPStatus:      health.HTTPStatus,
		LatencyMS:       health.LatencyMS,
		Message:         health.Message,
		ErrorMessage:    health.ErrorMessage,
		CheckedAt:       health.CheckedAt,
		CreatedAt:       health.CreatedAt,
	}
}

func toProjectHealthResponsePtr(health *models.ProjectHealthCheck) *projectHealthResponse {
	if health == nil {
		return nil
	}
	response := toProjectHealthResponse(*health)
	return &response
}

func toProjectListResponse(project models.Project, health *models.ProjectHealthCheck) projectListResponse {
	agentIDs, deployments := projectDeploymentResponses(project.Deployments)
	return projectListResponse{
		ID:                 project.ID,
		Name:               project.Name,
		Description:        project.Description,
		RunMode:            normalizedProjectRunMode(project.RunMode),
		FrontendRoute:      project.FrontendRoute,
		ContainerRoute:     project.ContainerRoute,
		UseHTTPS:           project.UseHTTPS,
		HasSSLCert:         hasProjectSSLCert(project),
		ContainerStatus:    project.ContainerStatus,
		DockerImage:        project.DockerImage,
		ContainerID:        project.ContainerID,
		Port:               project.Port,
		LoginURL:           project.LoginURL,
		QrRelayID:          project.QrRelayID,
		BuildStatus:        project.BuildStatus,
		DeploymentRevision: project.DeploymentRevision,
		TaskID:             project.TaskID,
		CreatedAt:          project.CreatedAt,
		UpdatedAt:          project.UpdatedAt,
		RobotIDs:           toRobotIDs(project.Robots),
		Robots:             toRobotSummaries(project.Robots),
		CredentialCount:    len(project.Credentials),
		Health:             toProjectHealthResponsePtr(health),
		AgentIDs:           agentIDs,
		Deployments:        deployments,
	}
}

func toProjectDetailResponse(project models.Project, health *models.ProjectHealthCheck) projectDetailResponse {
	agentIDs, deployments := projectDeploymentResponses(project.Deployments)
	return projectDetailResponse{
		ID:                 project.ID,
		Name:               project.Name,
		Description:        project.Description,
		RunMode:            normalizedProjectRunMode(project.RunMode),
		FrontendRoute:      project.FrontendRoute,
		ContainerRoute:     project.ContainerRoute,
		UseHTTPS:           project.UseHTTPS,
		HasSSLCert:         hasProjectSSLCert(project),
		ContainerCode:      project.ContainerCode,
		ContainerStatus:    project.ContainerStatus,
		ContainerLog:       project.ContainerLog,
		HtmlFilePath:       project.HtmlFilePath,
		DockerImage:        project.DockerImage,
		ContainerID:        project.ContainerID,
		Port:               project.Port,
		LoginURL:           project.LoginURL,
		QrRelayID:          project.QrRelayID,
		BuildStatus:        project.BuildStatus,
		DeploymentRevision: project.DeploymentRevision,
		TaskID:             project.TaskID,
		CreatedAt:          project.CreatedAt,
		UpdatedAt:          project.UpdatedAt,
		Robots:             toRobotSummaries(project.Robots),
		RobotIDs:           toRobotIDs(project.Robots),
		Health:             toProjectHealthResponsePtr(health),
		AgentIDs:           agentIDs,
		Deployments:        deployments,
	}
}

func loadLatestProjectHealth(db *gorm.DB, projectID uint) *models.ProjectHealthCheck {
	var health models.ProjectHealthCheck
	if err := db.Where("project_id = ?", projectID).
		Order("checked_at DESC, id DESC").
		First(&health).Error; err != nil {
		return nil
	}
	return &health
}

func loadLatestProjectHealthMap(db *gorm.DB, projects []models.Project) map[uint]*models.ProjectHealthCheck {
	result := make(map[uint]*models.ProjectHealthCheck, len(projects))
	for _, project := range projects {
		if health := loadLatestProjectHealth(db, project.ID); health != nil {
			result[project.ID] = health
		}
	}
	return result
}

func containerRouteFromForm(c *gin.Context) string {
	return c.PostForm("container_route")
}

func containerRouteFromRequest(req projectUpdateRequest) string {
	return req.ContainerRoute
}

func parseRobotIDs(raw string) ([]uint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	if strings.HasPrefix(raw, "[") {
		var ids []uint
		if err := json.Unmarshal([]byte(raw), &ids); err == nil {
			return ids, nil
		}
	}

	raw = strings.Trim(raw, "[]")
	parts := strings.Split(raw, ",")
	ids := make([]uint, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return nil, err
		}
		ids = append(ids, uint(id))
	}
	return ids, nil
}

func loadRobotsByIDs(db *gorm.DB, robotIDs []uint) ([]models.Robot, error) {
	if len(robotIDs) == 0 {
		return nil, nil
	}

	robots := make([]models.Robot, 0, len(robotIDs))
	for _, robotID := range robotIDs {
		var robot models.Robot
		if err := db.First(&robot, robotID).Error; err != nil {
			return nil, err
		}
		robots = append(robots, robot)
	}

	return robots, nil
}

func normalizeRoutePath(value string, defaultValue string) string {
	return platform.NormalizeRoutePath(value, defaultValue)
}

func normalizedProjectRunMode(value models.ProjectRunMode) models.ProjectRunMode {
	return platform.NormalizedProjectRunMode(value)
}

func parseProjectRunMode(value string) (models.ProjectRunMode, error) {
	return platform.ParseProjectRunMode(value)
}

func validateProjectName(value string) error {
	return platform.ValidateProjectName(value)
}

func hasProjectSSLCert(project models.Project) bool {
	return platform.HasProjectSSLCert(project)
}

func localProjectAppDir(projectID uint) string {
	return platform.LocalProjectAppDir(projectID)
}

func localProjectLogPath(projectID uint) string {
	return platform.LocalProjectLogPath(projectID)
}

func makeLocalContainerID(pid int) string {
	return platform.MakeLocalContainerID(pid)
}

func parseLocalContainerPID(containerID string) (int, bool) {
	return platform.ParseLocalContainerPID(containerID)
}

func parseLocalContainerPIDOK(containerID string) bool {
	_, ok := parseLocalContainerPID(containerID)
	return ok
}

func requestBackendBaseURL(c *gin.Context) string {
	scheme := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto"))
	if scheme == "" {
		scheme = "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
	}

	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", config.ServerPort())
	}

	return scheme + "://" + host
}

func projectServiceURL(c *gin.Context, project models.Project) string {
	host := c.Request.Host
	if host == "" {
		host = "127.0.0.1"
	}
	for i, r := range host {
		if r == ':' {
			host = host[:i]
			break
		}
	}

	protocol := "http"
	if project.UseHTTPS {
		protocol = "https"
	}

	route := normalizeRoutePath(project.FrontendRoute, "/")
	if route == "/" {
		route = ""
	}

	return fmt.Sprintf("%s://%s:%d%s", protocol, host, project.Port, route)
}

func readTailFile(path string, maxBytes int64) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}

	offset := int64(0)
	if info.Size() > maxBytes {
		offset = info.Size() - maxBytes
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}

	if offset > 0 {
		return "...日志已截断，仅显示最后部分...\n" + string(content), nil
	}
	return string(content), nil
}

func saveUploadedHTMLFile(c *gin.Context) (string, error) {
	file, header, err := c.Request.FormFile("html_file")
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return "", nil
		}
		return "", err
	}
	defer file.Close()

	limit := int64(maxHTMLUploadSizeBytes) + 1
	if header.Size > 0 && header.Size > maxHTMLUploadSizeBytes {
		return "", errHTMLFileTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > maxHTMLUploadSizeBytes {
		return "", errHTMLFileTooLarge
	}
	return writePreparedHTMLFile(string(raw))
}

func writePreparedHTMLFile(html string) (string, error) {
	return platform.WritePreparedHTMLFile(html)
}

var errPhishingPageNotFound = errors.New("phishing page not found")

func resolveIncomingProjectHTML(c *gin.Context, db *gorm.DB, user models.User) (string, *models.PhishingPage, error) {
	filePath, err := saveUploadedHTMLFile(c)
	if err != nil {
		return "", nil, err
	}
	if filePath != "" {
		return filePath, nil, nil
	}
	pageID := parseOptionalUintString(c.PostForm("phishing_page_id"))
	if pageID == nil {
		return "", nil, nil
	}
	var page models.PhishingPage
	if err := scopeByOwner(db, user).First(&page, *pageID).Error; err != nil {
		return "", nil, errPhishingPageNotFound
	}
	path, err := writePreparedHTMLFile(page.Html)
	if err != nil {
		return "", nil, err
	}
	return path, &page, nil
}

func applyPhishingPageDefaults(project *models.Project, page *models.PhishingPage) {
	platform.ApplyPhishingPageDefaults(project, page)
}

func writeProjectHTMLHTTPError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errHTMLFileTooLarge) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "HTML file exceeds the 30MB upload limit"})
		return true
	}
	if errors.Is(err, errPhishingPageNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Phishing page not found"})
		return true
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to save HTML", "details": err.Error()})
	return true
}

func saveUploadedCertificateFiles(c *gin.Context) (string, string, error) {
	certFile, certHeader, certErr := c.Request.FormFile("ssl_cert_file")
	if certErr == nil {
		defer certFile.Close()
	}

	keyFile, keyHeader, keyErr := c.Request.FormFile("ssl_key_file")
	if keyErr == nil {
		defer keyFile.Close()
	}

	certMissing := errors.Is(certErr, http.ErrMissingFile)
	keyMissing := errors.Is(keyErr, http.ErrMissingFile)

	if certMissing && keyMissing {
		return "", "", nil
	}
	if certMissing || keyMissing {
		return "", "", errors.New("please upload both SSL certificate and key files, or leave both empty")
	}
	if certErr != nil {
		return "", "", certErr
	}
	if keyErr != nil {
		return "", "", keyErr
	}

	uploadDir := "./data/project_certificates"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		return "", "", err
	}

	saveFile := func(file multipart.File, header *multipart.FileHeader, suffix string) (string, error) {
		ext := strings.ToLower(filepath.Ext(header.Filename))
		if ext == "" {
			ext = ".pem"
		}
		filename := fmt.Sprintf("%d_%s%s", time.Now().UnixNano(), suffix, ext)
		filePath := filepath.Join(uploadDir, filename)

		dst, err := os.Create(filePath)
		if err != nil {
			return "", err
		}
		defer dst.Close()

		if _, err := io.Copy(dst, file); err != nil {
			return "", err
		}

		return filePath, nil
	}

	certPath, err := saveFile(certFile, certHeader, "cert")
	if err != nil {
		return "", "", err
	}

	keyPath, err := saveFile(keyFile, keyHeader, "key")
	if err != nil {
		return "", "", err
	}

	return certPath, keyPath, nil
}

// CreateProject creates a new project
func CreateProject(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	var project models.Project
	var selectedAgentIDs []uint

	// Parse multipart form
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to parse form data", "details": err.Error()})
		return
	}

	// Extract form fields
	project.Name = c.PostForm("name")
	project.Name = strings.TrimSpace(project.Name)
	project.Description = c.PostForm("description")
	runMode, err := parseProjectRunMode(c.PostForm("run_mode"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	project.RunMode = runMode
	project.FrontendRoute = c.PostForm("frontend_route")
	project.ContainerRoute = containerRouteFromForm(c)
	project.LoginURL = c.PostForm("login_url")
	project.UseHTTPS = strings.EqualFold(strings.TrimSpace(c.PostForm("use_https")), "true")
	project.QrRelayID = parseOptionalUintString(c.PostForm("qr_relay_id"))
	if !ensureOwnedQrRelay(c, config.GetDB(), user, project.QrRelayID) {
		return
	}

	// Parse port
	portStr := strings.TrimSpace(c.PostForm("port"))
	if portStr != "" {
		port, err := strconv.ParseUint(portStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "port must be between 1 and 65535"})
			return
		}
		if err := platform.ValidatePublicPort(uint(port)); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		project.Port = uint(port)
	}

	// Handle robots array
	robotsStr := c.PostForm("robots")
	if robotsStr != "" {
		db := config.GetDB()
		robotIDs, err := parseRobotIDs(robotsStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid robots field", "details": err.Error()})
			return
		}
		project.Robots, err = loadRobotsByIDs(db, robotIDs)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid robot selection", "details": err.Error()})
			return
		}
	}
	agentsStr := c.PostForm("agent_ids")
	if agentsStr != "" {
		selectedAgentIDs, err = parseRobotIDs(agentsStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid agent_ids field", "details": err.Error()})
			return
		}
	}

	// Handle HTML from upload or Page Builder library.
	filePath, sourcePage, err := resolveIncomingProjectHTML(c, config.GetDB(), user)
	if writeProjectHTMLHTTPError(c, err) {
		return
	}
	if filePath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "HTML page is required"})
		return
	}
	project.HtmlFilePath = filePath
	applyPhishingPageDefaults(&project, sourcePage)

	certPath, keyPath, err := saveUploadedCertificateFiles(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to process SSL certificate files", "details": err.Error()})
		return
	}
	if certPath != "" && keyPath != "" {
		project.SSLCertPath = certPath
		project.SSLKeyPath = keyPath
	}

	if project.UseHTTPS && !hasProjectSSLCert(project) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "SSL certificate and key files are required when SSL is enabled"})
		return
	}

	// Set default values
	project.FrontendRoute = normalizeRoutePath(project.FrontendRoute, "/")
	project.ContainerRoute = normalizeRoutePath(project.ContainerRoute, "/api/submit")
	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode == models.ProjectRunModeLocal && len(selectedAgentIDs) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Built-in local projects cannot bind Agents; switch run mode to docker first"})
		return
	}
	if project.ContainerStatus == "" {
		project.ContainerStatus = models.ContainerStatusStopped
	}
	if project.BuildStatus == "" {
		project.BuildStatus = models.BuildStatusPending
	}
	if project.Port == 0 {
		project.Port = 8080
	}
	if err := platform.ValidatePublicPort(project.Port); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	project.DeploymentRevision = 1

	// Validate required fields
	if err := validateProjectName(project.Name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	project.CreatedBy = user.ID
	db := config.GetDB()
	if !ensureOwnedRobotIDs(c, db, user, robotIDsFromModels(project.Robots)) {
		return
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&project).Error; err != nil {
			return err
		}
		return syncProjectDeployments(tx, &project, selectedAgentIDs)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create project", "details": err.Error()})
		return
	}

	// Reload project with associations
	db.Preload("Robots").Preload("Deployments.Agent").First(&project, project.ID)

	c.JSON(http.StatusCreated, toProjectDetailResponse(project, nil))
}

// GetProjects retrieves all projects
func GetProjects(c *gin.Context) {
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var projects []models.Project

	if err := scopeByOwner(db, user).Preload("Robots").Preload("Deployments.Agent").Preload("Credentials", func(tx *gorm.DB) *gorm.DB {
		return tx.Select("id", "project_id")
	}).Find(&projects).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve projects"})
		return
	}

	healthByProjectID := loadLatestProjectHealthMap(db, projects)
	response := make([]projectListResponse, 0, len(projects))
	for _, project := range projects {
		response = append(response, toProjectListResponse(project, healthByProjectID[project.ID]))
	}

	c.JSON(http.StatusOK, response)
}

// GetProject retrieves a single project by ID
func GetProject(c *gin.Context) {
	id := c.Param("id")
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var project models.Project

	if err := scopeByOwner(db, user).Preload("Robots").Preload("Deployments.Agent").First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}

	c.JSON(http.StatusOK, toProjectDetailResponse(project, loadLatestProjectHealth(db, project.ID)))
}

// UpdateProject updates an existing project
func UpdateProject(c *gin.Context) {
	id := c.Param("id")
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()

	var project models.Project
	if err := scopeByOwner(db, user).Preload("Deployments").First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	ownerID := project.CreatedBy
	oldRunMode := normalizedProjectRunMode(project.RunMode)
	var selectedAgentIDs []uint

	contentType := c.GetHeader("Content-Type")
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to parse form data", "details": err.Error()})
			return
		}

		project.Name = strings.TrimSpace(c.PostForm("name"))
		project.Description = c.PostForm("description")
		runMode, err := parseProjectRunMode(c.PostForm("run_mode"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		project.RunMode = runMode
		project.FrontendRoute = c.PostForm("frontend_route")
		project.ContainerRoute = containerRouteFromForm(c)
		project.LoginURL = c.PostForm("login_url")
		project.UseHTTPS = strings.EqualFold(strings.TrimSpace(c.PostForm("use_https")), "true")
		project.QrRelayID = parseOptionalUintString(c.PostForm("qr_relay_id"))
		selectedAgentIDs, err = parseRobotIDs(c.PostForm("agent_ids"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid agent_ids field", "details": err.Error()})
			return
		}

		portStr := strings.TrimSpace(c.PostForm("port"))
		if portStr != "" {
			port, err := strconv.ParseUint(portStr, 10, 32)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "port must be between 1 and 65535"})
				return
			}
			if err := platform.ValidatePublicPort(uint(port)); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			project.Port = uint(port)
		}

		robotIDs, err := parseRobotIDs(c.PostForm("robots"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid robots field", "details": err.Error()})
			return
		}
		project.Robots, err = loadRobotsByIDs(db, robotIDs)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid robot selection", "details": err.Error()})
			return
		}

		filePath, sourcePage, err := resolveIncomingProjectHTML(c, db, user)
		if writeProjectHTMLHTTPError(c, err) {
			return
		}
		if filePath != "" {
			project.HtmlFilePath = filePath
			applyPhishingPageDefaults(&project, sourcePage)
		}

		certPath, keyPath, err := saveUploadedCertificateFiles(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to process SSL certificate files", "details": err.Error()})
			return
		}
		if certPath != "" && keyPath != "" {
			project.SSLCertPath = certPath
			project.SSLKeyPath = keyPath
		}
	} else {
		var req projectUpdateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
			return
		}

		project.Name = strings.TrimSpace(req.Name)
		project.Description = req.Description
		runMode, err := parseProjectRunMode(req.RunMode)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		project.RunMode = runMode
		project.FrontendRoute = req.FrontendRoute
		project.ContainerRoute = containerRouteFromRequest(req)
		project.LoginURL = req.LoginURL
		project.UseHTTPS = req.UseHTTPS
		project.Port = req.Port
		project.QrRelayID = req.QrRelayID
		selectedAgentIDs = req.AgentIDs

		robots, err := loadRobotsByIDs(db, req.Robots)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid robot selection", "details": err.Error()})
			return
		}
		project.Robots = robots
	}

	if project.Port != 0 {
		if err := platform.ValidatePublicPort(project.Port); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	if !ensureOwnedQrRelay(c, db, user, project.QrRelayID) {
		return
	}

	if project.UseHTTPS && !hasProjectSSLCert(project) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "SSL certificate and key files are required when SSL is enabled"})
		return
	}

	if err := validateProjectName(project.Name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !ensureOwnedRobotIDs(c, db, user, robotIDsFromModels(project.Robots)) {
		return
	}

	project.FrontendRoute = normalizeRoutePath(project.FrontendRoute, "/")
	project.ContainerRoute = normalizeRoutePath(project.ContainerRoute, "/api/submit")
	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode == models.ProjectRunModeLocal && len(selectedAgentIDs) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Built-in local projects cannot bind Agents; switch run mode to docker first"})
		return
	}
	project.CreatedBy = ownerID

	if project.ContainerStatus == models.ContainerStatusRunning && oldRunMode != project.RunMode {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Please stop the running service before changing run mode"})
		return
	}
	if oldRunMode != project.RunMode {
		project.TaskID = ""
		project.DockerImage = ""
		project.ContainerCode = ""
		if project.RunMode == models.ProjectRunModeLocal {
			project.BuildStatus = models.BuildStatusSuccess
			project.ContainerLog = "已切换为内置运行模式，无需构建镜像，可直接启动"
		} else {
			project.BuildStatus = models.BuildStatusPending
			project.ContainerLog = "已切换为 Docker 运行模式，请重新构建镜像"
		}
	}

	project.DeploymentRevision++
	if project.DeploymentRevision < 1 {
		project.DeploymentRevision = 1
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&project).Error; err != nil {
			return err
		}
		if err := tx.Model(&project).Association("Robots").Replace(project.Robots); err != nil {
			return err
		}
		return syncProjectDeployments(tx, &project, selectedAgentIDs)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update project", "details": err.Error()})
		return
	}

	if err := db.Preload("Robots").Preload("Deployments.Agent").First(&project, id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload project"})
		return
	}

	c.JSON(http.StatusOK, toProjectDetailResponse(project, loadLatestProjectHealth(db, project.ID)))
}

// DeleteProject deletes a project
func DeleteProject(c *gin.Context) {
	id := c.Param("id")
	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()

	var project models.Project
	if err := scopeByOwner(db, user).First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}

	// Note: In production, you would also:
	// 1. Stop and remove Docker containers
	// 2. Delete Docker images
	// 3. Delete HTML files
	// 4. Delete associated credentials and messages
	if platform.IsNativeProjectRunning(project.ID) || platform.IsNativeContainerID(project.ContainerID) || strings.HasPrefix(project.ContainerID, localContainerIDPrefix) {
		if err := platform.StopLocalProject(&project); err != nil {
			log.Printf("[DeleteProject] WARNING: failed to stop built-in runtime: %v", err)
		}
	} else if pid, ok := parseLocalContainerPID(project.ContainerID); ok {
		if err := utils.StopLocalProcess(pid); err != nil {
			log.Printf("[DeleteProject] WARNING: failed to stop local process %d: %v", pid, err)
		}
	} else if normalizedProjectRunMode(project.RunMode) == models.ProjectRunModeDocker || project.ContainerID != "" {
		if err := platform.RemoveDockerProjectContainer(&project); err != nil {
			log.Printf("[DeleteProject] WARNING: failed to remove Docker container: %v", err)
		}
	}
	if err := os.RemoveAll(localProjectAppDir(project.ID)); err != nil {
		log.Printf("[DeleteProject] WARNING: failed to remove local app directory: %v", err)
	}
	if err := os.RemoveAll(platform.DockerProjectRuntimeDir(project.ID)); err != nil {
		log.Printf("[DeleteProject] WARNING: failed to remove Docker project runtime directory: %v", err)
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("project_id = ?", project.ID).Delete(&models.ProjectLog{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", project.ID).Delete(&models.AgentTask{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", project.ID).Delete(&models.ProjectDeployment{}).Error; err != nil {
			return err
		}
		return tx.Delete(&project).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete project"})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}

// BuildProject starts the Docker build process
func BuildProject(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.Preload("Robots").First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	// Check if already building
	if project.BuildStatus == models.BuildStatusBuilding {
		c.JSON(http.StatusConflict, gin.H{"status": "already_building", "task_id": project.TaskID})
		return
	}

	// Check if HTML file exists
	if project.HtmlFilePath == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No HTML file uploaded"})
		return
	}

	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode == models.ProjectRunModeLocal && project.ContainerStatus == models.ContainerStatusRunning {
		c.JSON(http.StatusConflict, gin.H{"status": "error", "msg": "内置运行正在运行，无需构建；如需重新加载页面请直接重启项目。"})
		return
	}

	if project.RunMode == models.ProjectRunModeDocker {
		if err := platform.StartDockerBuild(&project); err != nil {
			status := http.StatusInternalServerError
			var localErr *platform.LocalProjectError
			if errors.As(err, &localErr) {
				status = localErr.Status
			}
			c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
			return
		}
		c.JSON(http.StatusAccepted, gin.H{
			"status":   "build_started",
			"run_mode": project.RunMode,
			"task_id":  project.TaskID,
		})
		return
	}

	// Built-in Go runtime does not need Flask code generation or a Docker image;
	// validate that the landing HTML exists and renders cleanly.
	if _, err := os.Stat(project.HtmlFilePath); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "HTML file not found: " + err.Error()})
		return
	}
	if _, err := utils.RenderProjectHTMLFile(project.HtmlFilePath, platform.ProjectHTMLVars(&project)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "Failed to render HTML: " + err.Error()})
		return
	}
	taskID := "task_" + strconv.Itoa(int(project.ID)) + "_" + strconv.FormatInt(time.Now().Unix(), 10)
	project.BuildStatus = models.BuildStatusSuccess
	project.TaskID = taskID
	project.DockerImage = ""
	project.ContainerCode = ""
	project.ContainerLog = "内置 Go 运行时就绪，无需构建镜像或生成脚本，可直接启动"
	if err := db.Save(&project).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update project", "details": err.Error()})
		return
	}
	updateBuildProgress(db, project.ID, 100, "Built-in Go runtime is ready; no build required")

	c.JSON(http.StatusAccepted, gin.H{
		"status":   "ready",
		"run_mode": project.RunMode,
		"task_id":  taskID,
	})
}

// updateBuildProgress updates build progress
func updateBuildProgress(db *gorm.DB, projectID uint, progress int, status string) {
	log.Printf("[Build Background] Progress: %d%% - %s", progress, status)
	// TODO: Store progress in a separate table or use Redis for real-time updates
}

// BuildStatus retrieves the build status of a project
func BuildStatus(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	response := gin.H{
		"status":   project.BuildStatus,
		"run_mode": normalizedProjectRunMode(project.RunMode),
		"progress": gin.H{
			"current":    0,
			"total":      100,
			"percentage": 0,
			"status":     "等待中...",
		},
		"db_status": project.BuildStatus,
	}

	if project.BuildStatus == models.BuildStatusBuilding {
		response["progress"] = gin.H{
			"current":    50,
			"total":      100,
			"percentage": 50,
			"status":     "构建中...",
		}
	}

	if project.BuildStatus == models.BuildStatusSuccess {
		response["progress"] = gin.H{
			"current":    100,
			"total":      100,
			"percentage": 100,
			"status":     "构建成功！",
		}
	}

	if project.BuildStatus == models.BuildStatusFailed {
		response["progress"] = gin.H{
			"current":    100,
			"total":      100,
			"percentage": 100,
			"status":     "构建失败",
		}
	}

	c.JSON(http.StatusOK, response)
}

// StartLocalFlask starts the built-in Go runtime for a local-mode project.
func StartLocalFlask(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.Preload("Robots").First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode != models.ProjectRunModeLocal {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "该项目配置为 Docker 运行，请使用容器启动。"})
		return
	}
	if project.Port == 0 {
		project.Port = 8080
	}
	if err := platform.ValidatePublicPort(project.Port); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": err.Error()})
		return
	}

	if platform.IsNativeProjectRunning(project.ID) {
		c.JSON(http.StatusOK, gin.H{
			"status":       "already_running",
			"run_mode":     "local",
			"container_id": project.ContainerID,
			"port":         project.Port,
			"url":          projectServiceURL(c, project),
		})
		return
	}
	if project.ContainerStatus == models.ContainerStatusRunning && project.ContainerID != "" && !platform.IsNativeContainerID(project.ContainerID) && !strings.HasPrefix(project.ContainerID, localContainerIDPrefix) {
		c.JSON(http.StatusConflict, gin.H{"status": "error", "msg": "Docker 容器正在运行，请先停止后再启动内置运行。"})
		return
	}
	if project.ContainerStatus == models.ContainerStatusStarting || project.ContainerStatus == models.ContainerStatusStopping {
		c.JSON(http.StatusConflict, gin.H{"status": "busy", "msg": "项目正在启动或停止，请稍后再试。"})
		return
	}
	if project.UseHTTPS && !hasProjectSSLCert(project) {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "已启用SSL，但项目未配置证书和私钥文件。"})
		return
	}

	result, err := platform.StartLocalProject(&project, requestBackendBaseURL(c))
	if err != nil {
		status := http.StatusInternalServerError
		var localErr *platform.LocalProjectError
		if errors.As(err, &localErr) {
			status = localErr.Status
		}
		c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
		return
	}
	status := "started"
	if result.AlreadyRunning {
		status = "already_running"
	}
	c.JSON(http.StatusOK, gin.H{
		"status":       status,
		"run_mode":     "local",
		"container_id": project.ContainerID,
		"port":         project.Port,
		"url":          projectServiceURL(c, project),
	})
}

// StopLocalFlask stops the built-in runtime for a project.
func StopLocalFlask(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	_, legacyPID := parseLocalContainerPID(project.ContainerID)
	isLocal := platform.IsNativeContainerID(project.ContainerID) || platform.IsNativeProjectRunning(project.ID) || legacyPID || normalizedProjectRunMode(project.RunMode) == models.ProjectRunModeLocal
	if !isLocal {
		if project.ContainerStatus != models.ContainerStatusRunning {
			c.JSON(http.StatusBadRequest, gin.H{"status": "already_stopped", "msg": "该项目已停止"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "当前运行的不是本地内置服务，请使用容器停止操作。"})
		return
	}
	if project.ContainerStatus != models.ContainerStatusRunning && !platform.IsNativeProjectRunning(project.ID) && !legacyPID {
		c.JSON(http.StatusBadRequest, gin.H{"status": "already_stopped", "msg": "该项目已停止"})
		return
	}

	if err := platform.StopLocalProject(&project); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": "error", "msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":   "stopped",
		"run_mode": "local",
		"msg":      "内置运行服务已停止",
	})
}

// RestartLocalFlask restarts the built-in runtime for a local-mode project.
func RestartLocalFlask(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.Preload("Robots").First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}
	if normalizedProjectRunMode(project.RunMode) != models.ProjectRunModeLocal {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "该项目配置为 Docker 运行，请使用容器重启。"})
		return
	}

	if err := platform.RestartLocalProject(&project); err != nil {
		status := http.StatusInternalServerError
		var localErr *platform.LocalProjectError
		if errors.As(err, &localErr) {
			status = localErr.Status
		}
		c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":       "started",
		"run_mode":     "local",
		"container_id": project.ContainerID,
		"port":         project.Port,
		"url":          projectServiceURL(c, project),
	})
}

// StartContainer starts the shared runtime container for a Docker-mode project.
func StartContainer(c *gin.Context) {
	id := c.Param("id")
	log.Printf("[StartContainer] Starting container for project ID: %s", id)

	db := config.GetDB()
	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		log.Printf("[StartContainer] ERROR: Project not found: %v", err)
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode != models.ProjectRunModeDocker {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "该项目配置为本地内置运行，请使用本地启动。"})
		return
	}
	if (platform.IsNativeProjectRunning(project.ID) || platform.IsNativeContainerID(project.ContainerID) || parseLocalContainerPIDOK(project.ContainerID)) && project.ContainerStatus == models.ContainerStatusRunning {
		c.JSON(http.StatusConflict, gin.H{"status": "error", "msg": "内置运行服务正在运行，请先停止后再启动 Docker 容器。"})
		return
	}

	result, err := platform.StartLocalDockerProject(&project)
	if err != nil {
		status := http.StatusInternalServerError
		var localErr *platform.LocalProjectError
		if errors.As(err, &localErr) {
			status = localErr.Status
		}
		c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
		return
	}
	if result.AlreadyRunning {
		c.JSON(http.StatusConflict, gin.H{"status": "error", "msg": "Docker 容器已在运行。"})
		return
	}

	host := hostOnly(c.Request.Host)
	c.JSON(http.StatusOK, gin.H{
		"status":       "started",
		"container_id": result.ContainerID,
		"port":         project.Port,
		"url":          "http://" + host + ":" + strconv.Itoa(int(project.Port)),
	})
}

// StopContainer stops the generated container for a project.
func StopContainer(c *gin.Context) {
	id := c.Param("id")
	log.Printf("[StopContainer] Stopping container for project ID: %s", id)

	db := config.GetDB()
	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}
	if project.ContainerStatus != models.ContainerStatusRunning {
		c.JSON(http.StatusBadRequest, gin.H{"status": "already_stopped", "msg": "该项目已停止"})
		return
	}
	if platform.IsNativeProjectRunning(project.ID) || platform.IsNativeContainerID(project.ContainerID) || parseLocalContainerPIDOK(project.ContainerID) || normalizedProjectRunMode(project.RunMode) == models.ProjectRunModeLocal {
		if err := platform.StopLocalProject(&project); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": "error", "msg": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status":   "stopped",
			"run_mode": "local",
			"msg":      "内置运行服务已停止",
		})
		return
	}
	if project.ContainerID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "未找到容器ID"})
		return
	}
	if err := platform.StopLocalDockerProject(&project); err != nil {
		status := http.StatusInternalServerError
		var localErr *platform.LocalProjectError
		if errors.As(err, &localErr) {
			status = localErr.Status
		}
		c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status": "stopped",
		"msg":    "容器已成功停止并移除",
	})
}

// RestartContainer restarts the generated container for a project.
func RestartContainer(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}
	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode != models.ProjectRunModeDocker {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "msg": "该项目配置为本地内置运行，请使用本地重启。"})
		return
	}
	if (platform.IsNativeProjectRunning(project.ID) || platform.IsNativeContainerID(project.ContainerID) || parseLocalContainerPIDOK(project.ContainerID)) && project.ContainerStatus == models.ContainerStatusRunning {
		c.JSON(http.StatusConflict, gin.H{"status": "error", "msg": "内置运行服务正在运行，请先停止后再重启 Docker 容器。"})
		return
	}
	if project.ContainerID != "" && project.ContainerStatus == models.ContainerStatusRunning {
		if err := platform.StopLocalDockerProject(&project); err != nil {
			status := http.StatusInternalServerError
			var localErr *platform.LocalProjectError
			if errors.As(err, &localErr) {
				status = localErr.Status
			}
			c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
			return
		}
	}
	project.ContainerID = ""
	project.ContainerStatus = models.ContainerStatusStopped
	if err := db.Save(&project).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": "error", "msg": "更新项目状态失败"})
		return
	}

	result, err := platform.StartLocalDockerProject(&project)
	if err != nil {
		status := http.StatusInternalServerError
		var localErr *platform.LocalProjectError
		if errors.As(err, &localErr) {
			status = localErr.Status
		}
		c.JSON(status, gin.H{"status": "error", "msg": err.Error()})
		return
	}
	host := hostOnly(c.Request.Host)
	c.JSON(http.StatusOK, gin.H{
		"status":       "started",
		"container_id": result.ContainerID,
		"port":         project.Port,
		"url":          "http://" + host + ":" + strconv.Itoa(int(project.Port)),
	})
}

func hostOnly(host string) string {
	for i, r := range host {
		if r == ':' {
			return host[:i]
		}
	}
	return host
}

type projectHTTPProbeResult struct {
	OK         bool
	URL        string
	HTTPStatus int
	LatencyMS  int64
	Error      string
}

func normalizeProjectHealthStatus(status models.ProjectHealthStatus) models.ProjectHealthStatus {
	switch status {
	case models.ProjectHealthStatusHealthy,
		models.ProjectHealthStatusUnhealthy,
		models.ProjectHealthStatusStopped,
		models.ProjectHealthStatusUnknown:
		return status
	default:
		return models.ProjectHealthStatusUnknown
	}
}

func normalizeContainerStatus(status models.ContainerStatus) models.ContainerStatus {
	switch status {
	case models.ContainerStatusRunning,
		models.ContainerStatusStopped,
		models.ContainerStatusStarting,
		models.ContainerStatusStopping:
		return status
	default:
		return models.ContainerStatusStopped
	}
}

func projectProbeBaseURL(project models.Project) string {
	protocol := "http"
	if project.UseHTTPS {
		protocol = "https"
	}
	if project.Port == 0 {
		project.Port = 8080
	}
	return fmt.Sprintf("%s://127.0.0.1:%d", protocol, project.Port)
}

func projectRuntimeHealthURL(project models.Project) string {
	return projectProbeBaseURL(project) + "/_fp_health"
}

func projectRuntimePageURL(project models.Project) string {
	route := normalizeRoutePath(project.FrontendRoute, "/")
	if route == "/" {
		route = ""
	}
	return projectProbeBaseURL(project) + route
}

func probeHTTPURL(ctx context.Context, targetURL string, useHTTPS bool) projectHTTPProbeResult {
	result := projectHTTPProbeResult{URL: targetURL}
	if strings.TrimSpace(targetURL) == "" {
		result.Error = "health check URL is empty"
		return result
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if useHTTPS {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
	}

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req.Header.Set("User-Agent", "FishingPlatformHealthCheck/1.0")

	startedAt := time.Now()
	resp, err := client.Do(req)
	result.LatencyMS = time.Since(startedAt).Milliseconds()
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	result.HTTPStatus = resp.StatusCode
	result.OK = resp.StatusCode >= 200 && resp.StatusCode < 400
	if !result.OK {
		result.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return result
}

func probeProjectHTTP(ctx context.Context, project models.Project) projectHTTPProbeResult {
	healthProbe := probeHTTPURL(ctx, projectRuntimeHealthURL(project), project.UseHTTPS)
	if healthProbe.OK {
		return healthProbe
	}
	if healthProbe.HTTPStatus != http.StatusNotFound && healthProbe.HTTPStatus != http.StatusMethodNotAllowed {
		return healthProbe
	}
	return probeHTTPURL(ctx, projectRuntimePageURL(project), project.UseHTTPS)
}

func dockerStatusToContainerStatus(status string) models.ContainerStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return models.ContainerStatusRunning
	case "created", "restarting":
		return models.ContainerStatusStarting
	case "removing", "paused":
		return models.ContainerStatusStopping
	default:
		return models.ContainerStatusStopped
	}
}

func inspectProjectRuntime(ctx context.Context, project models.Project) (bool, models.ContainerStatus, string, error) {
	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.RunMode == models.ProjectRunModeLocal || platform.IsNativeContainerID(project.ContainerID) || strings.HasPrefix(project.ContainerID, localContainerIDPrefix) {
		if platform.IsNativeProjectRunning(project.ID) {
			return true, models.ContainerStatusRunning, fmt.Sprintf("Built-in runtime is running on port %d", project.Port), nil
		}
		if parseLocalContainerPIDOK(project.ContainerID) && utils.IsTCPPortOpen("127.0.0.1", project.Port, 800*time.Millisecond) {
			return true, models.ContainerStatusRunning, fmt.Sprintf("Legacy local runtime port %d is open", project.Port), nil
		}
		return false, models.ContainerStatusStopped, fmt.Sprintf("Built-in runtime on port %d is stopped", project.Port), nil
	}

	if strings.TrimSpace(project.ContainerID) == "" {
		return false, models.ContainerStatusStopped, "Docker container ID is empty", nil
	}

	dockerClient, err := utils.NewDockerClient()
	if err != nil {
		return false, normalizeContainerStatus(project.ContainerStatus), "Unable to connect to Docker", err
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	status, err := dockerClient.GetContainerStatus(probeCtx, project.ContainerID)
	if err != nil {
		return false, normalizeContainerStatus(project.ContainerStatus), "Unable to inspect Docker container", err
	}

	containerStatus := dockerStatusToContainerStatus(status)
	if containerStatus == models.ContainerStatusRunning {
		return true, containerStatus, "Docker container is running", nil
	}
	return false, containerStatus, "Docker container status is " + status, nil
}

func performProjectHealthCheck(ctx context.Context, project models.Project) models.ProjectHealthCheck {
	project.RunMode = normalizedProjectRunMode(project.RunMode)
	if project.Port == 0 {
		project.Port = 8080
	}

	checkedAt := time.Now()
	health := models.ProjectHealthCheck{
		ProjectID:       project.ID,
		AgentID:         "local",
		AgentName:       "Local Host",
		RunMode:         project.RunMode,
		ContainerStatus: normalizeContainerStatus(project.ContainerStatus),
		Status:          models.ProjectHealthStatusUnknown,
		URL:             projectRuntimeHealthURL(project),
		CheckedAt:       checkedAt,
	}

	runtimeOK, actualStatus, runtimeMessage, err := inspectProjectRuntime(ctx, project)
	health.RuntimeOK = runtimeOK
	health.ContainerStatus = actualStatus
	if err != nil {
		health.Status = models.ProjectHealthStatusUnknown
		health.Message = runtimeMessage
		health.ErrorMessage = err.Error()
		return health
	}
	if !runtimeOK {
		health.Status = models.ProjectHealthStatusStopped
		if project.ContainerStatus == models.ContainerStatusRunning || project.ContainerStatus == models.ContainerStatusStarting {
			health.Message = runtimeMessage + "; local record will be synchronized to stopped"
		} else {
			health.Message = runtimeMessage
		}
		return health
	}

	httpResult := probeProjectHTTP(ctx, project)
	health.URL = httpResult.URL
	health.HTTPStatus = httpResult.HTTPStatus
	health.LatencyMS = httpResult.LatencyMS
	if httpResult.OK {
		health.Status = models.ProjectHealthStatusHealthy
		health.Message = "Runtime is running and HTTP endpoint responded"
		return health
	}

	health.Status = models.ProjectHealthStatusUnhealthy
	health.Message = "Runtime is running but HTTP check failed"
	health.ErrorMessage = httpResult.Error
	return health
}

func syncProjectRuntimeStatusFromHealth(db *gorm.DB, project models.Project, health models.ProjectHealthCheck) {
	updates := map[string]interface{}{}
	switch health.Status {
	case models.ProjectHealthStatusHealthy:
		if project.ContainerStatus != models.ContainerStatusRunning {
			updates["ContainerStatus"] = models.ContainerStatusRunning
			updates["ContainerLog"] = "健康检查确认服务正在运行"
		}
	case models.ProjectHealthStatusStopped:
		if project.ContainerStatus != models.ContainerStatusStopped {
			updates["ContainerStatus"] = models.ContainerStatusStopped
			updates["ContainerLog"] = health.Message
			if strings.HasPrefix(project.ContainerID, localContainerIDPrefix) {
				updates["ContainerID"] = ""
			}
		}
	}

	if len(updates) == 0 {
		return
	}
	if err := db.Model(&models.Project{}).Where("id = ?", project.ID).Updates(updates).Error; err != nil {
		log.Printf("[HealthCheck] failed to sync project %d runtime status: %v", project.ID, err)
	}
}

// CheckProjectHealth checks the current runtime from the platform host and records the result.
func CheckProjectHealth(c *gin.Context) {
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid project ID"})
		return
	}

	db := config.GetDB()
	var project models.Project
	if err := db.First(&project, uint(projectID)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}

	health := performProjectHealthCheck(c.Request.Context(), project)
	if err := db.Create(&health).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save health check", "details": err.Error()})
		return
	}
	syncProjectRuntimeStatusFromHealth(db, project, health)

	c.JSON(http.StatusOK, gin.H{
		"status": health.Status,
		"health": toProjectHealthResponse(health),
	})
}

// GetProjectHealthChecks returns recent health check logs for a project.
func GetProjectHealthChecks(c *gin.Context) {
	projectID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid project ID"})
		return
	}

	limit := 20
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 100 {
		limit = 100
	}

	db := config.GetDB()
	var project models.Project
	if err := db.First(&project, uint(projectID)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	var healthChecks []models.ProjectHealthCheck
	if err := db.Where("project_id = ?", uint(projectID)).
		Order("checked_at DESC, id DESC").
		Limit(limit).
		Find(&healthChecks).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve health checks"})
		return
	}

	response := make([]projectHealthResponse, 0, len(healthChecks))
	for _, health := range healthChecks {
		response = append(response, toProjectHealthResponse(health))
	}
	c.JSON(http.StatusOK, response)
}

// CreateProjectHealthReport records a health report submitted by a future distributed agent.
func CreateProjectHealthReport(c *gin.Context) {
	var req projectHealthReportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request data"})
		return
	}
	if req.ProjectID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "project_id is required"})
		return
	}

	db := config.GetDB()
	var project models.Project
	if err := db.First(&project, req.ProjectID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}

	if strings.TrimSpace(req.AgentID) == "" {
		req.AgentID = "external"
	}
	if strings.TrimSpace(req.AgentName) == "" {
		req.AgentName = "External Agent"
	}
	if req.RunMode == "" {
		req.RunMode = normalizedProjectRunMode(project.RunMode)
	}
	if req.ContainerStatus == "" {
		req.ContainerStatus = normalizeContainerStatus(project.ContainerStatus)
	}
	if req.CheckedAt.IsZero() {
		req.CheckedAt = time.Now()
	}
	status := normalizeProjectHealthStatus(req.Status)
	if req.Status == "" {
		if req.RuntimeOK {
			status = models.ProjectHealthStatusHealthy
		} else {
			status = models.ProjectHealthStatusUnknown
		}
	}

	health := models.ProjectHealthCheck{
		ProjectID:       project.ID,
		AgentID:         strings.TrimSpace(req.AgentID),
		AgentName:       strings.TrimSpace(req.AgentName),
		RunMode:         normalizedProjectRunMode(req.RunMode),
		ContainerStatus: normalizeContainerStatus(req.ContainerStatus),
		RuntimeOK:       req.RuntimeOK,
		Status:          status,
		URL:             strings.TrimSpace(req.URL),
		HTTPStatus:      req.HTTPStatus,
		LatencyMS:       req.LatencyMS,
		Message:         req.Message,
		ErrorMessage:    req.ErrorMessage,
		CheckedAt:       req.CheckedAt,
	}
	if err := db.Create(&health).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save health report", "details": err.Error()})
		return
	}
	syncProjectRuntimeStatusFromHealth(db, project, health)

	c.JSON(http.StatusCreated, gin.H{
		"status": health.Status,
		"health": toProjectHealthResponse(health),
	})
}

// ContainerLog retrieves the container logs
func ContainerLog(c *gin.Context) {
	id := c.Param("id")
	db := config.GetDB()

	var project models.Project
	if err := db.First(&project, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}
	if !ensureProjectAccess(c, project) {
		return
	}

	isDockerContainer := project.ContainerID != "" && !platform.IsNativeContainerID(project.ContainerID) && !parseLocalContainerPIDOK(project.ContainerID)
	if platform.IsNativeContainerID(project.ContainerID) || platform.IsNativeProjectRunning(project.ID) || parseLocalContainerPIDOK(project.ContainerID) || (normalizedProjectRunMode(project.RunMode) == models.ProjectRunModeLocal && !isDockerContainer) || strings.Contains(project.ContainerLog, "本地 Flask") || strings.Contains(project.ContainerLog, "内置运行") {
		logContent := "=== Built-in Runtime Logs ===\n"
		logContent += "Runtime directory: " + localProjectAppDir(project.ID) + "\n"
		logContent += "Port: " + strconv.Itoa(int(project.Port)) + "\n"
		logContent += "Status: " + string(project.ContainerStatus) + "\n"
		logContent += "=====================================\n\n"

		localLogs, err := readTailFile(localProjectLogPath(project.ID), 64*1024)
		if err != nil {
			legacyPath := filepath.Join(localProjectAppDir(project.ID), "flask.log")
			localLogs, err = readTailFile(legacyPath, 64*1024)
		}
		if err != nil {
			logContent += "Unable to read built-in runtime logs: " + err.Error() + "\n"
		} else {
			logContent += localLogs + "\n"
		}
		logContent += "\nRecent operations:\n" + project.ContainerLog

		c.JSON(http.StatusOK, gin.H{"log": logContent})
		return
	}

	// Fetch actual Docker container logs
	var logContent string

	if project.ContainerStatus == models.ContainerStatusRunning && project.ContainerID != "" {
		// Container is running, fetch real logs from Docker
		dockerClient, err := utils.NewDockerClient()
		if err != nil {
			logContent = "=== Container Logs ===\n"
			logContent += "Error: unable to connect to Docker: " + err.Error() + "\n"
			logContent += "=====================================\n"
			logContent += project.ContainerLog
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			containerLogs, err := dockerClient.GetContainerLogs(ctx, project.ContainerID)
			if err != nil {
				logContent = "=== Container Logs ===\n"
				logContent += "Error: failed to retrieve container logs: " + err.Error() + "\n"
				logContent += "Container ID: " + project.ContainerID + "\n"
				logContent += "=====================================\n"
				logContent += project.ContainerLog
			} else {
				logContent = "=== Container Logs ===\n"
				logContent += "Container ID: " + project.ContainerID + "\n"
				logContent += "Docker image: " + project.DockerImage + "\n"
				logContent += "Port: " + strconv.Itoa(int(project.Port)) + "\n"
				logContent += "=====================================\n\n"
				logContent += containerLogs
			}
		}
	} else {
		// Container is not running
		logContent = "=== Container Logs ===\n"
		logContent += "Status: " + string(project.ContainerStatus) + "\n"
		logContent += "Container ID: " + project.ContainerID + "\n"
		logContent += "Docker image: " + project.DockerImage + "\n"
		logContent += "Port: " + strconv.Itoa(int(project.Port)) + "\n"
		logContent += "=====================================\n\n"

		if project.ContainerStatus == models.ContainerStatusStopped {
			logContent += "The container is stopped; live logs are unavailable.\n\n"
		} else if project.ContainerStatus == models.ContainerStatusStopping {
			logContent += "The container is stopping...\n\n"
		}

		logContent += "Recent operations:\n" + project.ContainerLog
	}

	c.JSON(http.StatusOK, gin.H{"log": logContent})
}

// GetProjectCredentials retrieves credentials for a project
func GetProjectCredentials(c *gin.Context) {
	id := c.Param("id")
	projectID, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid project ID"})
		return
	}

	user, ok := currentUserOrAbort(c)
	if !ok {
		return
	}
	db := config.GetDB()
	var project models.Project
	if err := scopeByOwner(db, user).First(&project, uint(projectID)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
		return
	}

	var credentials []models.Credential
	if err := db.Where("project_id = ?", project.ID).Order("created_at DESC").Find(&credentials).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve credentials"})
		return
	}

	fillCredentialLocations(credentials)
	c.JSON(http.StatusOK, credentials)
}
