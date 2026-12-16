package utils

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
	"spearhook/config"
)

const (
	// RuntimeImageName is the single shared lightweight Go runtime image used
	// by every Docker-mode project.
	RuntimeImageName = "spearhook-runtime:latest"
	// RequiredProjectBaseImage is kept as a compatibility alias.
	RequiredProjectBaseImage = RuntimeImageName

	// RuntimeContainerIndexPath is where the rendered landing page is mounted
	// read-only inside project containers.
	RuntimeContainerIndexPath = "/app/index.html"

	ContainerLabelManaged     = "spearhook.managed"
	ContainerLabelProjectID   = "spearhook.project_id"
	ContainerLabelProjectName = "spearhook.project_name"
)

// DockerClient wraps of Docker client
type DockerClient struct {
	*client.Client
}

type containerHTTPSConfig struct {
	Enabled           bool
	HostCertPath      string
	HostKeyPath       string
	ContainerCertPath string
	ContainerKeyPath  string
}

// NewDockerClient creates a new Docker client. When DOCKER_HOST is not set, it
// also resolves the active Docker CLI context and common user-space sockets
// (OrbStack, Docker Desktop, Colima, Rancher Desktop).
func NewDockerClient() (*DockerClient, error) {
	if strings.TrimSpace(os.Getenv("DOCKER_HOST")) != "" {
		return connectDockerClient(client.FromEnv, client.WithAPIVersionNegotiation())
	}

	candidates := resolveDockerHostCandidates()
	var lastErr error
	for _, host := range candidates {
		opts := []client.Opt{client.FromEnv, client.WithAPIVersionNegotiation()}
		if host != "" {
			opts = append(opts, client.WithHost(host))
		}
		cli, err := connectDockerClient(opts...)
		if err == nil {
			return cli, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("failed to connect to Docker daemon")
}

func connectDockerClient(opts ...client.Opt) (*DockerClient, error) {
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, err := cli.Ping(ctx); err != nil {
		_ = cli.Close()
		return nil, fmt.Errorf("failed to connect to Docker daemon: %w", err)
	}

	return &DockerClient{Client: cli}, nil
}

func resolveDockerHostCandidates() []string {
	var out []string
	seen := map[string]struct{}{}
	add := func(host string) {
		host = strings.TrimSpace(host)
		if _, exists := seen[host]; exists {
			return
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}

	home, _ := os.UserHomeDir()
	dockerConfigDir := strings.TrimSpace(os.Getenv("DOCKER_CONFIG"))
	if dockerConfigDir == "" && home != "" {
		dockerConfigDir = filepath.Join(home, ".docker")
	}
	if ctxHost := readActiveDockerContextHost(dockerConfigDir, os.Getenv("DOCKER_CONTEXT")); ctxHost != "" {
		add(ctxHost)
	}

	// Default SDK endpoint (e.g. unix:///var/run/docker.sock).
	add("")

	// Common user-space sockets on macOS / Linux desktop runtimes.
	if home != "" {
		for _, rel := range []string{
			".orbstack/run/docker.sock",
			".docker/run/docker.sock",
			".colima/default/docker.sock",
			".rd/docker.sock",
		} {
			sockPath := filepath.Join(home, rel)
			if info, err := os.Stat(sockPath); err == nil && !info.IsDir() {
				add("unix://" + sockPath)
			}
		}
	}

	return out
}

func readActiveDockerContextHost(dockerConfigDir, envContext string) string {
	if dockerConfigDir == "" {
		return ""
	}
	ctxName := strings.TrimSpace(envContext)
	if ctxName == "" {
		raw, err := os.ReadFile(filepath.Join(dockerConfigDir, "config.json"))
		if err != nil {
			return ""
		}
		var cfg struct {
			CurrentContext string `json:"currentContext"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return ""
		}
		ctxName = strings.TrimSpace(cfg.CurrentContext)
	}
	if ctxName == "" || ctxName == "default" {
		return ""
	}

	matches, err := filepath.Glob(filepath.Join(dockerConfigDir, "contexts", "meta", "*", "meta.json"))
	if err != nil {
		return ""
	}
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta struct {
			Name      string `json:"Name"`
			Endpoints struct {
				Docker struct {
					Host string `json:"Host"`
				} `json:"docker"`
			} `json:"Endpoints"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		if meta.Name == ctxName {
			return strings.TrimSpace(meta.Endpoints.Docker.Host)
		}
	}
	return ""
}

// NormalizeDockerArch converts Docker daemon / uname architecture strings
// (e.g. x86_64, aarch64) to Go-style GOARCH names (e.g. amd64, arm64).
func NormalizeDockerArch(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "amd64", "x86_64", "x64":
		return "amd64"
	case "arm64", "aarch64", "arm64v8":
		return "arm64"
	case "386", "i386", "i686", "x86":
		return "386"
	case "arm", "armhf", "armv6", "armv6l", "armv7", "armv7l":
		return "arm"
	case "ppc64le":
		return "ppc64le"
	case "ppc64":
		return "ppc64"
	case "s390x":
		return "s390x"
	case "riscv64":
		return "riscv64"
	default:
		return strings.ToLower(strings.TrimSpace(arch))
	}
}

// DaemonArchitecture returns the normalized CPU architecture (e.g. amd64, arm64)
// of the target Docker daemon, or empty string if it cannot be determined.
func (d *DockerClient) DaemonArchitecture(ctx context.Context) string {
	if d == nil || d.Client == nil {
		return ""
	}
	if ver, err := d.Client.ServerVersion(ctx); err == nil {
		if arch := NormalizeDockerArch(ver.Arch); arch != "" {
			return arch
		}
	}
	if info, err := d.Client.Info(ctx); err == nil {
		if arch := NormalizeDockerArch(info.Architecture); arch != "" {
			return arch
		}
	}
	return ""
}

// ImageExists reports whether an image is already available in the local Docker daemon.
func (d *DockerClient) ImageExists(ctx context.Context, image string) (bool, error) {
	exists, _, err := d.ImageArchitecture(ctx, image)
	return exists, err
}

// ImageArchitecture reports whether an image exists in the Docker daemon and
// returns its normalized architecture (e.g. amd64, arm64).
func (d *DockerClient) ImageArchitecture(ctx context.Context, image string) (bool, string, error) {
	inspect, _, err := d.Client.ImageInspectWithRaw(ctx, image)
	if err == nil {
		return true, NormalizeDockerArch(inspect.Architecture), nil
	}
	if errdefs.IsNotFound(err) {
		return false, "", nil
	}
	return false, "", fmt.Errorf("failed to inspect Docker image %s: %w", image, err)
}

// PullImage downloads an image and streams Docker's progress to output.
func (d *DockerClient) PullImage(ctx context.Context, imageRef string, output io.Writer) error {
	response, err := d.Client.ImagePull(ctx, imageRef, image.PullOptions{})
	if err != nil {
		return fmt.Errorf("failed to pull Docker image %s: %w", imageRef, err)
	}
	defer response.Close()
	if _, err := io.Copy(output, response); err != nil {
		return fmt.Errorf("failed to read Docker pull progress for %s: %w", imageRef, err)
	}
	return nil
}

// BuildImage builds a Docker image from a directory using its Dockerfile.
func (d *DockerClient) BuildImage(ctx context.Context, buildContext string, imageName string) error {
	dockerfileBytes, err := os.ReadFile(filepath.Join(buildContext, "Dockerfile"))
	if err != nil {
		return fmt.Errorf("failed to read Dockerfile: %w", err)
	}
	files := map[string][]byte{}
	err = filepath.WalkDir(buildContext, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(buildContext, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "Dockerfile" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = content
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to read build context: %w", err)
	}
	return d.BuildImageFromFiles(ctx, imageName, string(dockerfileBytes), files)
}

// BuildImageFromFiles builds a Docker image from an in-memory file map.
func (d *DockerClient) BuildImageFromFiles(ctx context.Context, imageName string, dockerfile string, files map[string][]byte) error {
	var buffer bytes.Buffer
	tw := tar.NewWriter(&buffer)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	writeFile := func(name string, content []byte, mode int64) error {
		header := &tar.Header{
			Name:    name,
			Mode:    mode,
			Size:    int64(len(content)),
			ModTime: time.Now(),
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		_, err := tw.Write(content)
		return err
	}

	if err := writeFile("Dockerfile", []byte(dockerfile), 0644); err != nil {
		return fmt.Errorf("failed to write Dockerfile to build context: %w", err)
	}
	for _, name := range names {
		mode := int64(0644)
		if strings.HasSuffix(name, "spearhook-runtime") {
			mode = 0755
		}
		if err := writeFile(name, files[name], mode); err != nil {
			return fmt.Errorf("failed to write %s to build context: %w", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("failed to close build context: %w", err)
	}

	buildOptions := types.ImageBuildOptions{
		Dockerfile:  "Dockerfile",
		Tags:        []string{imageName},
		Remove:      true,
		ForceRemove: true,
		NoCache:     false,
	}
	buildResponse, err := d.Client.ImageBuild(ctx, &buffer, buildOptions)
	if err != nil {
		return fmt.Errorf("failed to build image: %w", err)
	}
	defer buildResponse.Body.Close()

	type buildMessage struct {
		Stream      string `json:"stream"`
		Error       string `json:"error"`
		ErrorDetail struct {
			Message string `json:"message"`
		} `json:"errorDetail"`
	}
	decoder := json.NewDecoder(buildResponse.Body)
	for {
		var message buildMessage
		if err := decoder.Decode(&message); err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("failed to read build output: %w", err)
		}
		if message.Error != "" {
			return fmt.Errorf("docker build failed: %s", message.Error)
		}
		if message.ErrorDetail.Message != "" {
			return fmt.Errorf("docker build failed: %s", message.ErrorDetail.Message)
		}
		if message.Stream != "" {
			_, _ = io.Copy(io.Discard, strings.NewReader(message.Stream))
		}
	}
	return nil
}

func loadContainerHTTPSConfig(useHTTPS bool, hostCertOverride string, hostKeyOverride string) (containerHTTPSConfig, error) {
	httpsCfg := containerHTTPSConfig{
		Enabled:           useHTTPS,
		ContainerCertPath: strings.TrimSpace(config.ContainerSSLCertPath()),
		ContainerKeyPath:  strings.TrimSpace(config.ContainerSSLKeyPath()),
	}

	if httpsCfg.ContainerCertPath == "" {
		httpsCfg.ContainerCertPath = "/app/certificates/cert.pem"
	}
	if httpsCfg.ContainerKeyPath == "" {
		httpsCfg.ContainerKeyPath = "/app/certificates/key.pem"
	}

	if !httpsCfg.Enabled {
		return httpsCfg, nil
	}

	httpsCfg.HostCertPath = strings.TrimSpace(hostCertOverride)
	httpsCfg.HostKeyPath = strings.TrimSpace(hostKeyOverride)
	if httpsCfg.HostCertPath == "" || httpsCfg.HostKeyPath == "" {
		return httpsCfg, fmt.Errorf("HTTPS is enabled for the project, but SSL certificate or key file is missing")
	}

	absCertPath, err := filepath.Abs(httpsCfg.HostCertPath)
	if err != nil {
		return httpsCfg, fmt.Errorf("failed to resolve project SSL certificate path: %w", err)
	}
	absKeyPath, err := filepath.Abs(httpsCfg.HostKeyPath)
	if err != nil {
		return httpsCfg, fmt.Errorf("failed to resolve project SSL key path: %w", err)
	}

	if _, err := os.Stat(absCertPath); err != nil {
		return httpsCfg, fmt.Errorf("project SSL certificate file is not accessible: %w", err)
	}
	if _, err := os.Stat(absKeyPath); err != nil {
		return httpsCfg, fmt.Errorf("project SSL key file is not accessible: %w", err)
	}

	httpsCfg.HostCertPath = absCertPath
	httpsCfg.HostKeyPath = absKeyPath
	return httpsCfg, nil
}

func (d *DockerClient) removeExistingProjectContainers(ctx context.Context, projectID uint, containerName string) error {
	expectedNames := map[string]struct{}{
		fmt.Sprintf("/%s", containerName):               {},
		fmt.Sprintf("/spearhook-project-%d", projectID): {},
		fmt.Sprintf("/container-app-%d", projectID):     {},
		fmt.Sprintf("/flask-app-%d", projectID):         {},
	}
	projectPrefix := fmt.Sprintf("/%d-", projectID)
	projectIDLabel := strconv.FormatUint(uint64(projectID), 10)

	containers, err := d.Client.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return fmt.Errorf("failed to list existing containers: %w", err)
	}

	for _, existingContainer := range containers {
		shouldRemove := existingContainer.Labels[ContainerLabelProjectID] == projectIDLabel
		if !shouldRemove {
			for _, existingName := range existingContainer.Names {
				if _, ok := expectedNames[existingName]; ok || strings.HasPrefix(existingName, projectPrefix) {
					shouldRemove = true
					break
				}
			}
		}

		if !shouldRemove {
			continue
		}

		if err := d.Client.ContainerRemove(ctx, existingContainer.ID, container.RemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
			return fmt.Errorf("failed to remove existing container %s: %w", existingContainer.ID, err)
		}
	}

	return nil
}

// ProjectContainerConfig describes one project runtime container.
type ProjectContainerConfig struct {
	ImageName       string
	ProjectID       uint
	ProjectName     string
	Port            int
	UseHTTPS        bool
	HostCertPath    string
	HostKeyPath     string
	FrontendRoute   string
	ContainerRoute  string
	IndexHTMLPath   string
	BackendBaseURL  string
	ContainerSecret string
}

func normalizeContainerRoute(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	if !strings.HasPrefix(value, "/") {
		return "/" + value
	}
	return value
}

// ContainerBackendBaseURL is the control-plane origin reachable from project
// containers. It follows config.ServerPort() instead of a hardcoded port.
func ContainerBackendBaseURL() string {
	if override := strings.TrimSpace(os.Getenv("SPEARHOOK_CONTAINER_BACKEND_BASE_URL")); override != "" {
		return strings.TrimRight(override, "/")
	}
	port := config.ServerPort()
	if port <= 0 {
		port = 8000
	}
	return fmt.Sprintf("http://host.docker.internal:%d", port)
}

// RemoveProjectContainers stops and removes containers managed for projectID.
func (d *DockerClient) RemoveProjectContainers(ctx context.Context, projectID uint) error {
	return d.removeExistingProjectContainers(ctx, projectID, projectContainerName(projectID))
}

func projectContainerName(projectID uint) string {
	return fmt.Sprintf("spearhook-project-%d", projectID)
}

// CreateProjectContainer creates the hardened runtime container for a project.
func (d *DockerClient) CreateProjectContainer(ctx context.Context, cfg ProjectContainerConfig) (string, error) {
	imageName := strings.TrimSpace(cfg.ImageName)
	if imageName == "" {
		imageName = RuntimeImageName
	}
	port := cfg.Port
	if port <= 0 {
		port = 8080
	}
	containerName := projectContainerName(cfg.ProjectID)
	httpsConfig, err := loadContainerHTTPSConfig(cfg.UseHTTPS, cfg.HostCertPath, cfg.HostKeyPath)
	if err != nil {
		return "", err
	}

	containerPort := "5000"
	if httpsConfig.Enabled {
		containerPort = "8443"
	}

	if err := d.removeExistingProjectContainers(ctx, cfg.ProjectID, containerName); err != nil {
		return "", err
	}

	backendBaseURL := strings.TrimSpace(cfg.BackendBaseURL)
	if backendBaseURL == "" {
		backendBaseURL = ContainerBackendBaseURL()
	}
	backendBaseURL = strings.TrimRight(backendBaseURL, "/")

	frontendRoute := normalizeContainerRoute(cfg.FrontendRoute, "/")
	containerRoute := normalizeContainerRoute(cfg.ContainerRoute, "/api/submit")

	containerEnv := []string{
		fmt.Sprintf("PROJECT_ID=%d", cfg.ProjectID),
		fmt.Sprintf("PROJECT_NAME=%s", cfg.ProjectName),
		fmt.Sprintf("FRONTEND_ROUTE=%s", frontendRoute),
		fmt.Sprintf("CONTAINER_ROUTE=%s", containerRoute),
		"BACKEND_BASE_URL=" + backendBaseURL,
		"CONTAINER_SECRET=" + cfg.ContainerSecret,
		fmt.Sprintf("USE_HTTPS=%t", httpsConfig.Enabled),
		fmt.Sprintf("CONTAINER_SSL_CERT_PATH=%s", httpsConfig.ContainerCertPath),
		fmt.Sprintf("CONTAINER_SSL_KEY_PATH=%s", httpsConfig.ContainerKeyPath),
		"INDEX_HTML_PATH=" + RuntimeContainerIndexPath,
		"PORT=" + containerPort,
	}

	binds := []string{}
	if strings.TrimSpace(cfg.IndexHTMLPath) != "" {
		absIndexPath, err := filepath.Abs(cfg.IndexHTMLPath)
		if err != nil {
			return "", fmt.Errorf("failed to resolve rendered index.html path: %w", err)
		}
		if _, err := os.Stat(absIndexPath); err != nil {
			return "", fmt.Errorf("rendered index.html is not accessible: %w", err)
		}
		binds = append(binds, fmt.Sprintf("%s:%s:ro", absIndexPath, RuntimeContainerIndexPath))
	}
	if httpsConfig.Enabled {
		binds = append(binds,
			fmt.Sprintf("%s:%s:ro", httpsConfig.HostCertPath, httpsConfig.ContainerCertPath),
			fmt.Sprintf("%s:%s:ro", httpsConfig.HostKeyPath, httpsConfig.ContainerKeyPath),
		)
	}

	scheme := "http"
	if httpsConfig.Enabled {
		scheme = "https"
	}
	healthcheckURL := fmt.Sprintf("%s://127.0.0.1:%s/_fp_health", scheme, containerPort)
	pidsLimit := int64(128)

	resp, err := d.Client.ContainerCreate(ctx, &container.Config{
		Image:      imageName,
		User:       "65534:65534",
		Env:        containerEnv,
		WorkingDir: "/app",
		ExposedPorts: nat.PortSet{
			nat.Port(fmt.Sprintf("%s/tcp", containerPort)): struct{}{},
		},
		Labels: map[string]string{
			ContainerLabelManaged:     "true",
			ContainerLabelProjectID:   strconv.FormatUint(uint64(cfg.ProjectID), 10),
			ContainerLabelProjectName: cfg.ProjectName,
		},
		Healthcheck: &container.HealthConfig{
			Test:        []string{"CMD", "/spearhook-runtime", "-healthcheck", healthcheckURL},
			Interval:    30 * time.Second,
			Timeout:     5 * time.Second,
			StartPeriod: 5 * time.Second,
			Retries:     3,
		},
	}, &container.HostConfig{
		PortBindings: nat.PortMap{
			nat.Port(fmt.Sprintf("%s/tcp", containerPort)): []nat.PortBinding{
				{
					HostIP:   "0.0.0.0",
					HostPort: fmt.Sprintf("%d", port),
				},
			},
		},
		Binds: binds,
		RestartPolicy: container.RestartPolicy{
			Name: "unless-stopped",
		},
		ExtraHosts: []string{
			"host.docker.internal:host-gateway",
		},
		Resources: container.Resources{
			Memory:    128 * 1024 * 1024,
			NanoCPUs:  1_000_000_000,
			PidsLimit: &pidsLimit,
		},
		ReadonlyRootfs: true,
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges:true"},
		LogConfig: container.LogConfig{
			Type: "json-file",
			Config: map[string]string{
				"max-size": "10m",
				"max-file": "3",
			},
		},
	}, nil, nil, containerName)

	if err != nil {
		return "", fmt.Errorf("failed to create container: %w", err)
	}

	return resp.ID, nil
}

// CreateContainer keeps the legacy signature and delegates to the hardened
// shared runtime container implementation.
func (d *DockerClient) CreateContainer(ctx context.Context, imageName string, port int, projectID uint, useHTTPS bool, hostCertOverride string, hostKeyOverride string) (string, error) {
	return d.CreateProjectContainer(ctx, ProjectContainerConfig{
		ImageName:       imageName,
		ProjectID:       projectID,
		Port:            port,
		UseHTTPS:        useHTTPS,
		HostCertPath:    hostCertOverride,
		HostKeyPath:     hostKeyOverride,
		FrontendRoute:   "/",
		ContainerRoute:  "/api/submit",
		BackendBaseURL:  ContainerBackendBaseURL(),
		ContainerSecret: config.ContainerSecret(),
	})
}

// StartContainer starts a container
func (d *DockerClient) StartContainer(ctx context.Context, containerID string) error {
	return d.Client.ContainerStart(ctx, containerID, container.StartOptions{})
}

// StopContainer stops a container
func (d *DockerClient) StopContainer(ctx context.Context, containerID string) error {
	timeout := 10
	return d.Client.ContainerStop(ctx, containerID, container.StopOptions{
		Timeout: &timeout,
	})
}

// RemoveContainer removes a container
func (d *DockerClient) RemoveContainer(ctx context.Context, containerID string) error {
	return d.Client.ContainerRemove(ctx, containerID, container.RemoveOptions{
		Force: true,
	})
}

// GetContainerStatus returns status of a container
func (d *DockerClient) GetContainerStatus(ctx context.Context, containerID string) (string, error) {
	containerJSON, err := d.Client.ContainerInspect(ctx, containerID)
	if err != nil {
		return "", fmt.Errorf("failed to inspect container: %w", err)
	}

	if containerJSON.State.Running {
		return "running", nil
	}

	return containerJSON.State.Status, nil
}

// GetContainerLogs returns logs of a container
func (d *DockerClient) GetContainerLogs(ctx context.Context, containerID string) (string, error) {
	options := container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Tail:       "100",
	}

	reader, err := d.Client.ContainerLogs(ctx, containerID, options)
	if err != nil {
		return "", fmt.Errorf("failed to get container logs: %w", err)
	}
	defer reader.Close()

	payload, err := io.ReadAll(reader)
	if err != nil {
		return "", fmt.Errorf("failed to read logs: %w", err)
	}

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer

	if _, err := stdcopy.StdCopy(&stdoutBuf, &stderrBuf, bytes.NewReader(payload)); err != nil {
		return string(payload), nil
	}

	if stderrBuf.Len() == 0 {
		return stdoutBuf.String(), nil
	}

	if stdoutBuf.Len() == 0 {
		return stderrBuf.String(), nil
	}

	return stdoutBuf.String() + "\n" + stderrBuf.String(), nil
}
