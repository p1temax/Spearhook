package platform

import (
	"context"
	"time"

	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"
)

// LocalDockerStartResult describes a local Docker start.
type LocalDockerStartResult struct {
	ContainerID    string
	URL            string
	AlreadyRunning bool
	Log            string
}

// StartLocalDockerProject runs the project's shared runtime container on the
// control-plane host. No per-project image build or Agent is involved.
func StartLocalDockerProject(project *models.Project) (LocalDockerStartResult, error) {
	var out LocalDockerStartResult
	if project == nil {
		return out, &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if NormalizedProjectRunMode(project.RunMode) != models.ProjectRunModeDocker {
		return out, &LocalProjectError{Status: 400, Message: "project is configured for the built-in runtime; use the local runtime"}
	}
	if project.Port == 0 {
		project.Port = 8080
	}
	if err := ValidatePublicPort(project.Port); err != nil {
		return out, &LocalProjectError{Status: 400, Message: err.Error()}
	}
	if project.ContainerStatus == models.ContainerStatusRunning {
		if IsNativeProjectRunning(project.ID) || IsNativeContainerID(project.ContainerID) || IsLegacyLocalContainerID(project.ContainerID) {
			return out, &LocalProjectError{Status: 409, Message: "the built-in runtime is running; stop it before starting the Docker container"}
		}
		if project.ContainerID != "" {
			out.ContainerID = project.ContainerID
			out.URL = ProjectServiceURL(EffectivePublicBaseURL(), *project)
			out.AlreadyRunning = true
			out.Log = project.ContainerLog
			return out, nil
		}
	}
	if project.BuildStatus != models.BuildStatusSuccess || project.DockerImage == "" {
		return out, &LocalProjectError{Status: 400, Message: "project is not built; build the Docker image first"}
	}
	if project.UseHTTPS && !HasProjectSSLCert(*project) {
		return out, &LocalProjectError{Status: 400, Message: "HTTPS is enabled but the project has no certificate/key"}
	}

	indexPath, err := PrepareDockerProjectRuntime(project)
	if err != nil {
		return out, &LocalProjectError{Status: 400, Message: err.Error()}
	}

	dockerClient, err := utils.NewDockerClient()
	if err != nil {
		return out, &LocalProjectError{Status: 500, Message: "failed to connect to Docker: " + err.Error()}
	}

	db := config.GetDB()
	project.ContainerStatus = models.ContainerStatusStarting
	project.ContainerLog = "starting Docker container"
	if err := db.Save(project).Error; err != nil {
		return out, &LocalProjectError{Status: 500, Message: "failed to update project status"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if err := EnsureRuntimeImage(ctx, dockerClient); err != nil {
		project.ContainerStatus = models.ContainerStatusStopped
		project.ContainerLog = "failed to prepare shared runtime image: " + err.Error()
		_ = db.Save(project).Error
		return out, &LocalProjectError{Status: 500, Message: project.ContainerLog}
	}

	containerID, err := dockerClient.CreateProjectContainer(ctx, utils.ProjectContainerConfig{
		ImageName:       utils.RuntimeImageName,
		ProjectID:       project.ID,
		ProjectName:     project.Name,
		Port:            int(project.Port),
		UseHTTPS:        project.UseHTTPS,
		HostCertPath:    project.SSLCertPath,
		HostKeyPath:     project.SSLKeyPath,
		FrontendRoute:   project.FrontendRoute,
		ContainerRoute:  project.ContainerRoute,
		IndexHTMLPath:   indexPath,
		BackendBaseURL:  utils.ContainerBackendBaseURL(),
		ContainerSecret: config.ContainerSecret(),
	})
	if err != nil {
		project.ContainerStatus = models.ContainerStatusStopped
		project.ContainerLog = "failed to create container: " + err.Error()
		_ = db.Save(project).Error
		return out, &LocalProjectError{Status: 500, Message: project.ContainerLog}
	}
	if err := dockerClient.StartContainer(ctx, containerID); err != nil {
		_ = dockerClient.RemoveContainer(ctx, containerID)
		project.ContainerStatus = models.ContainerStatusStopped
		project.ContainerLog = "failed to start container: " + err.Error()
		_ = db.Save(project).Error
		return out, &LocalProjectError{Status: 500, Message: project.ContainerLog}
	}

	project.ContainerStatus = models.ContainerStatusRunning
	project.ContainerID = containerID
	project.ContainerLog = "Docker container running (shared spearhook-runtime image)"
	project.BuildStatus = models.BuildStatusSuccess
	project.DockerImage = utils.RuntimeImageName
	project.ContainerCode = dockerProjectRuntimeManifest(project)
	if err := db.Save(project).Error; err != nil {
		return out, &LocalProjectError{Status: 500, Message: "failed to save container state"}
	}

	out.ContainerID = containerID
	out.URL = ProjectServiceURL(EffectivePublicBaseURL(), *project)
	out.Log = project.ContainerLog
	return out, nil
}

// StopLocalDockerProject stops and removes the local Docker container.
func StopLocalDockerProject(project *models.Project) error {
	if project == nil {
		return &LocalProjectError{Status: 400, Message: "project is required"}
	}
	if project.ContainerStatus != models.ContainerStatusRunning {
		return nil
	}
	if IsNativeProjectRunning(project.ID) || IsNativeContainerID(project.ContainerID) || IsLegacyLocalContainerID(project.ContainerID) {
		return &LocalProjectError{Status: 409, Message: "the built-in runtime is running; use the local stop action"}
	}
	if project.ContainerID == "" {
		return &LocalProjectError{Status: 400, Message: "no Docker container id on this project"}
	}

	dockerClient, err := utils.NewDockerClient()
	if err != nil {
		return &LocalProjectError{Status: 500, Message: "failed to connect to Docker: " + err.Error()}
	}

	db := config.GetDB()
	project.ContainerStatus = models.ContainerStatusStopping
	project.ContainerLog = "stopping Docker container"
	_ = db.Save(project).Error

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := dockerClient.StopContainer(ctx, project.ContainerID); err != nil {
		project.ContainerStatus = models.ContainerStatusRunning
		project.ContainerLog = "failed to stop container: " + err.Error()
		_ = db.Save(project).Error
		return &LocalProjectError{Status: 500, Message: project.ContainerLog}
	}
	// Removal failure is non-fatal once the container is stopped.
	_ = dockerClient.RemoveContainer(ctx, project.ContainerID)

	project.ContainerStatus = models.ContainerStatusStopped
	project.ContainerID = ""
	project.ContainerLog = "Docker container stopped and removed"
	if err := db.Save(project).Error; err != nil {
		return &LocalProjectError{Status: 500, Message: "failed to save stopped state"}
	}
	return nil
}

// RemoveDockerProjectContainer stops and removes any Docker containers belonging
// to the project. Used when deleting a project.
func RemoveDockerProjectContainer(project *models.Project) error {
	if project == nil {
		return nil
	}
	if IsNativeContainerID(project.ContainerID) || IsLegacyLocalContainerID(project.ContainerID) {
		return nil
	}
	dockerClient, err := utils.NewDockerClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if project.ContainerID != "" {
		_ = dockerClient.StopContainer(ctx, project.ContainerID)
		_ = dockerClient.RemoveContainer(ctx, project.ContainerID)
	}
	return dockerClient.RemoveProjectContainers(ctx, project.ID)
}
