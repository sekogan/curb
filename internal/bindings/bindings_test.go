package bindings

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/mount"
	"github.com/sekogan/curb/internal/podman"
)

func TestRunOptionsPlain(t *testing.T) {
	t.Parallel()
	b := New(Config{
		ContainerHomeDir:  "/home/dev",
		HostHomeDir:       "/h",
		WorkspaceDir:      "/work",
		RequiredHomePaths: []string{".tool.json", ".tool"},
		Getenv:            envOf(nil),
	})
	got := b.runOptions("img", nil, optionalHostFiles{})
	want := podman.RunOptions{
		Image:   "img",
		WorkDir: "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
			{HostPath: "/h/.tool.json", ContainerPath: "/home/dev/.tool.json", RW: true, Relabel: true},
			{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
		},
		Env: []string{"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runOptions =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRunOptionsFull(t *testing.T) {
	t.Parallel()
	b := New(Config{
		ContainerHomeDir: "/home/dev",
		HostHomeDir:      "/h",
		WorkspaceDir:     "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work/data", ContainerPath: "/work/data", Relabel: true},
			{HostPath: "/work/extra", ContainerPath: "/mnt/extra", RW: true, Relabel: true},
		},
		RequiredHomePaths: []string{".tool"},
		Getenv:            envOf(map[string]string{"SSH_AUTH_SOCK": "/ignored", "EDITOR": "vim", "HOME": "/x"}),
	})
	files := optionalHostFiles{gitHomePaths: []string{".gitconfig", ".config/git"}, hasEtcGitconfig: true, sshAgentSocketPath: "/tmp/agent.sock"}
	got := b.runOptions("img", []string{"-p", "hi"}, files)
	want := podman.RunOptions{
		Image:   "img",
		WorkDir: "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
			{HostPath: "/work/data", ContainerPath: "/work/data", Relabel: true},
			{HostPath: "/work/extra", ContainerPath: "/mnt/extra", RW: true, Relabel: true},
			{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
			{HostPath: "/h/.gitconfig", ContainerPath: "/home/dev/.gitconfig", Relabel: true},
			{HostPath: "/h/.config/git", ContainerPath: "/home/dev/.config/git", Relabel: true},
			{HostPath: "/etc/gitconfig", ContainerPath: "/etc/gitconfig"},
			{HostPath: "/tmp/agent.sock", ContainerPath: "/run/ssh-agent.sock", RW: true},
		},
		Env:     []string{"SSH_AUTH_SOCK=/run/ssh-agent.sock", "EDITOR=vim", "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION"},
		Args:    []string{"-p", "hi"},
		NoLabel: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runOptions =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRunOptionsSkipsEmptyEditor(t *testing.T) {
	t.Parallel()
	got := New(Config{WorkspaceDir: "/work", Getenv: envOf(map[string]string{"EDITOR": ""})}).runOptions("img", nil, optionalHostFiles{})
	for _, env := range got.Env {
		if strings.HasPrefix(env, "EDITOR") {
			t.Errorf("Env has %q, want no EDITOR", env)
		}
	}
}

func TestRunOptionsFindsHostFiles(t *testing.T) {
	t.Parallel()
	hostHomeDir := t.TempDir()
	writeFile(t, filepath.Join(hostHomeDir, ".gitconfig"))
	sshAgentSocketPath := createListeningSocket(t)
	b := New(Config{ContainerHomeDir: "/home/dev", HostHomeDir: hostHomeDir, WorkspaceDir: "/work", Getenv: envOf(map[string]string{"SSH_AUTH_SOCK": sshAgentSocketPath})})
	got := b.RunOptions("img", []string{"-p"})
	want := b.runOptions("img", []string{"-p"}, findOptionalHostFiles(hostHomeDir, etcGitconfigPath, sshAgentSocketPath))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RunOptions =\n%+v\nwant\n%+v", got, want)
	}
}

func TestProtectedPaths(t *testing.T) {
	t.Parallel()
	got := New(Config{ContainerHomeDir: "/home/dev"}).ProtectedPaths()
	want := []string{"/home/dev/.gitconfig", "/home/dev/.config/git"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ProtectedPaths = %q, want %q", got, want)
	}
}

func TestFindOptionalHostFiles(t *testing.T) {
	t.Parallel()
	hostHomeDir := t.TempDir()
	writeFile(t, filepath.Join(hostHomeDir, ".gitconfig"))
	makeDir(t, filepath.Join(hostHomeDir, ".config", "git"))
	etcGitconfigPath := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, etcGitconfigPath)
	sshAgentSocketPath := createListeningSocket(t)

	got := findOptionalHostFiles(hostHomeDir, etcGitconfigPath, sshAgentSocketPath)
	want := optionalHostFiles{gitHomePaths: []string{".gitconfig", ".config/git"}, hasEtcGitconfig: true, sshAgentSocketPath: sshAgentSocketPath}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findOptionalHostFiles = %+v, want %+v", got, want)
	}
}

func TestFindOptionalHostFilesSkipsWrongKinds(t *testing.T) {
	t.Parallel()
	hostHomeDir := t.TempDir()
	makeDir(t, filepath.Join(hostHomeDir, ".gitconfig"))
	writeFile(t, filepath.Join(hostHomeDir, ".config", "git"))
	etcGitconfigPath := t.TempDir()
	notSocketPath := filepath.Join(hostHomeDir, "agent")
	writeFile(t, notSocketPath)

	tests := []struct {
		name, sshAgentSocketPath string
	}{
		{"regular file as agent", notSocketPath},
		{"missing agent", filepath.Join(hostHomeDir, "missing")},
		{"no agent", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := findOptionalHostFiles(hostHomeDir, etcGitconfigPath, tt.sshAgentSocketPath); !reflect.DeepEqual(got, optionalHostFiles{}) {
				t.Errorf("findOptionalHostFiles = %+v, want none", got)
			}
		})
	}
}

func envOf(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func writeFile(t *testing.T, p string) {
	t.Helper()
	makeDir(t, filepath.Dir(p))
	if err := os.WriteFile(p, nil, 0o666); err != nil {
		t.Fatal(err)
	}
}

func makeDir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o777); err != nil {
		t.Fatal(err)
	}
}

func createListeningSocket(t *testing.T) string {
	t.Helper()
	socketDir, err := os.MkdirTemp("", "curb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(socketDir) })
	socketPath := filepath.Join(socketDir, "agent.sock")
	l, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return socketPath
}
