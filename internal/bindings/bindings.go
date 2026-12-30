// Package bindings decides what one tool run shares between the host and the
// container.
package bindings

import (
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/sekogan/curb/internal/mount"
	"github.com/sekogan/curb/internal/podman"
)

const (
	etcGitconfigPath      = "/etc/gitconfig"
	sshAgentContainerPath = "/run/ssh-agent.sock"
)

var terminalEnvNames = []string{"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION"}

// gitHomePaths are the git paths under the home that a run shares read-only.
// exists reports whether a host path has the right kind for the entry.
var gitHomePaths = []struct {
	path   string
	exists func(string) bool
}{
	{".gitconfig", isRegularFile},
	{".config/git", isDir},
}

// Disabled names the optional parts of a run that are off. The zero value leaves all parts on.
type Disabled struct {
	// SSHAgent is the socket of the SSH agent and SSH_AUTH_SOCK.
	SSHAgent bool
	// GitConfig is the git configuration of the host user and of the host.
	GitConfig bool
	// Editor is the variable EDITOR of the host.
	Editor bool
	// Sudo is the use of sudo in the container.
	Sudo bool
}

// Config holds what the bindings of one tool run depend on.
type Config struct {
	// ContainerHomeDir is the home of the container user.
	ContainerHomeDir string
	// HostHomeDir is the home of the host user.
	HostHomeDir string
	// WorkspaceDir is the physical path of the workspace. The container sees it at the same path.
	WorkspaceDir string
	// Mounts are the user mounts in order.
	Mounts []mount.Mount
	// Env are the user variables of the container in order. Each one is NAME or NAME=VALUE.
	// NAME alone copies the variable from the host. A user variable wins over one that curb sets.
	Env []string
	// RequiredHomePaths are the home paths that the tool needs from the host. They are relative to the home.
	RequiredHomePaths []string
	// Getenv returns the value of the host environment variable with the given name.
	// It returns "" when the variable is not set.
	Getenv func(string) string
	// Disabled are the parts of the run that are off.
	Disabled Disabled
}

// Bindings are the bindings between the host and the container of one tool run.
type Bindings struct{ cfg Config }

// optionalHostFiles are the physical paths of the optional host files that a run passes to the container.
// A path is "" when the run passes no such file.
type optionalHostFiles struct {
	etcGitconfigPath   string
	sshAgentSocketPath string
}

// New returns the bindings that cfg describes.
func New(cfg Config) *Bindings {
	return &Bindings{cfg: cfg}
}

// ProtectedPaths returns the container paths of the bindings that a user
// mount must not hide. A disabled git configuration has no protected paths.
func (b *Bindings) ProtectedPaths() []string {
	if b.cfg.Disabled.GitConfig {
		return nil
	}
	var paths []string
	for _, g := range gitHomePaths {
		paths = append(paths, path.Join(b.cfg.ContainerHomeDir, g.path))
	}
	return paths
}

// HomeMounts returns the mounts of paths in the host home.
// They are the paths that the tool needs, read-write, and then the git paths that exist now, read-only.
// A disabled git configuration adds no git paths.
// The host paths are physical. A path that the tool needs may be missing.
// It returns an error when it cannot follow one of the paths or podman cannot mount one of them.
func (b *Bindings) HomeMounts() ([]mount.Mount, error) {
	var mounts []mount.Mount
	for _, p := range b.cfg.RequiredHomePaths {
		m, err := b.homeMount(p, true)
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, m)
	}
	if b.cfg.Disabled.GitConfig {
		return mounts, nil
	}
	for _, g := range gitHomePaths {
		if !g.exists(b.hostHomePath(g.path)) {
			continue
		}
		m, err := b.homeMount(g.path, false)
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, m)
	}
	return mounts, nil
}

// RunOptions returns the podman run of image with the tool arguments
// toolArgs. homeMounts are the mounts of HomeMounts.
func (b *Bindings) RunOptions(image string, homeMounts []mount.Mount, toolArgs []string) podman.RunOptions {
	return b.runOptions(image, homeMounts, toolArgs, findOptionalHostFiles(etcGitconfigPath, b.cfg.Getenv("SSH_AUTH_SOCK")))
}

// findOptionalHostFiles returns the physical paths of the optional host files that exist.
// etcGitconfigPath counts only when it leads to a regular file.
// sshAgentSocketPath counts only when it leads to a socket.
func findOptionalHostFiles(etcGitconfigPath, sshAgentSocketPath string) optionalHostFiles {
	var f optionalHostFiles
	if configPath, err := filepath.EvalSymlinks(etcGitconfigPath); err == nil && isRegularFile(configPath) {
		f.etcGitconfigPath = configPath
	}
	if socketPath, err := filepath.EvalSymlinks(sshAgentSocketPath); err == nil && isSocket(socketPath) {
		f.sshAgentSocketPath = socketPath
	}
	return f
}

// runOptions returns the podman run of image with homeMounts and the tool arguments toolArgs.
// files are the optional host files that exist. A disabled part does not use its file.
func (b *Bindings) runOptions(image string, homeMounts []mount.Mount, toolArgs []string, files optionalHostFiles) podman.RunOptions {
	r := podman.RunOptions{
		Image:           image,
		WorkDir:         b.cfg.WorkspaceDir,
		Args:            toolArgs,
		NoNewPrivileges: b.cfg.Disabled.Sudo,
	}
	r.Mounts = append(r.Mounts, mount.Mount{HostPath: b.cfg.WorkspaceDir, ContainerPath: b.cfg.WorkspaceDir, RW: true, Relabel: true})
	r.Mounts = append(r.Mounts, b.cfg.Mounts...)
	r.Mounts = append(r.Mounts, homeMounts...)
	if files.etcGitconfigPath != "" && !b.cfg.Disabled.GitConfig {
		r.Mounts = append(r.Mounts, mount.Mount{HostPath: files.etcGitconfigPath, ContainerPath: etcGitconfigPath})
	}
	if files.sshAgentSocketPath != "" && !b.cfg.Disabled.SSHAgent {
		r.Mounts = append(r.Mounts, mount.Mount{HostPath: files.sshAgentSocketPath, ContainerPath: sshAgentContainerPath, RW: true})
		r.Env = append(r.Env, "SSH_AUTH_SOCK="+sshAgentContainerPath)
		r.NoLabel = true
	}
	if editor := b.cfg.Getenv("EDITOR"); editor != "" && !b.cfg.Disabled.Editor {
		r.Env = append(r.Env, "EDITOR="+editor)
	}
	r.Env = append(r.Env, terminalEnvNames...)
	r.Env = append(r.Env, b.cfg.Env...)
	return r
}

// homeMount returns a relabelled mount of the home path p of the host home.
// The host path is physical. The container path is the same path under the container home.
// rw makes it read-write.
func (b *Bindings) homeMount(p string, rw bool) (mount.Mount, error) {
	sourcePath := b.hostHomePath(p)
	hostPath, err := mount.ResolvePath(sourcePath)
	if err != nil {
		return mount.Mount{}, fmt.Errorf("cannot mount %q: %w", sourcePath, err)
	}
	return mount.Mount{
		HostPath:      hostPath,
		ContainerPath: path.Join(b.cfg.ContainerHomeDir, p),
		RW:            rw,
		Relabel:       true,
	}, nil
}

func (b *Bindings) hostHomePath(p string) string {
	return filepath.Join(b.cfg.HostHomeDir, filepath.FromSlash(p))
}

func isRegularFile(hostPath string) bool {
	info, err := os.Stat(hostPath)
	return err == nil && info.Mode().IsRegular()
}

func isDir(hostPath string) bool {
	info, err := os.Stat(hostPath)
	return err == nil && info.IsDir()
}

func isSocket(hostPath string) bool {
	info, err := os.Stat(hostPath)
	return err == nil && info.Mode()&os.ModeSocket != 0
}
