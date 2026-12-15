package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAINativeTargetDocShape locks the product+architecture target vision doc
// that answers “做成 AI Native 应该是什么样 / 什么架构”.
func TestAINativeTargetDocShape(t *testing.T) {
	root := findModuleRoot(t)
	targetPath := filepath.Join(root, "docs", "ai-native-target.md")
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read %s: %v", targetPath, err)
	}
	doc := string(raw)
	if strings.TrimSpace(doc) == "" {
		t.Fatal("docs/ai-native-target.md is empty")
	}

	// (a) product / target experience and (b) architecture sections in Chinese.
	for _, heading := range []string{
		"## 1. 应该是什么样（产品形态）",
		"## 2. 什么架构（目标控制面）",
	} {
		if !strings.Contains(doc, heading) {
			t.Errorf("missing required heading %q", heading)
		}
	}

	// Five AI Native dimensions (or clear equivalents) as checkable outcomes.
	for _, needle := range []string{
		"默认入口",
		"能力即工具",
		"多步编排",
		"人在回路",
		"同一大脑",
	} {
		if !strings.Contains(doc, needle) {
			t.Errorf("product section missing dimension %q", needle)
		}
	}

	// Workbench retention + whitelist / no model-authored landing HTML.
	for _, needle := range []string{
		"工作台",
		"白名单",
		"不得**直接发明",
		"模型只编排，平台只执行",
	} {
		if !strings.Contains(doc, needle) {
			t.Errorf("target doc missing required safety/principle wording %q", needle)
		}
	}

	// Layered control-plane flow at outcome level.
	for _, needle := range []string{
		"编排器",
		"SSE",
		"audit",
		"AI Profile",
		"Tool",
	} {
		if !strings.Contains(doc, needle) {
			t.Errorf("architecture section missing layer cue %q", needle)
		}
	}

	// Discoverable from docs/README.md.
	indexRaw, err := os.ReadFile(filepath.Join(root, "docs", "README.md"))
	if err != nil {
		t.Fatalf("read docs/README.md: %v", err)
	}
	index := string(indexRaw)
	if !strings.Contains(index, "ai-native-target.md") {
		t.Fatal("docs/README.md must index ai-native-target.md")
	}
	if !strings.Contains(index, "应该是什么样") && !strings.Contains(index, "目标形态") {
		t.Fatal("docs/README.md index row should describe the target-vision doc")
	}
}

func findModuleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getcwd: %v", err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found from working directory")
		}
		dir = parent
	}
}
