// Package image builds and locks the curb images. It knows no tool.
package image

import (
	"context"
	"strconv"
	"strings"

	"github.com/sekogan/curb/internal/podman"
)

const (
	managedLabel = "curb2.managed=true"
	versionLabel = "curb2.version"
)

// Engine is the part of podman that the images use.
type Engine interface {
	ImageExists(ctx context.Context, name string) (bool, error)
	ReadImageLabel(ctx context.Context, name, key string) (string, error)
	BuildImage(ctx context.Context, b podman.BuildOptions) error
	PruneImages(ctx context.Context, label string) error
}

// image is the part that every curb image has.
// That is a name, an engine and a lock file.
type image struct {
	engine  Engine
	name    string
	lockDir string
}

// Name returns the image name.
func (i image) Name() string { return i.name }

// Exists reports whether the image exists.
func (i image) Exists(ctx context.Context) (bool, error) {
	return i.engine.ImageExists(ctx, i.name)
}

// PruneUntagged removes the untagged images with the label curb2.managed=true.
// These are the old images that curb built.
func (i image) PruneUntagged(ctx context.Context) error {
	return i.engine.PruneImages(ctx, managedLabel)
}

func imageTag(uid int, base string) string {
	return "uid-" + strconv.Itoa(uid) + "-" + slug(base)
}

func slug(s string) string {
	notSlugChar := func(r rune) bool { return !isSlugChar(r) }
	return strings.Join(strings.FieldsFunc(s, notSlugChar), "-")
}

func isSlugChar(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
}
