package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadActiveDockerContextHost(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"currentContext":"orbstack"}`), 0600); err != nil {
		t.Fatal(err)
	}
	metaDir := filepath.Join(dir, "contexts", "meta", "abc123")
	if err := os.MkdirAll(metaDir, 0755); err != nil {
		t.Fatal(err)
	}
	metaJSON := `{"Name":"orbstack","Endpoints":{"docker":{"Host":"unix:///tmp/orbstack.sock"}}}`
	if err := os.WriteFile(filepath.Join(metaDir, "meta.json"), []byte(metaJSON), 0600); err != nil {
		t.Fatal(err)
	}

	got := readActiveDockerContextHost(dir, "")
	if got != "unix:///tmp/orbstack.sock" {
		t.Fatalf("got %q, want unix:///tmp/orbstack.sock", got)
	}

	// Default context falls back to empty (SDK default).
	if got := readActiveDockerContextHost(dir, "default"); got != "" {
		t.Fatalf("default context got %q, want empty", got)
	}
}
