package mount

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func mustFindLinkDirs(t *testing.T, homeDir string) []string {
	t.Helper()
	dirs, err := LinkDirs(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

func TestLinkDirs(t *testing.T) {
	t.Parallel()
	rootDir := physicalTempDir(t)
	mkdir(t, filepath.Join(rootDir, "data", "x", "me"))
	mkdir(t, filepath.Join(rootDir, "home"))
	homeDir := filepath.Join(rootDir, "home", "me")
	symlink(t, "../data/x/me", homeDir)
	got := mustFindLinkDirs(t, homeDir)
	for _, dir := range []string{"/", rootDir, filepath.Join(rootDir, "home"), homeDir, filepath.Join(homeDir, ".config"), filepath.Join(rootDir, "data"), filepath.Join(rootDir, "data", "x")} {
		if !slices.Contains(got, dir) {
			t.Errorf("LinkDirs = %q, want %q in them", got, dir)
		}
	}
}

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
	linkDirs := mustFindLinkDirs(t, homeDir)
	tests := []struct {
		path, want string
		refused    bool
	}{
		{"home/me/app", "home/me/app", false},
		{"home/me/data", "mnt/data", false},
		{"home/me/again/sub", "mnt/data/sub", false},
		{"home/me/data/../other", "mnt/other", false},
		{"home/me/gone/deep", "mnt/gone/deep", false},
		{"home/me/missing/deep", "home/me/missing/deep", false},
		{"home/me/app/link/sub", "", true},
		{"home/me/app/link/../../home/me/app", "", true},
		{"home/me/.config/nvim/link", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			got, err := resolvePath(rootDir+"/"+tt.path, linkDirs)
			if _, refused := errors.AsType[linkError](err); refused != tt.refused {
				t.Fatalf("resolvePath error = %v, want refused = %v", err, tt.refused)
			}
			if !tt.refused && got != filepath.Join(rootDir, tt.want) {
				t.Errorf("resolvePath = %q, %v, want %q", got, err, filepath.Join(rootDir, tt.want))
			}
		})
	}
	if _, err := resolvePath(filepath.Join(homeDir, "app", "loop"), linkDirs); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("resolvePath of a link loop = %v, want %v", err, syscall.ELOOP)
	}
}

func TestPathErrorsAreEscaped(t *testing.T) {
	t.Parallel()
	dir := physicalTempDir(t)
	writeFile(t, filepath.Join(dir, "a\x1b\nb"))
	symlink(t, "a\x1b\nb/c", filepath.Join(dir, "link"))
	path := filepath.Join(dir, "link")
	_, err := resolvePath(path, []string{dir})
	checkErrorText(t, err, fmt.Sprintf("cannot follow the path %q: not a directory", path))
}
