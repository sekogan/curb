package approval

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sekogan/curb/internal/mount"
)

func checkHas(t *testing.T, s Store, a Approval, want bool) {
	t.Helper()
	if got, err := s.Has(a); err != nil || got != want {
		t.Errorf("Has(%q) = %v, %v, want %v", a.text, got, err, want)
	}
}

func mustAdd(t *testing.T, s Store, a Approval) {
	t.Helper()
	if err := s.Add(a); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalCoversOneMountInOneWorkspace(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "approvals"))
	approved := mount.Mount{HostPath: "/src", ContainerPath: "/dest"}
	mustAdd(t, s, ForMount("/w", approved))
	fromFile := approved
	fromFile.ConfigPath = "/w/curb.yaml"
	fromFile.SourcePath = "/link"
	tests := []struct {
		name, workspaceDir string
		m                  mount.Mount
		want               bool
	}{
		{"same", "/w", approved, true},
		{"same from a file", "/w", fromFile, true},
		{"another workspace", "/w2", approved, false},
		{"another source", "/w", mount.Mount{HostPath: "/src2", ContainerPath: "/dest"}, false},
		{"another destination", "/w", mount.Mount{HostPath: "/src", ContainerPath: "/dest2"}, false},
		{"another mode", "/w", mount.Mount{HostPath: "/src", ContainerPath: "/dest", RW: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkHas(t, s, ForMount(tt.workspaceDir, tt.m), tt.want)
		})
	}
}

func TestApprovalsOfUnusualPathsStayApart(t *testing.T) {
	t.Parallel()
	paths := []string{
		"/a", "/a\"\ndestination: \"/b", "/a\n", `/a\n`, "/a\"", "/a\xff", "/a\xfe", "/a\ufffd", `/a\xff`, "/a\u202e",
	}
	for _, approvedPath := range paths {
		t.Run(fmt.Sprintf("%q", approvedPath), func(t *testing.T) {
			t.Parallel()
			s := NewStore(filepath.Join(t.TempDir(), "approvals"))
			mustAdd(t, s, ForMount("/w", mount.Mount{HostPath: approvedPath, ContainerPath: "/b"}))
			for _, p := range paths {
				checkHas(t, s, ForMount("/w", mount.Mount{HostPath: p, ContainerPath: "/b"}), p == approvedPath)
			}
		})
	}
}

func TestApprovalFieldsStayApart(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "approvals"))
	mustAdd(t, s, ForMount("/w", mount.Mount{HostPath: "/a", ContainerPath: "/b\ndestination: /c"}))
	checkHas(t, s, ForMount("/w", mount.Mount{HostPath: "/a\ndestination: /b", ContainerPath: "/c"}), false)
}

func TestStoreKeepsParallelApprovals(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "state", "approvals"))
	approvalOf := func(i int) Approval {
		return ForMount("/w", mount.Mount{HostPath: fmt.Sprintf("/src%d", i/2), ContainerPath: "/dest"})
	}
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			if err := s.Add(approvalOf(i)); err != nil {
				t.Errorf("Add: %v", err)
			}
		})
	}
	wg.Wait()
	for i := range 100 {
		checkHas(t, s, approvalOf(i), true)
	}
}

func TestStoreFormat(t *testing.T) {
	t.Parallel()
	stateDir := filepath.Join(t.TempDir(), "state")
	dir := filepath.Join(stateDir, "approvals")
	mustAdd(t, NewStore(dir), ForMount("/home/me/app", mount.Mount{HostPath: "/home/me/datasets", ContainerPath: "/data", RW: true}))
	want := "workspace: \"/home/me/app\"\nsource: \"/home/me/datasets\"\ndestination: \"/data\"\nmode: rw\n"
	filePath := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(want))))
	if data, err := os.ReadFile(filePath); err != nil || string(data) != want {
		t.Errorf("approval file = %q, %v, want %q", data, err, want)
	}
	for path, wantMode := range map[string]fs.FileMode{stateDir: 0o700, dir: 0o700, filePath: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != wantMode {
			t.Errorf("mode of %s = %v, %v, want %v", path, info, err, wantMode)
		}
	}
}

func TestBaseImageFormat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mustAdd(t, NewStore(dir), ForBaseImage("ghcr.io/my-org/dev:latest"))
	want := "base-image: \"ghcr.io/my-org/dev:latest\"\n"
	filePath := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(want))))
	if data, err := os.ReadFile(filePath); err != nil || string(data) != want {
		t.Errorf("approval file = %q, %v, want %q", data, err, want)
	}
}

func TestApprovalCoversTheExactTextOfABaseImage(t *testing.T) {
	t.Parallel()
	names := []string{"a", "a:latest", "docker.io/a", "A", "a ", "a\n", `a\n`, "a\"\nmode: \"rw", "a\u202e", "a\xff", "a\ufffd"}
	for _, approvedName := range names {
		t.Run(fmt.Sprintf("%q", approvedName), func(t *testing.T) {
			t.Parallel()
			s := NewStore(t.TempDir())
			mustAdd(t, s, ForBaseImage(approvedName))
			for _, name := range names {
				checkHas(t, s, ForBaseImage(name), name == approvedName)
			}
		})
	}
}

func TestBaseImageAndMountApprovalsStayApart(t *testing.T) {
	t.Parallel()
	mountApproval := ForMount("/w", mount.Mount{HostPath: "/a", ContainerPath: "/b"})
	for _, name := range []string{"/a", mountApproval.text, "x\"\n" + mountApproval.text} {
		if a := ForBaseImage(name); a == mountApproval {
			t.Errorf("ForBaseImage(%q) equals the approval of a mount", name)
		}
	}
	text := ForBaseImage("x").text
	for _, p := range []string{"x", text, "x\"\n" + text} {
		if a := ForMount(p, mount.Mount{HostPath: p, ContainerPath: p}); a.text == text {
			t.Errorf("ForMount with the path %q equals the approval of a base image", p)
		}
	}
}

func TestStoreCountsAnEmptyFile(t *testing.T) {
	t.Parallel()
	s := NewStore(t.TempDir())
	a := ForMount("/w", mount.Mount{HostPath: "/src", ContainerPath: "/dest"})
	if err := os.WriteFile(s.filePath(a), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	checkHas(t, s, a, true)
	mustAdd(t, s, a)
}

func TestStoreErrors(t *testing.T) {
	t.Parallel()
	filePath := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(filePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(filePath)
	a := ForMount("/w", mount.Mount{HostPath: "/src", ContainerPath: "/dest"})
	if has, err := s.Has(a); has || err == nil {
		t.Errorf("Has in a store that is a file = %v, %v, want an error", has, err)
	}
	if err := s.Add(a); err == nil {
		t.Error("Add to a store that is a file = nil, want an error")
	}
}
