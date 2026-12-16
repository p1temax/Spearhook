package platform

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"spearhook/config"
	"spearhook/models"
	"spearhook/utils"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestDockerBuildResultPersists(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "build.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	config.DB = db

	project := models.Project{Name: "build-result", RunMode: models.ProjectRunModeDocker, BuildStatus: models.BuildStatusBuilding}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}

	if err := saveDockerBuildSuccess(db, project.ID, "8-demo-20260101", "app-code"); err != nil {
		t.Fatal(err)
	}
	var ok models.Project
	if err := db.First(&ok, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	if ok.BuildStatus != models.BuildStatusSuccess || ok.DockerImage != "8-demo-20260101" || ok.ContainerCode != "app-code" {
		t.Fatalf("success state = %+v", ok)
	}
	if ok.ContainerLog != "Shared runtime ready: 8-demo-20260101" {
		t.Fatalf("log = %q", ok.ContainerLog)
	}

	if err := saveDockerBuildFailure(db, project.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	var failed models.Project
	if err := db.First(&failed, project.ID).Error; err != nil {
		t.Fatal(err)
	}
	if failed.BuildStatus != models.BuildStatusFailed || failed.ContainerLog != "boom" {
		t.Fatalf("failed state = %+v", failed)
	}
}

func TestPrepareDockerProjectRuntimeRendersIndex(t *testing.T) {
	t.Chdir(t.TempDir())
	sourcePath := filepath.Join(t.TempDir(), "source.html")
	if err := os.WriteFile(sourcePath, []byte(`<form action="{{SUBMIT_URL}}"><input name="username"></form>`), 0o644); err != nil {
		t.Fatal(err)
	}
	project := models.Project{
		Name:           "runtime-demo",
		RunMode:        models.ProjectRunModeDocker,
		HtmlFilePath:   sourcePath,
		ContainerRoute: "/submit",
		FrontendRoute:  "/login",
	}
	project.ID = 7

	indexPath, err := PrepareDockerProjectRuntime(&project)
	if err != nil {
		t.Fatal(err)
	}
	expectedIndexPath, err := filepath.Abs(DockerProjectRuntimeIndexPath(project.ID))
	if err != nil {
		t.Fatal(err)
	}
	if indexPath != expectedIndexPath {
		t.Fatalf("index path = %q, want %q", indexPath, expectedIndexPath)
	}
	content, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "/submit") {
		t.Fatalf("rendered index missing submit route: %s", content)
	}
	if !strings.Contains(filepath.ToSlash(indexPath), "/data/docker_apps/project_7/index.html") {
		t.Fatalf("index path outside docker apps dir: %q", indexPath)
	}
	manifest := dockerProjectRuntimeManifest(&project)
	if !strings.Contains(manifest, utils.RuntimeImageName) || !strings.Contains(manifest, "/submit") {
		t.Fatalf("manifest = %q", manifest)
	}
}

func TestRuntimeImageDockerfileVariants(t *testing.T) {
	binary := RuntimeImageDockerfile(true, false)
	if !strings.Contains(binary, "FROM scratch") || !strings.Contains(binary, "COPY spearhook-runtime /spearhook-runtime") {
		t.Fatalf("binary dockerfile = %s", binary)
	}
	if !strings.Contains(binary, "EXPOSE 5000 8443") {
		t.Fatalf("binary dockerfile missing non-privileged HTTPS port 8443: %s", binary)
	}
	if strings.Contains(binary, "SSL_CERT_FILE") {
		t.Fatalf("unexpected CA fragment in binary dockerfile: %s", binary)
	}
	source := RuntimeImageDockerfile(false, true)
	if !strings.Contains(source, "FROM golang:1.24-alpine AS build") || !strings.Contains(source, "GOOS=linux") || !strings.Contains(source, "ENV SSL_CERT_FILE=/cacert.pem") {
		t.Fatalf("source dockerfile = %s", source)
	}
	if !strings.Contains(source, "COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt") {
		t.Fatalf("source dockerfile missing alpine CA cert copy: %s", source)
	}
}

func makeMinimalLinuxELF(t *testing.T, class elf.Class, machine elf.Machine) []byte {
	t.Helper()
	var buf bytes.Buffer
	if class == elf.ELFCLASS64 {
		hdr := elf.Header64{
			Ident: [elf.EI_NIDENT]byte{
				0x7f, 'E', 'L', 'F',
				byte(elf.ELFCLASS64),
				byte(elf.ELFDATA2LSB),
				byte(elf.EV_CURRENT),
				byte(elf.ELFOSABI_NONE),
			},
			Type:    uint16(elf.ET_EXEC),
			Machine: uint16(machine),
			Version: uint32(elf.EV_CURRENT),
			Ehsize:  64,
		}
		if err := binary.Write(&buf, binary.LittleEndian, hdr); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	hdr := elf.Header32{
		Ident: [elf.EI_NIDENT]byte{
			0x7f, 'E', 'L', 'F',
			byte(elf.ELFCLASS32),
			byte(elf.ELFDATA2LSB),
			byte(elf.EV_CURRENT),
			byte(elf.ELFOSABI_LINUX),
		},
		Type:    uint16(elf.ET_EXEC),
		Machine: uint16(machine),
		Version: uint32(elf.EV_CURRENT),
		Ehsize:  52,
	}
	if err := binary.Write(&buf, binary.LittleEndian, hdr); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInspectLinuxELFArchAndFindRuntimeBinary(t *testing.T) {
	amd64ELF := makeMinimalLinuxELF(t, elf.ELFCLASS64, elf.EM_X86_64)
	arm64ELF := makeMinimalLinuxELF(t, elf.ELFCLASS64, elf.EM_AARCH64)
	i386ELF := makeMinimalLinuxELF(t, elf.ELFCLASS32, elf.EM_386)
	machO := []byte{0xcf, 0xfa, 0xed, 0xfe, 0x00, 0x00, 0x00, 0x00}

	if got, err := inspectLinuxELFArch(amd64ELF); err != nil || got != "amd64" {
		t.Fatalf("amd64 ELF = (%q, %v)", got, err)
	}
	if got, err := inspectLinuxELFArch(arm64ELF); err != nil || got != "arm64" {
		t.Fatalf("arm64 ELF = (%q, %v)", got, err)
	}
	if got, err := inspectLinuxELFArch(i386ELF); err != nil || got != "386" {
		t.Fatalf("386 ELF = (%q, %v)", got, err)
	}
	if _, err := inspectLinuxELFArch(machO); err == nil {
		t.Fatalf("expected Mach-O binary to be rejected")
	}

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("SPEARHOOK_RUNTIME_BINARY", "")

	// Place a non-Linux binary at ./spearhook-runtime and an arm64 ELF at ./spearhook-runtime-linux-arm64.
	if err := os.WriteFile(filepath.Join(dir, "spearhook-runtime"), machO, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "spearhook-runtime-linux-arm64"), arm64ELF, 0o755); err != nil {
		t.Fatal(err)
	}

	// Searching for arm64 must pick the arm64 Linux ELF.
	gotBin, ok, err := findRuntimeBinary("aarch64")
	if err != nil || !ok || !bytes.Equal(gotBin, arm64ELF) {
		t.Fatalf("findRuntimeBinary(aarch64) ok=%v err=%v len=%d", ok, err, len(gotBin))
	}

	// Searching for amd64 must skip both the Mach-O and arm64 ELF cleanly.
	_, ok, err = findRuntimeBinary("x86_64")
	if err != nil || ok {
		t.Fatalf("findRuntimeBinary(x86_64) expected skip (ok=false, err=nil), got ok=%v err=%v", ok, err)
	}

	// Explicit override pointing to wrong arch must return a clear error.
	t.Setenv("SPEARHOOK_RUNTIME_BINARY", filepath.Join(dir, "spearhook-runtime-linux-arm64"))
	if _, _, err := findRuntimeBinary("amd64"); err == nil || !strings.Contains(err.Error(), "linux/arm64") {
		t.Fatalf("expected explicit override arch mismatch error, got %v", err)
	}
}

func TestFindRuntimeSourceAvailable(t *testing.T) {
	source, ok := findRuntimeSource()
	if !ok || !strings.Contains(source, "package main") {
		t.Fatalf("findRuntimeSource() ok=%v len=%d", ok, len(source))
	}
}

func TestContainerBackendBaseURLFollowsConfigAndOverride(t *testing.T) {
	t.Setenv("SPEARHOOK_CONTAINER_BACKEND_BASE_URL", "")
	got := utils.ContainerBackendBaseURL()
	if got != "http://host.docker.internal:8000" {
		t.Fatalf("default backend URL = %q", got)
	}
	t.Setenv("SPEARHOOK_CONTAINER_BACKEND_BASE_URL", "http://control-plane:9999/")
	if got := utils.ContainerBackendBaseURL(); got != "http://control-plane:9999" {
		t.Fatalf("override backend URL = %q", got)
	}
}
