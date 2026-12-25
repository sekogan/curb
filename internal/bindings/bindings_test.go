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
	got := b.runOptions("img", b.HomeMounts(), nil, optionalHostFiles{})
	want := podman.RunOptions{
		Image:   "img",
		WorkDir: "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
			{HostPath: "/h/.tool.json", ContainerPath: "/home/dev/.tool.json", RW: true, Relabel: true, SourcePath: "/h/.tool.json"},
			{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true, SourcePath: "/h/.tool"},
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
	homeMounts := []mount.Mount{{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true}}
	files := optionalHostFiles{hasEtcGitconfig: true, sshAgentSocketPath: "/tmp/agent.sock"}
	got := b.runOptions("img", homeMounts, []string{"-p", "hi"}, files)
	want := podman.RunOptions{
		Image:   "img",
		WorkDir: "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
			{HostPath: "/work/data", ContainerPath: "/work/data", Relabel: true},
			{HostPath: "/work/extra", ContainerPath: "/mnt/extra", RW: true, Relabel: true},
			{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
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
	got := New(Config{WorkspaceDir: "/work", Getenv: envOf(map[string]string{"EDITOR": ""})}).runOptions("img", nil, nil, optionalHostFiles{})
	for _, env := range got.Env {
		if strings.HasPrefix(env, "EDITOR") {
			t.Errorf("Env has %q, want no EDITOR", env)
		}
	}
}

func TestRunOptionsFindsHostFiles(t *testing.T) {
	t.Parallel()
	sshAgentSocketPath := createListeningSocket(t)
	b := New(Config{WorkspaceDir: "/work", Getenv: envOf(map[string]string{"SSH_AUTH_SOCK": sshAgentSocketPath})})
	got := b.RunOptions("img", nil, []string{"-p"})
	want := b.runOptions("img", nil, []string{"-p"}, findOptionalHostFiles(etcGitconfigPath, sshAgentSocketPath))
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

func TestHomeMounts(t *testing.T) {
	t.Parallel()
	withGitDir, withWrongKinds := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(withGitDir, ".gitconfig"))
	makeDir(t, filepath.Join(withGitDir, ".config", "git"))
	makeDir(t, filepath.Join(withWrongKinds, ".gitconfig"))
	writeFile(t, filepath.Join(withWrongKinds, ".config", "git"))
	tests := []struct {
		name, hostHomeDir string
		wantGit           bool
	}{
		{"git files", withGitDir, true},
		{"wrong kinds", withWrongKinds, false},
		{"no files", t.TempDir(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := New(Config{ContainerHomeDir: "/home/dev", HostHomeDir: tt.hostHomeDir, RequiredHomePaths: []string{".tool.json", ".tool"}}).HomeMounts()
			want := []mount.Mount{
				{HostPath: tt.hostHomeDir + "/.tool.json", ContainerPath: "/home/dev/.tool.json", RW: true, Relabel: true},
				{HostPath: tt.hostHomeDir + "/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
			}
			if tt.wantGit {
				want = append(want,
					mount.Mount{HostPath: tt.hostHomeDir + "/.gitconfig", ContainerPath: "/home/dev/.gitconfig", Relabel: true},
					mount.Mount{HostPath: tt.hostHomeDir + "/.config/git", ContainerPath: "/home/dev/.config/git", Relabel: true})
			}
			for i := range want {
				want[i].SourcePath = want[i].HostPath
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("HomeMounts = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFindOptionalHostFiles(t *testing.T) {
	t.Parallel()
	etcGitconfigPath := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, etcGitconfigPath)
	sshAgentSocketPath := createListeningSocket(t)

	got := findOptionalHostFiles(etcGitconfigPath, sshAgentSocketPath)
	want := optionalHostFiles{hasEtcGitconfig: true, sshAgentSocketPath: sshAgentSocketPath}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findOptionalHostFiles = %+v, want %+v", got, want)
	}
}

func TestFindOptionalHostFilesSkipsWrongKinds(t *testing.T) {
	t.Parallel()
	etcGitconfigPath := t.TempDir()
	notSocketPath := filepath.Join(etcGitconfigPath, "agent")
	writeFile(t, notSocketPath)

	tests := []struct {
		name, sshAgentSocketPath string
	}{
		{"regular file as agent", notSocketPath},
		{"missing agent", filepath.Join(etcGitconfigPath, "missing")},
		{"no agent", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := findOptionalHostFiles(etcGitconfigPath, tt.sshAgentSocketPath); !reflect.DeepEqual(got, optionalHostFiles{}) {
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
