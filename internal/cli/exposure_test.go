package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func linkTestPath(t *testing.T, target, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func checkRunError(t *testing.T, a *app, want string, args ...string) {
	t.Helper()
	if err := a.runCommand(args); err == nil || err.Error() != want {
		t.Errorf("runCommand(%q) error = %v, want %q", args, err, want)
	}
}

func TestToolCommandRefusesHostHomeAsWorkspace(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	configDir := filepath.Join(d.hostHomeDir, ".config")
	makeDirs(t, d.hostHomeDir, ".config")
	for _, workspaceDir := range []string{d.hostHomeDir, filepath.Dir(d.hostHomeDir), configDir} {
		want := fmt.Sprintf("cannot use %q as the workspace: the tool could change %q", workspaceDir, configDir)
		checkRunError(t, d.app(t), want, "claude", "-C", workspaceDir)
		checkRunError(t, d.app(t), want, "claude", "-C", workspaceDir, "--no-run")
	}
}

func TestToolCommandRefusesWritableMountOfUserFile(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "base-image: x\n", "mounts: ['~/.config/curb.yaml:/x:rw']\n")
	want := fmt.Sprintf("%q: cannot mount %q as rw: the tool could change %[2]q",
		filepath.Join(d.workspaceDir, "curb.yaml"), filepath.Join(d.hostHomeDir, ".config", "curb.yaml"))
	checkRunError(t, d.app(t), want, "claude")
}

func TestToolCommandRefusesToolDirThatLinksToUserConfig(t *testing.T) {
	t.Parallel()
	for _, target := range []string{".config", "."} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "")
			configDir := filepath.Join(d.hostHomeDir, ".config")
			makeDirs(t, d.hostHomeDir, ".config")
			linkTestPath(t, target, filepath.Join(d.hostHomeDir, ".claude"))
			want := fmt.Sprintf("cannot mount %q as rw: the tool could change %q", filepath.Join(d.hostHomeDir, target), configDir)
			checkRunError(t, d.app(t), want, "claude")
		})
	}
}

func TestToolCommandRefusesWorkspaceThatHoldsTheUserFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, linkRelPath, targetRelPath, kind string
		missing                                bool
	}{
		{"linked file", ".config/curb.yaml", "curb.yaml.dotfile", "file", false},
		{"linked file with a missing target", ".config/curb.yaml", "missing", "file", true},
		{"linked directory", ".config", "config", "directory", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "")
			targetPath := filepath.Join(d.workspaceDir, tt.targetRelPath)
			switch {
			case tt.kind == "directory":
				makeDirs(t, targetPath, ".")
			case !tt.missing:
				writeTestFile(t, targetPath, "base-image: x\n")
			}
			linkPath := filepath.Join(d.hostHomeDir, tt.linkRelPath)
			linkTestPath(t, targetPath, linkPath)
			want := fmt.Sprintf("cannot use %q as the workspace: the tool could change %q\nreplace the symlink %[2]q with a %s to use this workspace",
				d.workspaceDir, linkPath, tt.kind)
			checkRunError(t, d.app(t), want, "claude")
			checkRunError(t, d.app(t), "cannot find podman on PATH", "claude", "-C", t.TempDir())
		})
	}
}
