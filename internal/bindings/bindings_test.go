package bindings

import (
	"fmt"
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
	got := b.runOptions("img", mustFindHomeMounts(t, b), nil, optionalHostFiles{})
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
		Env:               []string{"B=1", "EDITOR=nano", "TERM", "B=2"},
		RequiredHomePaths: []string{".tool"},
		Getenv:            envOf(map[string]string{"SSH_AUTH_SOCK": "/ignored", "EDITOR": "vim", "HOME": "/x"}),
	})
	homeMounts := []mount.Mount{{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true}}
	files := optionalHostFiles{etcGitconfigPath: "/etc/static/gitconfig", sshAgentSocketPath: "/tmp/agent.sock"}
	got := b.runOptions("img", homeMounts, []string{"-p", "hi"}, files)
	want := podman.RunOptions{
		Image:   "img",
		WorkDir: "/work",
		Mounts: []mount.Mount{
			{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
			{HostPath: "/work/data", ContainerPath: "/work/data", Relabel: true},
			{HostPath: "/work/extra", ContainerPath: "/mnt/extra", RW: true, Relabel: true},
			{HostPath: "/h/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
			{HostPath: "/etc/static/gitconfig", ContainerPath: "/etc/gitconfig"},
			{HostPath: "/tmp/agent.sock", ContainerPath: "/run/ssh-agent.sock", RW: true},
		},
		Env: []string{
			"SSH_AUTH_SOCK=/run/ssh-agent.sock", "EDITOR=vim", "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION",
			"B=1", "EDITOR=nano", "TERM", "B=2",
		},
		Args:    []string{"-p", "hi"},
		NoLabel: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runOptions =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRunOptionsWithDisabledParts(t *testing.T) {
	t.Parallel()
	workspace := mount.Mount{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true}
	gitconfig := mount.Mount{HostPath: "/etc/gitconfig", ContainerPath: "/etc/gitconfig"}
	agent := mount.Mount{HostPath: "/tmp/agent.sock", ContainerPath: "/run/ssh-agent.sock", RW: true}
	const agentEnv, editorEnv = "SSH_AUTH_SOCK=/run/ssh-agent.sock", "EDITOR=vim"
	tests := []struct {
		name     string
		disabled Disabled
		mounts   []mount.Mount
		env      []string
	}{
		{"none", Disabled{}, []mount.Mount{workspace, gitconfig, agent}, []string{agentEnv, editorEnv}},
		{"SSH agent", Disabled{SSHAgent: true}, []mount.Mount{workspace, gitconfig}, []string{editorEnv}},
		{"git configuration", Disabled{GitConfig: true}, []mount.Mount{workspace, agent}, []string{agentEnv, editorEnv}},
		{"editor", Disabled{Editor: true}, []mount.Mount{workspace, gitconfig, agent}, []string{agentEnv}},
		{"sudo", Disabled{Sudo: true}, []mount.Mount{workspace, gitconfig, agent}, []string{agentEnv, editorEnv}},
		{"all", Disabled{SSHAgent: true, GitConfig: true, Editor: true, Sudo: true}, []mount.Mount{workspace}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := New(Config{
				WorkspaceDir: "/work",
				Env:          []string{"EDITOR=nano"},
				Getenv:       envOf(map[string]string{"EDITOR": "vim"}),
				Disabled:     tt.disabled,
			})
			got := b.runOptions("img", nil, nil, optionalHostFiles{etcGitconfigPath: "/etc/gitconfig", sshAgentSocketPath: "/tmp/agent.sock"})
			want := podman.RunOptions{
				Image:           "img",
				WorkDir:         "/work",
				Mounts:          tt.mounts,
				Env:             append(append(tt.env, terminalEnvNames...), "EDITOR=nano"),
				NoLabel:         !tt.disabled.SSHAgent,
				NoNewPrivileges: tt.disabled.Sudo,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("runOptions =\n%+v\nwant\n%+v", got, want)
			}
		})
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

func TestDisabledGitConfigHasNoHomePaths(t *testing.T) {
	t.Parallel()
	hostHomeDir := physicalTempDir(t)
	writeFile(t, filepath.Join(hostHomeDir, ".gitconfig"))
	makeDir(t, filepath.Join(hostHomeDir, ".config", "git"))
	b := New(Config{ContainerHomeDir: "/home/dev", HostHomeDir: hostHomeDir, RequiredHomePaths: []string{".tool"}, Disabled: Disabled{GitConfig: true}})
	want := []mount.Mount{{HostPath: hostHomeDir + "/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true}}
	if got := mustFindHomeMounts(t, b); !reflect.DeepEqual(got, want) {
		t.Errorf("HomeMounts = %+v, want %+v", got, want)
	}
	if got := b.ProtectedPaths(); len(got) > 0 {
		t.Errorf("ProtectedPaths = %q, want none", got)
	}
}

func TestHomeMounts(t *testing.T) {
	t.Parallel()
	withGitDir, withWrongKinds, emptyDir := physicalTempDir(t), physicalTempDir(t), physicalTempDir(t)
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
		{"no files", emptyDir, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := mustFindHomeMounts(t, New(Config{ContainerHomeDir: "/home/dev", HostHomeDir: tt.hostHomeDir, RequiredHomePaths: []string{".tool.json", ".tool"}}))
			want := []mount.Mount{
				{HostPath: tt.hostHomeDir + "/.tool.json", ContainerPath: "/home/dev/.tool.json", RW: true, Relabel: true},
				{HostPath: tt.hostHomeDir + "/.tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
			}
			if tt.wantGit {
				want = append(want,
					mount.Mount{HostPath: tt.hostHomeDir + "/.gitconfig", ContainerPath: "/home/dev/.gitconfig", Relabel: true},
					mount.Mount{HostPath: tt.hostHomeDir + "/.config/git", ContainerPath: "/home/dev/.config/git", Relabel: true})
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("HomeMounts = %+v, want %+v", got, want)
			}
		})
	}
}

func TestHomeMountsFollowLinks(t *testing.T) {
	t.Parallel()
	hostHomeDir := physicalTempDir(t)
	writeFile(t, filepath.Join(hostHomeDir, "dotfiles", "gitconfig"))
	makeDir(t, filepath.Join(hostHomeDir, "disk", "git"))
	makeDir(t, filepath.Join(hostHomeDir, ".config"))
	for path, target := range map[string]string{
		".tool": "dotfiles/tool", "dotfiles/tool": "../disk/tool",
		".gitconfig": "dotfiles/gitconfig", ".config/git": "../dotfiles/git", "dotfiles/git": "../disk/git",
	} {
		symlink(t, target, filepath.Join(hostHomeDir, path))
	}
	got := mustFindHomeMounts(t, New(Config{ContainerHomeDir: "/home/dev", HostHomeDir: hostHomeDir, RequiredHomePaths: []string{".tool"}}))
	want := []mount.Mount{
		{HostPath: hostHomeDir + "/disk/tool", ContainerPath: "/home/dev/.tool", RW: true, Relabel: true},
		{HostPath: hostHomeDir + "/dotfiles/gitconfig", ContainerPath: "/home/dev/.gitconfig", Relabel: true},
		{HostPath: hostHomeDir + "/disk/git", ContainerPath: "/home/dev/.config/git", Relabel: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HomeMounts = %+v, want %+v", got, want)
	}
}

func TestHomeMountsNameTheRefusedPath(t *testing.T) {
	t.Parallel()
	hostHomeDir := physicalTempDir(t)
	symlink(t, "x:", filepath.Join(hostHomeDir, ".tool"))
	_, err := New(Config{HostHomeDir: hostHomeDir, RequiredHomePaths: []string{".tool"}}).HomeMounts()
	want := fmt.Sprintf("cannot mount %q: podman cannot mount %q because of the colon", hostHomeDir+"/.tool", hostHomeDir+"/x:")
	if err == nil || err.Error() != want {
		t.Errorf("HomeMounts error = %v, want %q", err, want)
	}
}

func TestFindOptionalHostFilesFollowsLinks(t *testing.T) {
	t.Parallel()
	dir := physicalTempDir(t)
	want := optionalHostFiles{etcGitconfigPath: filepath.Join(dir, "gitconfig"), sshAgentSocketPath: createListeningSocket(t)}
	writeFile(t, want.etcGitconfigPath)
	symlink(t, "gitconfig", filepath.Join(dir, "etc-gitconfig"))
	symlink(t, want.sshAgentSocketPath, filepath.Join(dir, "first"))
	symlink(t, "first", filepath.Join(dir, "second"))
	if got := findOptionalHostFiles(filepath.Join(dir, "etc-gitconfig"), filepath.Join(dir, "second")); got != want {
		t.Errorf("findOptionalHostFiles = %+v, want %+v", got, want)
	}
}

func TestFindOptionalHostFiles(t *testing.T) {
	t.Parallel()
	etcGitconfigPath := filepath.Join(physicalTempDir(t), "gitconfig")
	writeFile(t, etcGitconfigPath)
	sshAgentSocketPath := createListeningSocket(t)

	got := findOptionalHostFiles(etcGitconfigPath, sshAgentSocketPath)
	want := optionalHostFiles{etcGitconfigPath: etcGitconfigPath, sshAgentSocketPath: sshAgentSocketPath}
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

func mustFindHomeMounts(t *testing.T, b *Bindings) []mount.Mount {
	t.Helper()
	mounts, err := b.HomeMounts()
	if err != nil {
		t.Fatal(err)
	}
	return mounts
}

func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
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
	if socketDir, err = filepath.EvalSymlinks(socketDir); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(socketDir, "agent.sock")
	l, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return socketPath
}
