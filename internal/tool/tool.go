// Package tool defines the Tool type. It holds no knowledge of any tool.
package tool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// RequiredFile is a home file the tool needs from the host.
type RequiredFile struct {
	Path           string
	InitialContent string
}

// Spec is what a tool package states about its tool. Its home paths are relative to the home.
type Spec struct {
	// Name is the tool name on the command line.
	// It is also the program that the container starts.
	Name string
	// Dockerfile is the Dockerfile of the tool image.
	Dockerfile string
	// RequiredFiles are home files that the tool keeps on the host, such as its settings.
	// A missing file starts with InitialContent.
	// The container gets them read-write. So they survive between runs.
	RequiredFiles []RequiredFile
	// RequiredDirs are home directories that the tool keeps on the host, such as its history.
	// The container gets them read-write. So they survive between runs.
	RequiredDirs []string
	// ImagePaths are home paths that the tool image fills, such as the place of its binary.
	// A mount must not hide them.
	ImagePaths []string
	// LatestVersionURL is the URL that answers with the latest tool version.
	LatestVersionURL string
	// ParseLatestVersion parses the response body of LatestVersionURL into a version.
	// It checks the version format of its vendor and returns an error for another format.
	ParseLatestVersion func(body []byte) (string, error)
}

// Tool is one supported tool. It has no exported fields. Only a Registry makes one.
type Tool struct{ spec Spec }

// Registry holds the known tools.
type Registry struct{ tools []Tool }

// NewRegistry returns a registry of the tools described by specs, in the
// given order. It returns an error when two specs have the same name.
// It also returns an error for a spec without LatestVersionURL or
// ParseLatestVersion. It copies the slices of each spec.
func NewRegistry(specs ...Spec) (*Registry, error) {
	r := &Registry{}
	for _, s := range specs {
		if _, found := r.Find(s.Name); found {
			return nil, fmt.Errorf("tool %q is registered twice", s.Name)
		}
		if s.LatestVersionURL == "" || s.ParseLatestVersion == nil {
			return nil, fmt.Errorf("tool %q has no version source", s.Name)
		}
		s.RequiredFiles = slices.Clone(s.RequiredFiles)
		s.RequiredDirs = slices.Clone(s.RequiredDirs)
		s.ImagePaths = slices.Clone(s.ImagePaths)
		r.tools = append(r.tools, Tool{spec: s})
	}
	return r, nil
}

// Find returns the tool with the given name.
func (r *Registry) Find(name string) (Tool, bool) {
	for _, t := range r.tools {
		if t.spec.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// All returns every tool in the order of registration.
func (r *Registry) All() []Tool {
	return slices.Clone(r.tools)
}

// Names returns the name of every tool in the order of registration.
// The slice is new on each call.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for _, t := range r.tools {
		names = append(names, t.spec.Name)
	}
	return names
}

// Name returns the tool name on the command line.
func (t Tool) Name() string {
	return t.spec.Name
}

// Dockerfile returns the Dockerfile of the tool image.
func (t Tool) Dockerfile() string {
	return t.spec.Dockerfile
}

// RequiredPaths returns the home paths of the required files and then the required dirs.
// The slice is new on each call.
func (t Tool) RequiredPaths() []string {
	paths := make([]string, 0, len(t.spec.RequiredFiles)+len(t.spec.RequiredDirs))
	for _, f := range t.spec.RequiredFiles {
		paths = append(paths, f.Path)
	}
	return append(paths, t.spec.RequiredDirs...)
}

// ProtectedPaths returns every home path that a user mount must not hide.
// These are the required files, the required dirs and the image paths.
// The slice is new on each call.
func (t Tool) ProtectedPaths() []string {
	return append(t.RequiredPaths(), t.spec.ImagePaths...)
}

// CreateRequiredPaths creates the missing required files and dirs under hostHomeDir.
// It leaves the files and dirs that exist unchanged.
func (t Tool) CreateRequiredPaths(hostHomeDir string) error {
	for _, f := range t.spec.RequiredFiles {
		if err := createFile(filepath.Join(hostHomeDir, f.Path), f.InitialContent); err != nil {
			return err
		}
	}
	for _, d := range t.spec.RequiredDirs {
		if err := os.MkdirAll(filepath.Join(hostHomeDir, d), 0o777); err != nil {
			return err
		}
	}
	return nil
}

func createFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}
