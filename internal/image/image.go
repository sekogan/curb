// Package image builds and locks the curb images. It knows no tool.
package image

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/sekogan/curb/internal/podman"
)

const (
	managedLabel    = "curb2.managed=true"
	versionLabel    = "curb2.version"
	dockerfileLabel = "curb2.dockerfile"
	commonIDLabel   = "curb2.common-id"
)

const (
	maxTagSlugLength = 60
	tagHashBytes     = 10
)

// Engine is the part of podman that the images use.
type Engine interface {
	ImageExists(ctx context.Context, name string) (bool, error)
	ReadImageLabel(ctx context.Context, name, key string) (string, error)
	ReadImageID(ctx context.Context, name string) (string, error)
	BuildImage(ctx context.Context, b podman.BuildOptions) error
	PruneImages(ctx context.Context, label string) error
}

// image is the part that every curb image has.
// That is a name, an engine, a lock file and the text of its Dockerfile.
type image struct {
	engine     Engine
	name       string
	lockDir    string
	dockerfile string
}

// Name returns the image name.
func (i image) Name() string { return i.name }

// Exists reports whether the image exists.
func (i image) Exists(ctx context.Context) (bool, error) {
	return i.engine.ImageExists(ctx, i.name)
}

// HasCurrentDockerfile reports whether the existing image was built from the Dockerfile of i.
// It compares the curb2.dockerfile label. An image without the label gives false.
func (i image) HasCurrentDockerfile(ctx context.Context) (bool, error) {
	hash, err := i.engine.ReadImageLabel(ctx, i.name, dockerfileLabel)
	return err == nil && hash == dockerfileHash(i.dockerfile), err
}

// PruneUntagged removes the untagged images with the label curb2.managed=true.
// These are the old images that curb built.
func (i image) PruneUntagged(ctx context.Context) error {
	return i.engine.PruneImages(ctx, managedLabel)
}

// imageTag returns the tag of the images of the user uid on base.
// Two different bases never share a tag. The tag is valid for podman for every base.
func imageTag(uid int, base string) string {
	return "uid-" + strconv.Itoa(uid) + "-" + shortSlug(base) + "." + baseHash(base)
}

func shortSlug(base string) string {
	s := slug(base)
	return s[:min(len(s), maxTagSlugLength)]
}

func baseHash(base string) string {
	hash := sha256.Sum256([]byte(base))
	return strings.ToLower(base32.StdEncoding.EncodeToString(hash[:tagHashBytes]))
}

// dockerfileHash returns the SHA-256 of the text of a Dockerfile in hex.
func dockerfileHash(dockerfile string) string {
	hash := sha256.Sum256([]byte(dockerfile))
	return hex.EncodeToString(hash[:])
}

func slug(s string) string {
	notSlugChar := func(r rune) bool { return !isSlugChar(r) }
	return strings.Join(strings.FieldsFunc(s, notSlugChar), "-")
}

func isSlugChar(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
}
