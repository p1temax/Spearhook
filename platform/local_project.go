package platform

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"
)

const (
	// LocalContainerIDPrefix marks a ContainerID that refers to a local process.
	LocalContainerIDPrefix = "local:"
)

// LocalProjectError carries the HTTP status the handler should return.
type LocalProjectError struct {
	Status  int
	Message string
}

func (e *LocalProjectError) Error() string { return e.Message }

// HasProjectSSLCert reports whether both certificate and key are configured.
func HasProjectSSLCert(project models.Project) bool {
	return strings.TrimSpace(project.SSLCertPath) != "" && strings.TrimSpace(project.SSLKeyPath) != ""
}

// LocalProjectAppDir is the working directory for a built-in local project.
func LocalProjectAppDir(projectID uint) string {
	return filepath.Join("data", "local_apps", fmt.Sprintf("project_%d", projectID))
}

// LocalProjectLogPath is the runtime log file for a built-in local project.
func LocalProjectLogPath(projectID uint) string {
	return filepath.Join(LocalProjectAppDir(projectID), NativeRuntimeLogName)
}

// MakeLocalContainerID encodes a local PID in the ContainerID field.
func MakeLocalContainerID(pid int) string {
	return fmt.Sprintf("%s%d", LocalContainerIDPrefix, pid)
}

// IsLegacyLocalContainerID reports whether containerID refers to a legacy local process.
func IsLegacyLocalContainerID(containerID string) bool {
	_, ok := ParseLocalContainerPID(containerID)
	return ok
}

// ParseLocalContainerPID extracts a PID from a local ContainerID.
func ParseLocalContainerPID(containerID string) (int, bool) {
	if !strings.HasPrefix(containerID, LocalContainerIDPrefix) {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(containerID, LocalContainerIDPrefix))
	return pid, err == nil && pid > 0
}

// ProjectHTMLVars builds placeholder values for a project's landing HTML.
func ProjectHTMLVars(project *models.Project) utils.ProjectHTMLVars {
	vars := utils.ProjectHTMLVars{SubmitURL: "/api/submit"}
	if project == nil {
		return vars
	}
	vars.SubmitURL = project.ContainerRoute
	vars.RedirectURL = project.LoginURL
	if project.QrRelayID == nil || *project.QrRelayID == 0 {
		return vars
	}
	var relay models.QrRelay
	if err := config.GetDB().Select("id", "slug", "enabled").First(&relay, *project.QrRelayID).Error; err != nil {
		return vars
	}
	if !relay.Enabled || strings.TrimSpace(relay.Slug) == "" {
		return vars
	}
	path := utils.QRRelayPublicPath(relay.Slug)
	if base := EffectivePublicBaseURL(); base != "" {
		vars.QRRelayURL = strings.TrimRight(base, "/") + path
	} else {
		vars.QRRelayURL = path
	}
	return vars
}

// ProjectServiceURL is the local runtime URL (public host, project port, route).
func ProjectServiceURL(publicBase string, project models.Project) string {
	host := "127.0.0.1"
	if parsed, err := url.Parse(strings.TrimSpace(publicBase)); err == nil && parsed.Hostname() != "" {
		host = parsed.Hostname()
	}
	protocol := "http"
	if project.UseHTTPS {
		protocol = "https"
	}
	route := NormalizeRoutePath(project.FrontendRoute, "/")
	if route == "/" {
		route = ""
	}
	return fmt.Sprintf("%s://%s:%d%s", protocol, host, project.Port, route)
}

// LocalProjectStartResult describes a successful local start.
type LocalProjectStartResult struct {
	PID            int
	URL            string
	AlreadyRunning bool
	Log            string
}

// StartLocalProject starts the built-in Go runtime for a local-mode project.
func StartLocalProject(project *models.Project, backendBaseURL string) (LocalProjectStartResult, error) {
	var out LocalProjectStartResult
	if project == nil {
		return out, &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if NormalizedProjectRunMode(project.RunMode) != models.ProjectRunModeLocal {
		return out, &LocalProjectError{Status: 400, Message: "project is configured for Docker; use Docker runtime"}
	}
	if project.Port == 0 {
		project.Port = 8080
	}
	if err := ValidatePublicPort(project.Port); err != nil {
		return out, &LocalProjectError{Status: 400, Message: err.Error()}
	}
	if IsNativeProjectRunning(project.ID) {
		out.URL = ProjectServiceURL(EffectivePublicBaseURL(), *project)
		out.AlreadyRunning = true
		out.Log = project.ContainerLog
		return out, nil
	}
	if project.ContainerStatus == models.ContainerStatusRunning && project.ContainerID != "" && !IsNativeContainerID(project.ContainerID) && !strings.HasPrefix(project.ContainerID, LocalContainerIDPrefix) {
		return out, &LocalProjectError{Status: 409, Message: "a Docker container is running; stop it before starting the built-in runtime"}
	}
	if project.ContainerStatus == models.ContainerStatusStarting || project.ContainerStatus == models.ContainerStatusStopping {
		return out, &LocalProjectError{Status: 409, Message: "project is starting or stopping; retry shortly"}
	}
	if project.UseHTTPS && !HasProjectSSLCert(*project) {
		return out, &LocalProjectError{Status: 400, Message: "HTTPS is enabled but the project has no certificate/key"}
	}
	if err := StartNativeProject(project); err != nil {
		return out, err
	}
	out.URL = ProjectServiceURL(EffectivePublicBaseURL(), *project)
	out.Log = project.ContainerLog
	return out, nil
}

// StopLocalProject stops the built-in runtime (and any legacy local process).
func StopLocalProject(project *models.Project) error {
	if project == nil {
		return &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if pid, ok := ParseLocalContainerPID(project.ContainerID); ok {
		_ = utils.StopLocalProcess(pid)
	}
	if err := StopNativeProject(project.ID); err != nil {
		return err
	}
	project.ContainerStatus = models.ContainerStatusStopped
	project.ContainerID = ""
	project.ContainerLog = "内置运行已停止"
	return nil
}

// RestartLocalProject restarts the built-in runtime for a local-mode project.
func RestartLocalProject(project *models.Project) error {
	if project == nil {
		return &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if NormalizedProjectRunMode(project.RunMode) != models.ProjectRunModeLocal {
		return &LocalProjectError{Status: 400, Message: "project is configured for Docker; use Docker runtime"}
	}
	if pid, ok := ParseLocalContainerPID(project.ContainerID); ok {
		_ = utils.StopLocalProcess(pid)
	}
	return RestartNativeProject(project)
}
