// Package mount parses mount specs and checks the mounts of one start.
// The workspace mount is one of them.
package mount

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// systemPaths are the paths of the system directories. In the container a
// mount must not hide them. On the host a relabelled mount must not take its
// source from them.
var systemPaths = []string{
	"/bin", "/dev", "/etc", "/lib", "/lib64", "/proc", "/run", "/sbin", "/sys", "/usr",
	"/var/lib", "/var/cache",
}

// containerSystemPaths are the system paths and the temp paths of the container.
var containerSystemPaths = slices.Concat(systemPaths, []string{"/tmp", "/var/tmp"})

// Mount is one bind mount of a host path.
type Mount struct {
	HostPath, ContainerPath string
	RW, Relabel             bool
	// ConfigPath is the path of the configuration file that gave the mount.
	// It is "" for a mount from the command line.
	ConfigPath string
	// TrustedOrigin means that the user gave the mount in the user file or on the command line.
	// A tool can write any other origin.
	TrustedOrigin bool
}

// Mode returns the mode of m, "ro" or "rw".
func (m Mount) Mode() string {
	if m.RW {
		return "rw"
	}
	return "ro"
}

// ParseSpec turns SRC[:DEST][:ro|rw] into a relabelled Mount. A relative SRC is
// resolved against workspaceDir. The HostPath is the physical path of SRC.
// Without DEST the ContainerPath is the HostPath.
// A missing SRC is an error. So is a colon in its physical path.
// The HostPath and the ContainerPath are clean: they have no trailing slash and no "..".
// ConfigPath and TrustedOrigin stay unset.
func ParseSpec(spec, workspaceDir string) (Mount, error) {
	fields := splitSpec(spec)
	srcPath := fields[0]
	destPath, mode := "", ""
	for _, field := range fields[1:] {
		switch {
		case strings.HasPrefix(field, "/"):
			if destPath != "" {
				return Mount{}, fmt.Errorf("invalid mount spec %q: more than one destination", spec)
			}
			destPath = filepath.Clean(field)
		case field == "ro" || field == "rw":
			if mode != "" {
				return Mount{}, fmt.Errorf("invalid mount spec %q: more than one mode", spec)
			}
			mode = field
		default:
			return Mount{}, fmt.Errorf("invalid mount spec %q: %q is neither an absolute DEST nor ro/rw", spec, field)
		}
	}
	if srcPath == "" {
		return Mount{}, fmt.Errorf("invalid mount spec %q: empty source", spec)
	}
	sourcePath := srcPath
	if !filepath.IsAbs(sourcePath) {
		sourcePath = filepath.Join(workspaceDir, sourcePath)
	}
	hostPath, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return Mount{}, fmt.Errorf("mount source %q does not exist", srcPath)
	}
	if err := checkColon(hostPath); err != nil {
		return Mount{}, fmt.Errorf("cannot mount %q: %w", sourcePath, err)
	}
	m := Mount{HostPath: hostPath, ContainerPath: destPath, RW: mode == "rw", Relabel: true}
	if destPath == "" {
		m.ContainerPath = hostPath
	}
	return m, nil
}

func splitSpec(spec string) []string {
	fields := strings.Split(spec, ":")
	if len(fields) > 1 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	return fields
}

// CheckMounts checks the user mounts in order and then the workspace.
// The workspace is mounted at the same path in the container.
// It returns the first error.
// A mount must not use workspaceDir as DEST.
// The container path of a mount must neither hide nor lie inside protectedPaths.
// It must not hide the system paths or the temp paths but may lie inside them.
// The host path of a relabelled mount must not equal, hold or lie inside the system paths.
// Two mounts must not share a container path unless they have the same host path and mode.
// The same rules hold for workspaceDir as a relabelled mount at its own path.
// workspaceDir must not hold a colon.
// Each error is one line. It names the container path too when it differs from the host path.
// An error of a mount with a ConfigPath starts with the quoted ConfigPath.
func CheckMounts(mounts []Mount, workspaceDir string, protectedPaths []string) error {
	for i, m := range mounts {
		err := checkMount(m, workspaceDir, protectedPaths)
		if err == nil {
			err = checkConflictsNone(m, mounts[:i])
		}
		if err != nil {
			return m.quoteOrigin(err)
		}
	}
	if err := checkWorkspace(workspaceDir, protectedPaths); err != nil {
		return fmt.Errorf("cannot use %q as the workspace: %w", workspaceDir, err)
	}
	return nil
}

func checkWorkspace(workspaceDir string, protectedPaths []string) error {
	if err := checkContainerPath(workspaceDir, protectedPaths); err != nil {
		return err
	}
	if err := checkHostPath(workspaceDir); err != nil {
		return err
	}
	return checkColon(workspaceDir)
}

// RemoveDuplicates returns mounts without the mounts that repeat an earlier one.
// Two mounts are equal when their host path, container path and mode are equal.
// Their ConfigPath may differ. The order stays.
func RemoveDuplicates(mounts []Mount) []Mount {
	var unique []Mount
	for _, m := range mounts {
		if !slices.ContainsFunc(unique, m.equals) {
			unique = append(unique, m)
		}
	}
	return unique
}

// SelectUntrusted returns the mounts without a trusted origin.
// It leaves out a mount that is equal to one with a trusted origin, as RemoveDuplicates compares them.
// Such a mount adds no access. The order stays. Equal untrusted mounts all stay.
func SelectUntrusted(mounts []Mount) []Mount {
	var trusted, untrusted []Mount
	for _, m := range mounts {
		if m.TrustedOrigin {
			trusted = append(trusted, m)
		}
	}
	for _, m := range mounts {
		if !m.TrustedOrigin && !slices.ContainsFunc(trusted, m.equals) {
			untrusted = append(untrusted, m)
		}
	}
	return untrusted
}

func (m Mount) equals(other Mount) bool {
	return m.HostPath == other.HostPath && m.ContainerPath == other.ContainerPath && m.RW == other.RW
}

// checkMount returns an error when m uses workspaceDir as DEST or its container path breaks the container rules.
// It also returns an error when m is relabelled and its host path breaks the host rule.
func checkMount(m Mount, workspaceDir string, protectedPaths []string) error {
	if strings.TrimSuffix(m.ContainerPath, "/") == workspaceDir {
		return fmt.Errorf("cannot mount %q at %q: the workspace is mounted there", m.HostPath, workspaceDir)
	}
	err := checkContainerPath(m.ContainerPath, protectedPaths)
	if err == nil && m.Relabel {
		if hostErr := checkHostPath(m.HostPath); hostErr != nil {
			err = fmt.Errorf("the source %w", hostErr)
		}
	}
	switch {
	case err == nil:
		return nil
	case m.ContainerPath == m.HostPath:
		return fmt.Errorf("cannot mount %q: %w", m.HostPath, err)
	default:
		return fmt.Errorf("cannot mount %q at %q: %w", m.HostPath, m.ContainerPath, err)
	}
}

// checkConflictsNone returns an error when one of earlierMounts has the container path of m but another host path or mode.
func checkConflictsNone(m Mount, earlierMounts []Mount) error {
	for _, earlier := range earlierMounts {
		if filepath.Clean(earlier.ContainerPath) != filepath.Clean(m.ContainerPath) {
			continue
		}
		if earlier.HostPath == m.HostPath && earlier.RW == m.RW {
			continue
		}
		origin := "the command line"
		if earlier.ConfigPath != "" {
			origin = strconv.Quote(earlier.ConfigPath)
		}
		return fmt.Errorf("cannot mount %q at %q as %s: %s already mounts %q there as %s",
			m.HostPath, m.ContainerPath, m.Mode(), origin, earlier.HostPath, earlier.Mode())
	}
	return nil
}

// checkContainerPath returns an error when the container path breaks the container rules.
func checkContainerPath(path string, protectedPaths []string) error {
	if err := checkOverlapsNone(path, protectedPaths); err != nil {
		return err
	}
	return checkHidesNone(path, containerSystemPaths)
}

// checkHostPath returns an error when the host path equals, contains or lies inside one of the system paths.
// The error text starts with the quoted path.
func checkHostPath(path string) error {
	trimmedPath := strings.TrimSuffix(path, "/")
	if p, found := findHiddenPath(path, systemPaths); found {
		if p == trimmedPath {
			return fmt.Errorf("%q is a host system path", path)
		}
		return fmt.Errorf("%q contains the host system path %q", path, p)
	}
	if p, found := findContainingPath(trimmedPath, systemPaths); found {
		return fmt.Errorf("%q is inside the host system path %q", path, p)
	}
	return nil
}

// checkOverlapsNone returns an error when path equals, hides or lies inside one of protectedPaths.
func checkOverlapsNone(path string, protectedPaths []string) error {
	if err := checkHidesNone(path, protectedPaths); err != nil {
		return err
	}
	if p, found := findContainingPath(path, protectedPaths); found {
		return fmt.Errorf("%q is inside %q", path, p)
	}
	return nil
}

// checkHidesNone returns an error when path equals or hides one of protectedPaths.
func checkHidesNone(path string, protectedPaths []string) error {
	p, found := findHiddenPath(path, protectedPaths)
	switch {
	case !found:
		return nil
	case p == strings.TrimSuffix(path, "/"):
		return fmt.Errorf("%q is a protected path", path)
	default:
		return fmt.Errorf("%q hides %q", path, p)
	}
}

// findHiddenPath returns the first of paths that path equals or contains.
// A trailing slash of path is ignored.
func findHiddenPath(path string, paths []string) (string, bool) {
	prefixPath := strings.TrimSuffix(path, "/") + "/"
	for _, p := range paths {
		if strings.HasPrefix(p+"/", prefixPath) {
			return p, true
		}
	}
	return "", false
}

// findContainingPath returns the first of paths that contains path.
func findContainingPath(path string, paths []string) (string, bool) {
	for _, p := range paths {
		if strings.HasPrefix(path, p+"/") {
			return p, true
		}
	}
	return "", false
}
