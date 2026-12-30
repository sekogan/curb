package podman

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/sekogan/curb/internal/mount"
)

// RunOptions describe one interactive podman run. Mounts holds every mount,
// the workspace included. WorkDir only sets the start directory. podman adds
// no mount on its own. Entrypoint is the program to start. It replaces the
// ENTRYPOINT of the image unless it is empty. NoNewPrivileges stops programs
// such as sudo from gaining rights.
type RunOptions struct {
	Image, WorkDir  string
	Entrypoint      string
	Mounts          []mount.Mount
	Env, Args       []string
	NoLabel         bool
	NoNewPrivileges bool
}

// ExecRun replaces the process with podman run. It returns only on failure.
func (c CLI) ExecRun(o RunOptions) error {
	argv := append([]string{c.BinPath}, runArgs(o)...)
	if err := syscall.Exec(c.BinPath, argv, os.Environ()); err != nil {
		return fmt.Errorf("cannot run %s: %w", c.BinPath, err)
	}
	return nil
}

func runArgs(o RunOptions) []string {
	args := []string{"run", "--rm", "--init", "--interactive", "--tty", "--userns=keep-id"}
	for _, m := range o.Mounts {
		args = append(args, "-v", volume(m))
	}
	if o.WorkDir != "" {
		args = append(args, "--workdir", o.WorkDir)
	}
	for _, env := range o.Env {
		args = append(args, "--env", env)
	}
	if o.NoLabel {
		args = append(args, "--security-opt", "label=disable")
	}
	if o.NoNewPrivileges {
		args = append(args, "--security-opt", "no-new-privileges")
	}
	if o.Entrypoint != "" {
		args = append(args, "--entrypoint", o.Entrypoint)
	}
	args = append(args, o.Image)
	return append(args, o.Args...)
}

func volume(m mount.Mount) string {
	var options []string
	if !m.RW {
		options = append(options, "ro")
	}
	if m.Relabel {
		options = append(options, "z")
	}
	v := m.HostPath + ":" + m.ContainerPath
	if len(options) > 0 {
		v += ":" + strings.Join(options, ",")
	}
	return v
}
