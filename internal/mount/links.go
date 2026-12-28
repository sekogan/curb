package mount

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// LinkDirs returns the directories whose symlinks are safe to follow.
// They are the home, each parent of the home and ~/.config.
// The parents of the physical home count too.
// So does each directory that holds a symlink on the way to the home.
// Only links directly in these directories are safe. No container can write there.
func LinkDirs(hostHomeDir string) ([]string, error) {
	home, err := findRoute(hostHomeDir)
	if err != nil {
		return nil, err
	}
	dirs := append(withParents(hostHomeDir), withParents(home.physicalPath)...)
	for _, linkPath := range home.linkPaths {
		dirs = append(dirs, filepath.Dir(linkPath))
	}
	return append(dirs, filepath.Join(hostHomeDir, ".config")), nil
}

func withParents(dir string) []string {
	dir = filepath.Clean(dir)
	dirs := []string{dir}
	for dir != "/" {
		dir = filepath.Dir(dir)
		dirs = append(dirs, dir)
	}
	return dirs
}

// CheckWorkspace returns an error when the path givenDir goes through a symlink inside the directory it leads to.
// It also returns an error when the physical path holds a colon or is no longer physicalDir.
func CheckWorkspace(givenDir, physicalDir string) error {
	resolvedDir, err := resolveWorkspace(givenDir)
	if err != nil {
		return workspaceError(givenDir, err)
	}
	return checkUnchanged(givenDir, physicalDir, resolvedDir)
}

func resolveWorkspace(givenDir string) (string, error) {
	r, err := findRoute(givenDir)
	if err != nil {
		return "", err
	}
	for _, linkPath := range r.linkPaths {
		if _, inside := findContainingPath(linkPath, []string{r.physicalPath}); inside {
			return "", newLinkError(linkPath, r.physicalPath)
		}
	}
	return r.physicalPath, checkColon(r.physicalPath)
}

func workspaceError(givenDir string, err error) error {
	err = fmt.Errorf("cannot use %q as the workspace: %w", givenDir, err)
	if link, ok := errors.AsType[linkError](err); ok {
		return fmt.Errorf("%w\nif the target is right, pass -C %q", err, link.physicalPath)
	}
	return err
}

// CheckSources checks the source paths of the user mounts in order.
// It returns an error when one goes through a symlink outside linkDirs.
// It also returns an error when the physical path holds a colon or is no longer the HostPath.
// An error of a mount with a ConfigPath starts with the quoted ConfigPath.
func CheckSources(mounts []Mount, linkDirs []string) error {
	for _, m := range mounts {
		hostPath, err := resolvePath(m.SourcePath, linkDirs)
		if err != nil {
			return sourceError(m, err)
		}
		if err := checkUnchanged(m.SourcePath, m.HostPath, hostPath); err != nil {
			return err
		}
	}
	return nil
}

func sourceError(m Mount, err error) error {
	err = m.quoteOrigin(fmt.Errorf("cannot mount %q: %w", m.SourcePath, err))
	if link, ok := errors.AsType[linkError](err); ok {
		return fmt.Errorf("%w\nif the target is right, use %q as the source", err, link.physicalPath)
	}
	return err
}

// ResolveHomeSources returns the mounts of home paths with their physical host paths.
// It returns an error when a source goes through a symlink outside linkDirs.
// It also returns an error when a physical path holds a colon. A source may be missing.
func ResolveHomeSources(mounts []Mount, linkDirs []string) ([]Mount, error) {
	var resolved []Mount
	for _, m := range mounts {
		hostPath, err := resolvePath(m.SourcePath, linkDirs)
		if err != nil {
			return nil, homeSourceError(m, err)
		}
		m.HostPath = hostPath
		resolved = append(resolved, m)
	}
	return resolved, nil
}

func homeSourceError(m Mount, err error) error {
	err = fmt.Errorf("cannot mount %q: %w", m.SourcePath, err)
	if _, ok := errors.AsType[linkError](err); ok {
		return fmt.Errorf("%w\nif the target is right, link %q directly to it", err, m.SourcePath)
	}
	return err
}

// CheckHomeSources checks mounts, a result of ResolveHomeSources, again.
// It has the same errors. It also returns an error when a source no longer leads to its HostPath.
func CheckHomeSources(mounts []Mount, linkDirs []string) error {
	resolved, err := ResolveHomeSources(mounts, linkDirs)
	if err != nil {
		return err
	}
	for i, m := range mounts {
		if err := checkUnchanged(m.SourcePath, m.HostPath, resolved[i].HostPath); err != nil {
			return err
		}
	}
	return nil
}

func checkUnchanged(path, physicalPath, newPhysicalPath string) error {
	if newPhysicalPath == physicalPath {
		return nil
	}
	return fmt.Errorf("%q changed during the start: start curb again", path)
}

// linkError means that a path goes through a symlink that a tool may have made.
// physicalPath is where the whole path leads.
type linkError struct{ linkPath, targetPath, physicalPath string }

func (e linkError) Error() string {
	return fmt.Sprintf("%q is a symlink\nit leads to %q\na tool in a container may have made this link", e.linkPath, e.targetPath)
}

// resolvePath returns the physical path of path. The end of path may be missing.
// It returns a linkError for the first symlink that does not lie directly in one of linkDirs.
// It returns another error when the physical path holds a colon.
func resolvePath(path string, linkDirs []string) (string, error) {
	r, err := findRoute(path)
	if err != nil {
		return "", err
	}
	for _, linkPath := range r.linkPaths {
		safe, err := isOneOf(filepath.Dir(linkPath), linkDirs)
		if err != nil {
			return "", err
		}
		if safe {
			continue
		}
		return "", newLinkError(linkPath, r.physicalPath)
	}
	return r.physicalPath, checkColon(r.physicalPath)
}

func newLinkError(linkPath, physicalPath string) error {
	link, err := findRoute(linkPath)
	if err != nil {
		return err
	}
	return linkError{linkPath, link.physicalPath, physicalPath}
}

func checkColon(physicalPath string) error {
	if strings.Contains(physicalPath, ":") {
		return fmt.Errorf("podman cannot mount %q because of the colon", physicalPath)
	}
	return nil
}

// isOneOf reports whether dir is the same directory as one of dirs. Missing dirs do not count.
func isOneOf(dir string, dirs []string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return false, fmt.Errorf("cannot check %q: %w", dir, withoutPath(err))
	}
	for _, d := range dirs {
		other, err := os.Stat(d)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("cannot check %q: %w", d, withoutPath(err))
		}
		if os.SameFile(info, other) {
			return true, nil
		}
	}
	return false, nil
}
