package platform

import (
	"context"
	"testing"
)

func TestFormatRuntimeEnvReportSanitizesForNonAdmin(t *testing.T) {
	rep := RuntimeEnvReport{
		Docker: RuntimeCheckItem{OK: true, Summary: "Docker 27.3.1", Detail: "API 1.47 · linux/amd64"},
		Flask:  RuntimeCheckItem{OK: true, Summary: "Python 3.11 · flask, flask_cors, requests", Detail: "/usr/bin/python3"},
	}
	adminView := formatRuntimeEnvReport(rep, true)
	if adminView.Docker.Detail == "" || adminView.Flask.Detail == "" {
		t.Fatalf("admin should keep details: %+v", adminView)
	}
	opView := formatRuntimeEnvReport(rep, false)
	if opView.Docker.Detail != "" || opView.Flask.Detail != "" {
		t.Fatalf("non-admin should strip details: %+v", opView)
	}
	if !opView.Docker.OK || !opView.Flask.OK {
		t.Fatalf("non-admin should preserve ok flags: %+v", opView)
	}
}

func TestCheckRuntimeEnvironmentReturnsBothChecks(t *testing.T) {
	ClearEnvCheckCache()
	rep := CheckRuntimeEnvironment(context.Background(), RuntimeEnvOptions{
		Refresh:          true,
		IncludeSensitive: true,
	})
	if rep.CheckedAt.IsZero() {
		t.Fatal("expected checked_at to be populated")
	}
	if rep.Docker.Summary == "" {
		t.Fatal("expected docker summary to be populated")
	}
	if rep.Flask.Summary == "" {
		t.Fatal("expected flask summary to be populated")
	}
}
