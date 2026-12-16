package platform

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"

	"gorm.io/gorm"
)

const (
	runtimeImageSourceGoMod = "module spearhook-runtime\n\ngo 1.24.0\n"

	runtimeDockerfileBase = `WORKDIR /app
ENV INDEX_HTML_PATH=/app/index.html \
    CONTAINER_SSL_CERT_PATH=/app/certificates/cert.pem \
    CONTAINER_SSL_KEY_PATH=/app/certificates/key.pem \
    PORT=5000
EXPOSE 5000 8443
USER 65534:65534
ENTRYPOINT ["/spearhook-runtime"]
`

	runtimeDockerfileFromBinary = `FROM scratch
COPY spearhook-runtime /spearhook-runtime
COPY index.html /app/index.html
COPY cert.pem /app/certificates/cert.pem
COPY key.pem /app/certificates/key.pem
%s` + runtimeDockerfileBase

	runtimeDockerfileFromSource = `FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/spearhook-runtime .
FROM scratch
COPY --from=build /out/spearhook-runtime /spearhook-runtime
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY index.html /app/index.html
COPY cert.pem /app/certificates/cert.pem
COPY key.pem /app/certificates/key.pem
%s` + runtimeDockerfileBase
)

var (
	embeddedRuntimeSourceMu sync.RWMutex
	embeddedRuntimeSource   string
)

// SetRuntimeSource registers the runtime main.go source embedded in the
// control-plane binary, allowing the shared runtime image to be built even
// when no prebuilt runtime binary is present on disk.
func SetRuntimeSource(source string) {
	embeddedRuntimeSourceMu.Lock()
	embeddedRuntimeSource = source
	embeddedRuntimeSourceMu.Unlock()
}

// DockerProjectRuntimeDir is the per-project runtime directory for Docker mode.
func DockerProjectRuntimeDir(projectID uint) string {
	return filepath.Join("data", "docker_apps", fmt.Sprintf("project_%d", projectID))
}

// DockerProjectRuntimeIndexPath is the rendered index.html path mounted into
// the project container.
func DockerProjectRuntimeIndexPath(projectID uint) string {
	return filepath.Join(DockerProjectRuntimeDir(projectID), "index.html")
}

// PrepareDockerProjectRuntime validates the project page and writes the
// rendered index.html into the project's runtime directory. It returns the
// absolute path of the rendered file.
func PrepareDockerProjectRuntime(project *models.Project) (string, error) {
	if project == nil {
		return "", errors.New("project is required")
	}
	if project.ID == 0 {
		return "", errors.New("project ID is required")
	}
	if strings.TrimSpace(project.HtmlFilePath) == "" {
		return "", errors.New("no HTML file uploaded")
	}
	if _, err := os.Stat(project.HtmlFilePath); err != nil {
		return "", fmt.Errorf("HTML file not found: %w", err)
	}

	project.FrontendRoute = NormalizeRoutePath(project.FrontendRoute, "/")
	project.ContainerRoute = NormalizeRoutePath(project.ContainerRoute, "/api/submit")

	rendered, err := utils.RenderProjectHTMLFile(project.HtmlFilePath, ProjectHTMLVars(project))
	if err != nil {
		return "", fmt.Errorf("failed to render HTML: %w", err)
	}

	dir := DockerProjectRuntimeDir(project.ID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create runtime directory: %w", err)
	}
	target := DockerProjectRuntimeIndexPath(project.ID)
	temp, err := os.CreateTemp(dir, "index-*.html")
	if err != nil {
		return "", fmt.Errorf("failed to create rendered index.html: %w", err)
	}
	tempName := temp.Name()
	if _, err := temp.Write(rendered); err != nil {
		_ = temp.Close()
		_ = os.Remove(tempName)
		return "", fmt.Errorf("failed to write rendered index.html: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return "", fmt.Errorf("failed to close rendered index.html: %w", err)
	}
	if err := os.Chmod(tempName, 0644); err != nil {
		_ = os.Remove(tempName)
		return "", fmt.Errorf("failed to set rendered index.html permissions: %w", err)
	}
	if err := os.Rename(tempName, target); err != nil {
		_ = os.Remove(tempName)
		return "", fmt.Errorf("failed to install rendered index.html: %w", err)
	}
	absPath, err := filepath.Abs(target)
	if err != nil {
		return target, nil
	}
	return absPath, nil
}

func dockerProjectRuntimeManifest(project *models.Project) string {
	if project == nil {
		return ""
	}
	return fmt.Sprintf("shared runtime image: %s\nfrontend route: %s\ncontainer route: %s\nrendered index.html: %s",
		utils.RuntimeImageName,
		NormalizeRoutePath(project.FrontendRoute, "/"),
		NormalizeRoutePath(project.ContainerRoute, "/api/submit"),
		DockerProjectRuntimeIndexPath(project.ID),
	)
}

func runtimeSystemCACert() []byte {
	for _, candidate := range []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/pki/tls/certs/ca-certificates.crt",
		"/etc/ssl/cert.pem",
	} {
		content, err := os.ReadFile(candidate)
		if err == nil && len(content) > 0 {
			return content
		}
	}
	return nil
}

// inspectLinuxELFArch checks whether data is a Linux ELF executable/PIE binary
// and returns its normalized Go architecture name (e.g. amd64, arm64).
func inspectLinuxELFArch(data []byte) (string, error) {
	file, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("not an ELF binary: %w", err)
	}
	defer file.Close()

	if file.OSABI != elf.ELFOSABI_NONE && file.OSABI != elf.ELFOSABI_LINUX {
		return "", fmt.Errorf("unsupported ELF OSABI %v", file.OSABI)
	}
	if file.Type != elf.ET_EXEC && file.Type != elf.ET_DYN {
		return "", fmt.Errorf("unsupported ELF type %v", file.Type)
	}

	switch file.Machine {
	case elf.EM_X86_64:
		return "amd64", nil
	case elf.EM_AARCH64:
		return "arm64", nil
	case elf.EM_386:
		return "386", nil
	case elf.EM_ARM:
		return "arm", nil
	case elf.EM_PPC64:
		if file.ByteOrder == binary.LittleEndian {
			return "ppc64le", nil
		}
		return "ppc64", nil
	case elf.EM_S390:
		return "s390x", nil
	case elf.EM_RISCV:
		if file.Class == elf.ELFCLASS64 {
			return "riscv64", nil
		}
		return "", fmt.Errorf("unsupported 32-bit RISC-V ELF binary")
	default:
		return "", fmt.Errorf("unsupported ELF machine %v", file.Machine)
	}
}

func findRuntimeBinary(targetArch string) ([]byte, bool, error) {
	targetArch = utils.NormalizeDockerArch(targetArch)
	if targetArch == "" {
		targetArch = utils.NormalizeDockerArch(runtime.GOARCH)
	}

	if override := strings.TrimSpace(os.Getenv("SPEARHOOK_RUNTIME_BINARY")); override != "" {
		content, err := os.ReadFile(override)
		if err != nil {
			return nil, false, fmt.Errorf("failed to read SPEARHOOK_RUNTIME_BINARY %q: %w", override, err)
		}
		arch, err := inspectLinuxELFArch(content)
		if err != nil {
			return nil, false, fmt.Errorf("SPEARHOOK_RUNTIME_BINARY %q is not a valid Linux ELF binary: %w", override, err)
		}
		if targetArch != "" && arch != targetArch {
			return nil, false, fmt.Errorf("SPEARHOOK_RUNTIME_BINARY %q is linux/%s, but Docker daemon requires linux/%s", override, arch, targetArch)
		}
		return content, true, nil
	}

	candidates := []string{}
	if executable, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(executable)
		if targetArch != "" {
			candidates = append(candidates, filepath.Join(exeDir, "spearhook-runtime-linux-"+targetArch))
		}
		candidates = append(candidates, filepath.Join(exeDir, "spearhook-runtime"))
	}
	if targetArch != "" {
		candidates = append(candidates,
			"spearhook-runtime-linux-"+targetArch,
			filepath.Join("release", "spearhook-runtime-linux-"+targetArch),
		)
	}
	candidates = append(candidates,
		"spearhook-runtime",
		filepath.Join("release", "spearhook-runtime"),
	)

	seen := map[string]struct{}{}
	for _, candidate := range candidates {
		clean := filepath.Clean(candidate)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			continue
		}
		content, err := os.ReadFile(clean)
		if err != nil || len(content) == 0 {
			continue
		}
		arch, err := inspectLinuxELFArch(content)
		if err != nil {
			log.Printf("[DockerBuild] skipping incompatible runtime binary %s: %v", clean, err)
			continue
		}
		if targetArch != "" && arch != targetArch {
			log.Printf("[DockerBuild] skipping runtime binary %s (linux/%s != target linux/%s)", clean, arch, targetArch)
			continue
		}
		return content, true, nil
	}
	return nil, false, nil
}

func findRuntimeSource() (string, bool) {
	embeddedRuntimeSourceMu.RLock()
	embedded := embeddedRuntimeSource
	embeddedRuntimeSourceMu.RUnlock()
	if strings.TrimSpace(embedded) != "" {
		return embedded, true
	}
	candidates := []string{
		filepath.Join("cmd", "spearhook-runtime", "main.go"),
		filepath.Join("..", "cmd", "spearhook-runtime", "main.go"),
		filepath.Join("..", "..", "cmd", "spearhook-runtime", "main.go"),
	}
	if executable, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(exeDir, "cmd", "spearhook-runtime", "main.go"),
			filepath.Join(exeDir, "..", "cmd", "spearhook-runtime", "main.go"),
		)
	}
	for _, candidate := range candidates {
		content, err := os.ReadFile(candidate)
		if err == nil && len(content) > 0 {
			return string(content), true
		}
	}
	return "", false
}

// RuntimeImageDockerfile returns the Dockerfile used to build the shared
// runtime image from either a prebuilt binary or embedded Go source.
func RuntimeImageDockerfile(withBinary bool, withCA bool) string {
	caFragment := ""
	if withCA {
		caFragment = "COPY cacert.pem /cacert.pem\nENV SSL_CERT_FILE=/cacert.pem\n"
	}
	if withBinary {
		return fmt.Sprintf(runtimeDockerfileFromBinary, caFragment)
	}
	return fmt.Sprintf(runtimeDockerfileFromSource, caFragment)
}

// EnsureRuntimeImage makes sure the shared spearhook-runtime image exists in
// the local Docker daemon for the daemon's target architecture, building it on
// demand from a matching prebuilt Linux ELF binary or embedded Go source.
func EnsureRuntimeImage(ctx context.Context, dockerClient *utils.DockerClient) error {
	if dockerClient == nil {
		return errors.New("docker client is required")
	}
	targetArch := dockerClient.DaemonArchitecture(ctx)
	if targetArch == "" {
		targetArch = utils.NormalizeDockerArch(runtime.GOARCH)
	}

	exists, imageArch, err := dockerClient.ImageArchitecture(ctx, utils.RuntimeImageName)
	if err != nil {
		return err
	}
	if exists {
		if targetArch == "" || imageArch == "" || imageArch == targetArch {
			return nil
		}
		log.Printf("[DockerBuild] existing %s image is linux/%s, rebuilding for Docker daemon linux/%s", utils.RuntimeImageName, imageArch, targetArch)
	}

	files := map[string][]byte{
		"index.html": []byte("<!doctype html><html><body></body></html>"),
		"cert.pem":   {},
		"key.pem":    {},
	}
	caCert := runtimeSystemCACert()
	if len(caCert) > 0 {
		files["cacert.pem"] = caCert
	}

	binary, ok, err := findRuntimeBinary(targetArch)
	if err != nil {
		return err
	}
	if ok {
		files["spearhook-runtime"] = binary
		dockerfile := RuntimeImageDockerfile(true, len(caCert) > 0)
		return dockerClient.BuildImageFromFiles(ctx, utils.RuntimeImageName, dockerfile, files)
	}
	source, ok := findRuntimeSource()
	if !ok {
		return errors.New("spearhook-runtime binary/source not found; rebuild the control plane or set SPEARHOOK_RUNTIME_BINARY")
	}
	files["main.go"] = []byte(source)
	files["go.mod"] = []byte(runtimeImageSourceGoMod)
	dockerfile := RuntimeImageDockerfile(false, len(caCert) > 0)
	return dockerClient.BuildImageFromFiles(ctx, utils.RuntimeImageName, dockerfile, files)
}

// StartDockerBuild marks the project as building and prepares the runtime
// files in the background. Docker projects no longer build per-project images;
// all containers share the single spearhook-runtime image.
func StartDockerBuild(project *models.Project) error {
	if project == nil {
		return &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if NormalizedProjectRunMode(project.RunMode) != models.ProjectRunModeDocker {
		return &LocalProjectError{Status: 400, Message: "built-in local projects do not need a Docker image; use project_action start"}
	}
	if project.BuildStatus == models.BuildStatusBuilding {
		return &LocalProjectError{Status: 409, Message: "a build is already in progress"}
	}
	if strings.TrimSpace(project.HtmlFilePath) == "" {
		return &LocalProjectError{Status: 400, Message: "no HTML file uploaded; create the project with a page first"}
	}

	db := config.GetDB()
	taskID := fmt.Sprintf("task_%d_%d", project.ID, time.Now().Unix())
	project.BuildStatus = models.BuildStatusBuilding
	project.TaskID = taskID
	project.ContainerLog = "preparing shared runtime files"
	if err := db.Save(project).Error; err != nil {
		return &LocalProjectError{Status: 500, Message: "failed to update project build status"}
	}
	go runDockerBuild(project.ID)
	return nil
}

func runDockerBuild(projectID uint) {
	db := config.GetDB()
	var project models.Project
	if err := db.Preload("Robots").First(&project, projectID).Error; err != nil {
		return
	}
	_, err := PrepareDockerProjectRuntime(&project)
	if err != nil {
		saveDockerBuildFailure(db, projectID, "Runtime preparation failed: "+err.Error())
		return
	}
	_ = saveDockerBuildSuccess(db, projectID, utils.RuntimeImageName, dockerProjectRuntimeManifest(&project))
}

// saveDockerBuildSuccess writes the build result using DB column names. Using
// field names here silently breaks Updates (container_code/container_log do not
// exist; the columns are flask_code/flask_log).
func saveDockerBuildSuccess(db *gorm.DB, projectID uint, image, code string) error {
	return db.Model(&models.Project{}).Where("id = ?", projectID).Updates(map[string]any{
		"build_status": models.BuildStatusSuccess,
		"docker_image": image,
		"flask_code":   code,
		"flask_log":    "Shared runtime ready: " + image,
	}).Error
}

func saveDockerBuildFailure(db *gorm.DB, projectID uint, message string) error {
	return db.Model(&models.Project{}).Where("id = ?", projectID).Updates(map[string]any{
		"build_status": models.BuildStatusFailed,
		"flask_log":    message,
	}).Error
}

// BuildDockerImage synchronously prepares runtime files and ensures the shared
// runtime image is available.
func BuildDockerImage(project *models.Project) (string, string, error) {
	if project == nil {
		return "", "", fmt.Errorf("project is required")
	}
	if _, err := PrepareDockerProjectRuntime(project); err != nil {
		return "", "", err
	}
	dockerClient, err := utils.NewDockerClient()
	if err != nil {
		return "", "", fmt.Errorf("failed to connect to Docker: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := EnsureRuntimeImage(ctx, dockerClient); err != nil {
		return "", "", err
	}
	return utils.RuntimeImageName, dockerProjectRuntimeManifest(project), nil
}
