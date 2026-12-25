// Package bindings decides what one tool run shares between the host and the
// container.
package bindings

import (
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
	// RequiredHomePaths are the home paths that the tool needs from the host. They are relative to the home.
	RequiredHomePaths []string
	// Getenv returns the value of the host environment variable with the given name.
	// It returns "" when the variable is not set.
	Getenv func(string) string
}

// Bindings are the bindings between the host and the container of one tool run.
type Bindings struct{ cfg Config }

// optionalHostFiles are the optional host files that a run passes to the container.
type optionalHostFiles struct {
	hasEtcGitconfig    bool
	sshAgentSocketPath string
}

// New returns the bindings that cfg describes.
func New(cfg Config) *Bindings {
	return &Bindings{cfg: cfg}
}

// ProtectedPaths returns the container paths of the bindings that a user
// mount must not hide.
func (b *Bindings) ProtectedPaths() []string {
	var paths []string
	for _, g := range gitHomePaths {
		paths = append(paths, path.Join(b.cfg.ContainerHomeDir, g.path))
	}
	return paths
}

// HomeMounts returns the mounts of paths in the host home.
// They are the paths that the tool needs, read-write, and then the git paths that exist now, read-only.
// The host paths may go through symlinks.
func (b *Bindings) HomeMounts() []mount.Mount {
	var mounts []mount.Mount
	for _, p := range b.cfg.RequiredHomePaths {
		mounts = append(mounts, b.homeMount(p, true))
	}
	for _, g := range gitHomePaths {
		if m := b.homeMount(g.path, false); g.exists(m.HostPath) {
			mounts = append(mounts, m)
		}
	}
	return mounts
}

// RunOptions returns the podman run of image with the tool arguments
// toolArgs. homeMounts are the mounts of HomeMounts with physical host paths.
func (b *Bindings) RunOptions(image string, homeMounts []mount.Mount, toolArgs []string) podman.RunOptions {
	return b.runOptions(image, homeMounts, toolArgs, findOptionalHostFiles(etcGitconfigPath, b.cfg.Getenv("SSH_AUTH_SOCK")))
}

// findOptionalHostFiles reports which optional host files exist.
// sshAgentSocketPath counts only when it names a socket.
func findOptionalHostFiles(etcGitconfigPath, sshAgentSocketPath string) optionalHostFiles {
	f := optionalHostFiles{hasEtcGitconfig: isRegularFile(etcGitconfigPath)}
	if isSocket(sshAgentSocketPath) {
		f.sshAgentSocketPath = sshAgentSocketPath
	}
	return f
}

// runOptions returns the podman run of image with homeMounts and the tool arguments toolArgs.
// files are the optional host files that exist.
func (b *Bindings) runOptions(image string, homeMounts []mount.Mount, toolArgs []string, files optionalHostFiles) podman.RunOptions {
	r := podman.RunOptions{
		Image:   image,
		WorkDir: b.cfg.WorkspaceDir,
		Args:    toolArgs,
	}
	r.Mounts = append(r.Mounts, mount.Mount{HostPath: b.cfg.WorkspaceDir, ContainerPath: b.cfg.WorkspaceDir, RW: true, Relabel: true})
	r.Mounts = append(r.Mounts, b.cfg.Mounts...)
	r.Mounts = append(r.Mounts, homeMounts...)
	if files.hasEtcGitconfig {
		r.Mounts = append(r.Mounts, mount.Mount{HostPath: etcGitconfigPath, ContainerPath: etcGitconfigPath})
	}
	if files.sshAgentSocketPath != "" {
		r.Mounts = append(r.Mounts, mount.Mount{HostPath: files.sshAgentSocketPath, ContainerPath: sshAgentContainerPath, RW: true})
		r.Env = append(r.Env, "SSH_AUTH_SOCK="+sshAgentContainerPath)
		r.NoLabel = true
	}
	if editor := b.cfg.Getenv("EDITOR"); editor != "" {
		r.Env = append(r.Env, "EDITOR="+editor)
	}
	r.Env = append(r.Env, terminalEnvNames...)
	return r
}

// homeMount returns a relabelled mount of the home path p of the host home.
// The container path is the same path under the container home. rw makes it read-write.
func (b *Bindings) homeMount(p string, rw bool) mount.Mount {
	hostPath := filepath.Join(b.cfg.HostHomeDir, filepath.FromSlash(p))
	return mount.Mount{
		HostPath:      hostPath,
		ContainerPath: path.Join(b.cfg.ContainerHomeDir, p),
		RW:            rw,
		Relabel:       true,
		SourcePath:    hostPath,
	}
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
