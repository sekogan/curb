package mount

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// CheckExposure returns an error when the container could change one of protectedHostPaths.
// The protected paths are absolute.
// It checks the workspace first and then the read-write mounts in order.
// A mount exposes a path when it holds the path or a directory on the way to it.
// Symlinks on the way are followed. The directories that hold them count too.
// A path may be missing. A missing mount source exposes nothing.
// The error has a second line when the protected path is a symlink and only its target is exposed.
// An error of a mount with a ConfigPath starts with the quoted ConfigPath.
func CheckExposure(mounts []Mount, workspaceDir string, protectedHostPaths []string) error {
	var routes []route
	for _, path := range protectedHostPaths {
		r, err := findRoute(path)
		if err != nil {
			return err
		}
		routes = append(routes, r)
	}
	if err := checkExposesNone(workspaceDir, routes, "workspace"); err != nil {
		return fmt.Errorf("cannot use %q as the workspace: %w", workspaceDir, err)
	}
	for _, m := range mounts {
		if !m.RW {
			continue
		}
		if err := checkExposesNone(m.HostPath, routes, "mount"); err != nil {
			return m.quoteOrigin(fmt.Errorf("cannot mount %q as rw: %w", m.HostPath, err))
		}
	}
	return nil
}

// quoteOrigin puts the quoted ConfigPath of m before err. It returns err for a mount without a ConfigPath.
func (m Mount) quoteOrigin(err error) error {
	if m.ConfigPath == "" {
		return err
	}
	return fmt.Errorf("%q: %w", m.ConfigPath, err)
}

// checkExposesNone returns an error when the file at hostPath is on one of routes.
// use says what the file is for the user.
func checkExposesNone(hostPath string, routes []route, use string) error {
	info, err := os.Stat(hostPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return withoutPath(err)
	}
	for _, r := range routes {
		for _, file := range r.files {
			if os.SameFile(info, file.info) {
				return exposureError(r, file, use)
			}
		}
	}
	return nil
}

func exposureError(r route, file passedFile, use string) error {
	err := fmt.Errorf("the tool could change %q", r.path)
	if !file.behindPath {
		return err
	}
	kind := "file"
	if info, statErr := os.Stat(r.path); statErr == nil && info.IsDir() {
		kind = "directory"
	}
	return fmt.Errorf("%w\nreplace the symlink %q with a %s to use this %s", err, r.path, kind, use)
}
