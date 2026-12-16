package platform

import (
	"context"
	"fmt"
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

// CheckRuntimeEnvironment detects the host Docker daemon. Local projects use
// the built-in Go runtime and have no external dependency to check.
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

	rep.Docker = checkDockerDaemon(ctx)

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
