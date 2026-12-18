// Package imagebuilder brings the common image and the tool image of one
// start up to date.
package imagebuilder

import (
	"github.com/sekogan/curb/internal/image"
)

// Tool is the part of a tool that the builder uses.
type Tool interface {
	Name() string
	Dockerfile() string
}

// Config holds the inputs of a Builder.
type Config struct {
	// Engine runs the image commands.
	Engine image.Engine
	// LockDir is the directory of the image lock files.
	LockDir string
	// BaseImage is the image that the common image starts from.
	BaseImage string
	// User, UID and GID describe the host user that the common image adds.
	User     string
	UID, GID int
	// Tool is the tool that the tool image installs.
	Tool Tool
}

// Builder owns the common image and the tool image of one start.
type Builder struct {
	commonImage image.CommonBaseImage
	toolImage   image.ToolImage
}

// New returns the builder of the common image and the tool image that cfg describes.
func New(cfg Config) *Builder {
	common := image.NewCommonBaseImage(cfg.Engine, cfg.LockDir, cfg.BaseImage, cfg.User, cfg.UID, cfg.GID)
	return &Builder{
		commonImage: common,
		toolImage:   image.NewToolImage(common, cfg.Tool.Name(), cfg.Tool.Dockerfile()),
	}
}

// ToolImageName returns the name of the tool image.
func (b *Builder) ToolImageName() string {
	return b.toolImage.Name()
}
