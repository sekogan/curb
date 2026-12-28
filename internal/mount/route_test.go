package mount

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
)

func TestResolvePath(t *testing.T) {
	t.Parallel()
	rootDir := physicalTempDir(t)
	homeDir := filepath.Join(rootDir, "home", "me")
	for _, dir := range []string{"home/me/app", "home/me/.config/nvim", "mnt/data/sub", "mnt/other"} {
		mkdir(t, filepath.Join(rootDir, dir))
	}
	symlink(t, "../../mnt/data", filepath.Join(homeDir, "data"))
	symlink(t, "data", filepath.Join(homeDir, "again"))
	symlink(t, "../../mnt/gone", filepath.Join(homeDir, "gone"))
	symlink(t, "../../../../mnt/data", filepath.Join(homeDir, ".config", "nvim", "link"))
	symlink(t, "../../../mnt/data", filepath.Join(homeDir, "app", "link"))
	symlink(t, "../../../mnt/../home/me/app/loop", filepath.Join(homeDir, "app", "loop"))
	tests := []struct{ path, want string }{
		{"home/me/app", "home/me/app"},
		{"home/me/data", "mnt/data"},
		{"home/me/again/sub", "mnt/data/sub"},
		{"home/me/data/../other", "mnt/other"},
		{"home/me/gone/deep", "mnt/gone/deep"},
		{"home/me/missing/deep", "home/me/missing/deep"},
		{"home/me/app/link/sub", "mnt/data/sub"},
		{"home/me/app/link/../../home/me/app", "home/me/app"},
		{"home/me/.config/nvim/link", "mnt/data"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			if got, err := ResolvePath(rootDir + "/" + tt.path); err != nil || got != filepath.Join(rootDir, tt.want) {
				t.Errorf("ResolvePath = %q, %v, want %q", got, err, filepath.Join(rootDir, tt.want))
			}
		})
	}
	if _, err := ResolvePath(filepath.Join(homeDir, "app", "loop")); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("ResolvePath of a link loop = %v, want %v", err, syscall.ELOOP)
	}
}

func TestResolvePathRefusesAColon(t *testing.T) {
	t.Parallel()
	dir := physicalTempDir(t)
	symlink(t, "x:", filepath.Join(dir, "link"))
	symlink(t, "x", filepath.Join(dir, "a:"))
	_, err := ResolvePath(filepath.Join(dir, "link"))
	checkErrorText(t, err, fmt.Sprintf("podman cannot mount %q because of the colon", filepath.Join(dir, "x:")))
	if got, err := ResolvePath(filepath.Join(dir, "a:")); err != nil || got != filepath.Join(dir, "x") {
		t.Errorf("ResolvePath of a link with a colon = %q, %v, want %q", got, err, filepath.Join(dir, "x"))
	}
}

func TestPathErrorsAreEscaped(t *testing.T) {
	t.Parallel()
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "a\x1b\nb"))
	symlink(t, "a\x1b\nb/c", filepath.Join(dir, "link"))
	path := filepath.Join(dir, "link")
	_, err := ResolvePath(path)
	checkErrorText(t, err, fmt.Sprintf("cannot follow the path %q: not a directory", path))
}
