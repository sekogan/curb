package mount

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func checkErrorText(t *testing.T, err error, want string) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

func TestCheckExposureOfMounts(t *testing.T) {
	t.Parallel()
	rootDir := physicalTempDir(t)
	homeDir := filepath.Join(rootDir, "home", "me")
	filePath := filepath.Join(homeDir, ".config", "curb.yaml")
	writeFile(t, filePath)
	mkdir(t, filepath.Join(homeDir, ".config", "nvim"))
	mkdir(t, filepath.Join(homeDir, "src"))
	mkdir(t, filepath.Join(homeDir, ".local"))
	configDir := filepath.Join(homeDir, ".config")
	approvalDir := filepath.Join(homeDir, ".local", "state", "curb2")
	workspaceDir := filepath.Join(homeDir, "src")
	tests := []struct {
		name, hostPath string
		ro             bool
		exposedPath    string
	}{
		{"root", "/", false, configDir},
		{"parent of the home", filepath.Join(rootDir, "home"), false, configDir},
		{"home", homeDir, false, configDir},
		{"read-only home", homeDir, true, ""},
		{"protected directory", configDir, false, configDir},
		{"protected file", filePath, false, filePath},
		{"directory inside the protected directory", filepath.Join(configDir, "nvim"), false, ""},
		{"directory above a missing path", filepath.Join(homeDir, ".local"), false, approvalDir},
		{"missing source", filepath.Join(rootDir, "missing"), false, ""},
		{"unrelated directory", workspaceDir, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := ""
			if tc.exposedPath != "" {
				want = fmt.Sprintf("cannot mount %q as rw: the tool could change %q", tc.hostPath, tc.exposedPath)
			}
			m := Mount{HostPath: tc.hostPath, ContainerPath: "/x", RW: !tc.ro}
			checkErrorText(t, CheckExposure([]Mount{m}, workspaceDir, []string{configDir, filePath, approvalDir}), want)
		})
	}
}

func TestCheckExposureOfWorkspace(t *testing.T) {
	t.Parallel()
	rootDir := physicalTempDir(t)
	homeDir := filepath.Join(rootDir, "var", "home", "me")
	mkdir(t, filepath.Join(homeDir, ".config"))
	mkdir(t, filepath.Join(homeDir, "src"))
	symlink(t, "var/home", filepath.Join(rootDir, "home"))
	linkedConfigDir := filepath.Join(rootDir, "home", "me", ".config")
	tests := []struct {
		workspaceDir string
		exposed      bool
	}{
		{homeDir, true},
		{filepath.Dir(homeDir), true},
		{rootDir, true},
		{filepath.Join(homeDir, ".config"), true},
		{filepath.Join(homeDir, "src"), false},
	}
	for _, tc := range tests {
		t.Run(strings.TrimPrefix(tc.workspaceDir, rootDir), func(t *testing.T) {
			t.Parallel()
			want := ""
			if tc.exposed {
				want = fmt.Sprintf("cannot use %q as the workspace: the tool could change %q", tc.workspaceDir, linkedConfigDir)
			}
			checkErrorText(t, CheckExposure(nil, tc.workspaceDir, []string{linkedConfigDir}), want)
		})
	}
}

func TestCheckExposureFollowsLinks(t *testing.T) {
	t.Parallel()
	rootDir := physicalTempDir(t)
	for _, dir := range []string{"home/dotfiles", "data/local/state", "data/other", "gone"} {
		mkdir(t, filepath.Join(rootDir, dir))
	}
	symlink(t, "./dotfiles/../dotfiles/local", filepath.Join(rootDir, "home", ".local"))
	symlink(t, filepath.Join(rootDir, "data", "local"), filepath.Join(rootDir, "home", "dotfiles", "local"))
	symlink(t, "../gone/missing", filepath.Join(rootDir, "home", ".broken"))
	statePath := filepath.Join(rootDir, "home", ".local", "state", "approvals")
	brokenPath := filepath.Join(rootDir, "home", ".broken", "x")
	tests := []struct {
		relDir, exposedPath string
	}{
		{"home/dotfiles", statePath},
		{"data", statePath},
		{"data/local", statePath},
		{"data/local/state", statePath},
		{"data/other", ""},
		{"gone", brokenPath},
	}
	for _, tc := range tests {
		t.Run(tc.relDir, func(t *testing.T) {
			t.Parallel()
			workspaceDir := filepath.Join(rootDir, tc.relDir)
			want := ""
			if tc.exposedPath != "" {
				want = fmt.Sprintf("cannot use %q as the workspace: the tool could change %q", workspaceDir, tc.exposedPath)
			}
			checkErrorText(t, CheckExposure(nil, workspaceDir, []string{statePath, brokenPath}), want)
		})
	}
}

func TestCheckExposureStopsAtLinkLoop(t *testing.T) {
	t.Parallel()
	dir := physicalTempDir(t)
	loopPath := filepath.Join(dir, "a")
	symlink(t, "b", loopPath)
	symlink(t, "a", filepath.Join(dir, "b"))
	if err := CheckExposure(nil, dir, []string{loopPath}); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("CheckExposure of a link loop = %v, want %v", err, syscall.ELOOP)
	}
}

func TestCheckExposureOrder(t *testing.T) {
	t.Parallel()
	homeDir := physicalTempDir(t)
	configDir := filepath.Join(homeDir, ".config")
	mkdir(t, configDir)
	workspaceDir := physicalTempDir(t)
	mounts := []Mount{
		{HostPath: homeDir, ContainerPath: "/ro"},
		{HostPath: configDir, ContainerPath: "/a", RW: true, ConfigPath: "/w/curb.yaml"},
		{HostPath: homeDir, ContainerPath: "/b", RW: true},
	}
	checkErrorText(t, CheckExposure(mounts, homeDir, []string{configDir}),
		fmt.Sprintf("cannot use %q as the workspace: the tool could change %q", homeDir, configDir))
	checkErrorText(t, CheckExposure(mounts, workspaceDir, []string{configDir}),
		fmt.Sprintf("%q: cannot mount %q as rw: the tool could change %q", "/w/curb.yaml", configDir, configDir))
}

func TestCheckExposureNamesTheLinkToReplace(t *testing.T) {
	t.Parallel()
	homeDir := physicalTempDir(t)
	dotfilesDir := filepath.Join(homeDir, "dotfiles")
	configDir := filepath.Join(homeDir, ".config")
	filePath := filepath.Join(configDir, "curb.yaml")
	linkedDir := filepath.Join(homeDir, "linked")
	mkdir(t, filepath.Join(dotfilesDir, "config"))
	mkdir(t, configDir)
	symlink(t, "../dotfiles/missing.yaml", filePath)
	symlink(t, "dotfiles/config", linkedDir)
	m := Mount{HostPath: dotfilesDir, ContainerPath: "/x", RW: true}
	exposed := fmt.Sprintf("the tool could change %q\nreplace the symlink %[1]q with a ", filePath)
	checkErrorText(t, CheckExposure(nil, dotfilesDir, []string{configDir, filePath}),
		fmt.Sprintf("cannot use %q as the workspace: %sfile to use this workspace", dotfilesDir, exposed))
	checkErrorText(t, CheckExposure([]Mount{m}, physicalTempDir(t), []string{configDir, filePath}),
		fmt.Sprintf("cannot mount %q as rw: %sfile to use this mount", dotfilesDir, exposed))
	checkErrorText(t, CheckExposure(nil, homeDir, []string{filePath}),
		fmt.Sprintf("cannot use %q as the workspace: the tool could change %q", homeDir, filePath))
	checkErrorText(t, CheckExposure(nil, dotfilesDir, []string{linkedDir}),
		fmt.Sprintf("cannot use %q as the workspace: the tool could change %q\nreplace the symlink %[2]q with a directory to use this workspace", dotfilesDir, linkedDir))
}
