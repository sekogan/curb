package imagebuilder

import (
	"path/filepath"
	"testing"
)

type fakeTool struct{}

func (fakeTool) Name() string { return "demo" }

func (fakeTool) Dockerfile() string { return "FROM x" }

func TestNew(t *testing.T) {
	t.Parallel()
	lockDir := filepath.Join(t.TempDir(), "locks")
	b := New(Config{
		LockDir:   lockDir,
		BaseImage: "fedora:41",
		User:      "dev",
		UID:       1000,
		GID:       1001,
		Tool:      fakeTool{},
	})
	if got, want := b.commonImage.Name(), "curb-common:uid-1000-fedora-41"; got != want {
		t.Errorf("common image = %q, want %q", got, want)
	}
	if got, want := b.ToolImageName(), "curb-demo:uid-1000-fedora-41"; got != want {
		t.Errorf("tool image = %q, want %q", got, want)
	}
	lock, err := b.commonImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	lock.Unlock()
	if matches, _ := filepath.Glob(filepath.Join(lockDir, "*.lock")); len(matches) != 1 {
		t.Errorf("lock files %q, want one in %s", matches, lockDir)
	}
}
