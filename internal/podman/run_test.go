package podman

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sekogan/curb/internal/mount"
)

func TestRunArgs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		opts RunOptions
		want []string
	}{
		{
			name: "minimal",
			opts: RunOptions{Image: "curb2-claude:x"},
			want: []string{"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id", "curb2-claude:x"},
		},
		{
			name: "full",
			opts: RunOptions{
				Image:   "curb2-claude:x",
				WorkDir: "/work",
				Mounts: []mount.Mount{
					{HostPath: "/work", ContainerPath: "/work", RW: true, Relabel: true},
					{HostPath: "/home/u/.gitconfig", ContainerPath: "/home/u/.gitconfig", Relabel: true},
					{HostPath: "/etc/gitconfig", ContainerPath: "/etc/gitconfig"},
					{HostPath: "/run/agent.sock", ContainerPath: "/run/ssh-agent.sock", RW: true},
				},
				Env:     []string{"EDITOR=vi", "TERM"},
				Args:    []string{"--resume", "x y"},
				NoLabel: true,
			},
			want: []string{
				"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id",
				"-v", "/work:/work:z",
				"-v", "/home/u/.gitconfig:/home/u/.gitconfig:ro,z",
				"-v", "/etc/gitconfig:/etc/gitconfig:ro",
				"-v", "/run/agent.sock:/run/ssh-agent.sock",
				"--workdir", "/work",
				"--env", "EDITOR=vi", "--env", "TERM",
				"--security-opt", "label=disable",
				"curb2-claude:x", "--resume", "x y",
			},
		},
		{
			name: "entrypoint",
			opts: RunOptions{Image: "img", Entrypoint: "x", Args: []string{"-p"}},
			want: []string{"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id", "--entrypoint", "x", "img", "-p"},
		},
		{
			name: "no new privileges",
			opts: RunOptions{Image: "img", NoNewPrivileges: true},
			want: []string{"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id", "--security-opt", "no-new-privileges", "img"},
		},
		{
			name: "no new privileges without labels",
			opts: RunOptions{Image: "img", Args: []string{"x"}, NoLabel: true, NoNewPrivileges: true},
			want: []string{
				"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id",
				"--security-opt", "label=disable", "--security-opt", "no-new-privileges", "img", "x",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runArgs(tt.opts); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExecRunHelper(t *testing.T) {
	t.Parallel()
	binPath := os.Getenv("CURB_TEST_EXEC_RUN")
	if binPath == "" {
		t.Skip("runs only as a child of TestExecRun")
	}
	err := CLI{BinPath: binPath}.ExecRun(RunOptions{Image: "img", Args: []string{"a b"}})
	t.Fatalf("ExecRun returned: %v", err)
}

func TestExecRun(t *testing.T) {
	t.Parallel()
	cli, fakeDir := fakePodman(t, "exit 7")
	cmd := exec.Command(os.Args[0], "-test.run=^TestExecRunHelper$")
	cmd.Env = append(os.Environ(), "CURB_TEST_EXEC_RUN="+cli.BinPath)
	err := cmd.Run()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 7 {
		t.Fatalf("got %v, want exit status 7", err)
	}
	checkArgs(t, fakeDir, runArgs(RunOptions{Image: "img", Args: []string{"a b"}}))
}

func TestExecRunMissingBinary(t *testing.T) {
	t.Parallel()
	binPath := filepath.Join(t.TempDir(), "podman")
	if err := (CLI{BinPath: binPath}).ExecRun(RunOptions{Image: "img"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
}
