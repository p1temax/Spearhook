package platform

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"spearhook/utils"
)

type RuntimeCheckItem struct {
	OK         bool   `json:"ok"`
	Summary    string `json:"summary"`
	Detail     string `json:"detail,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
}

type RuntimeEnvReport struct {
	CheckedAt time.Time        `json:"checked_at"`
	Docker    RuntimeCheckItem `json:"docker"`
	Flask     RuntimeCheckItem `json:"flask"`
}

type RuntimeEnvOptions struct {
	Refresh          bool
	IncludeSensitive bool
}

const runtimeEnvCacheTTL = 30 * time.Second

var (
	runtimeEnvMu       sync.Mutex
	runtimeEnvCached   *RuntimeEnvReport
	runtimeEnvCachedAt time.Time
)

// ClearEnvCheckCache drops the in-memory cache (used by tests).
func ClearEnvCheckCache() {
	runtimeEnvMu.Lock()
	runtimeEnvCached = nil
	runtimeEnvCachedAt = time.Time{}
	runtimeEnvMu.Unlock()
}

// CheckRuntimeEnvironment detects host Docker daemon and local Flask runtime.
func CheckRuntimeEnvironment(ctx context.Context, opts RuntimeEnvOptions) RuntimeEnvReport {
	if !opts.Refresh {
		runtimeEnvMu.Lock()
		if runtimeEnvCached != nil && time.Since(runtimeEnvCachedAt) < runtimeEnvCacheTTL {
			rep := *runtimeEnvCached
			runtimeEnvMu.Unlock()
			return formatRuntimeEnvReport(rep, opts.IncludeSensitive)
		}
		runtimeEnvMu.Unlock()
	}

	if ctx == nil {
		ctx = context.Background()
	}

	var rep RuntimeEnvReport
	rep.CheckedAt = time.Now()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		rep.Docker = checkDockerDaemon(ctx)
	}()
	go func() {
		defer wg.Done()
		rep.Flask = checkFlaskEnv(ctx)
	}()
	wg.Wait()

	runtimeEnvMu.Lock()
	copied := rep
	runtimeEnvCached = &copied
	runtimeEnvCachedAt = time.Now()
	runtimeEnvMu.Unlock()

	return formatRuntimeEnvReport(rep, opts.IncludeSensitive)
}

func formatRuntimeEnvReport(rep RuntimeEnvReport, includeSensitive bool) RuntimeEnvReport {
	if includeSensitive {
		return rep
	}
	rep.Docker.Detail = ""
	rep.Flask.Detail = ""
	return rep
}

func checkDockerDaemon(ctx context.Context) RuntimeCheckItem {
	start := time.Now()
	cli, err := utils.NewDockerClient()
	if err != nil {
		return RuntimeCheckItem{
			OK:         false,
			Summary:    "Docker daemon unreachable",
			Detail:     err.Error(),
			Suggestion: "Start Docker daemon and verify DOCKER_HOST or /var/run/docker.sock permissions",
			LatencyMs:  time.Since(start).Milliseconds(),
		}
	}
	defer cli.Close()

	verCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ver, err := cli.ServerVersion(verCtx)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return RuntimeCheckItem{
			OK:        true,
			Summary:   "Docker daemon reachable",
			LatencyMs: elapsed,
		}
	}
	return RuntimeCheckItem{
		OK:        true,
		Summary:   fmt.Sprintf("Docker %s", ver.Version),
		Detail:    fmt.Sprintf("API %s · %s/%s", ver.APIVersion, ver.Os, ver.Arch),
		LatencyMs: elapsed,
	}
}

func checkFlaskEnv(ctx context.Context) RuntimeCheckItem {
	start := time.Now()
	pyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := utils.ProbePythonEnvironment(pyCtx)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return RuntimeCheckItem{
			OK:         false,
			Summary:    "Python 3 not available",
			Detail:     err.Error(),
			Suggestion: "Install python3 and run: python3 -m pip install flask flask-cors requests",
			LatencyMs:  elapsed,
		}
	}
	if len(info.MissingDeps) > 0 {
		pipNames := make([]string, 0, len(info.MissingDeps))
		for _, dep := range info.MissingDeps {
			if dep == "flask_cors" {
				pipNames = append(pipNames, "flask-cors")
			} else {
				pipNames = append(pipNames, dep)
			}
		}
		return RuntimeCheckItem{
			OK:         false,
			Summary:    "Missing: " + strings.Join(info.MissingDeps, ", "),
			Detail:     strings.TrimSpace(info.Version + " · " + info.Path),
			Suggestion: fmt.Sprintf("%s -m pip install %s", filepath.Base(info.Path), strings.Join(pipNames, " ")),
			LatencyMs:  elapsed,
		}
	}
	ver := info.Version
	if ver == "" {
		ver = "Python 3"
	}
	return RuntimeCheckItem{
		OK:        true,
		Summary:   ver + " · flask, flask_cors, requests",
		Detail:    info.Path,
		LatencyMs: elapsed,
	}
}
