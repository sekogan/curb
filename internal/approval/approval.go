// Package approval remembers which mounts and base images the user allowed.
package approval

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sekogan/curb/internal/mount"
)

// Approval is one permission of the user.
type Approval struct{ text string }

// ForMount returns the approval of m in the workspace workspaceDir.
// It covers the host path, the container path and the mode of m.
func ForMount(workspaceDir string, m mount.Mount) Approval {
	return Approval{fmt.Sprintf("workspace: %q\nsource: %q\ndestination: %q\nmode: %s\n",
		workspaceDir, m.HostPath, m.ContainerPath, m.Mode())}
}

// ForBaseImage returns the approval of the base image name.
// It covers the exact text of name in all workspaces.
func ForBaseImage(name string) Approval {
	return Approval{fmt.Sprintf("base-image: %q\n", name)}
}

// Store is a directory of approvals.
//
// Each approval is one file. The file name is the SHA-256 of the content in hex.
// Only the presence of a file counts. To take an approval back, delete its file.
// The content is text for the user, with quoted values.
// An approval of a mount has this form:
//
//	workspace: "/home/me/app"
//	source: "/home/me/datasets"
//	destination: "/data"
//	mode: rw
//
// An approval of a base image has this form:
//
//	base-image: "ghcr.io/my-org/dev:latest"
type Store struct{ dir string }

// NewStore returns the store in dir. It touches no file.
func NewStore(dir string) Store {
	return Store{dir: dir}
}

// Has reports whether the store holds a.
func (s Store) Has(a Approval) (bool, error) {
	_, err := os.Lstat(s.filePath(a))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Add stores a. It does nothing new when the store already holds a.
// Only the user can read the new files and directories.
func (s Store) Add(a Approval) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.filePath(a), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(a.text)
	return errors.Join(err, f.Close())
}

func (s Store) filePath(a Approval) string {
	return filepath.Join(s.dir, fmt.Sprintf("%x", sha256.Sum256([]byte(a.text))))
}
