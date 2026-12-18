// Package imagebuilder brings the common image and the tool image of one
// start up to date.
package imagebuilder

import (
	"context"
	"errors"
	"log"

	"github.com/sekogan/curb/internal/image"
)

// Tool is the part of a tool that the builder uses.
type Tool interface {
	Name() string
	Dockerfile() string
	FetchLatestVersion(ctx context.Context) (string, error)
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
	// RebuildLevel says from which layer up the images get rebuilt.
	RebuildLevel RebuildLevel
	// AutoUpdate turns on the check for a newer tool version when the tool image exists.
	AutoUpdate bool
	// Log gets the progress lines.
	Log *log.Logger
}

// Builder brings the common image and the tool image of one start up to date.
type Builder struct {
	tool         Tool
	commonImage  image.CommonBaseImage
	toolImage    image.ToolImage
	rebuildLevel RebuildLevel
	autoUpdate   bool
	log          *log.Logger
}

// Plan is what a Builder must build.
// buildsCommon and buildsTool name the images to build.
// forcesTool builds the tool image even when it exists.
// updatesTool marks a stale tool image that exists.
// toolVersion is the tool version to install. "" installs the default version.
type Plan struct {
	buildsCommon bool
	buildsTool   bool
	forcesTool   bool
	updatesTool  bool
	toolVersion  string
}

// New returns the builder of the common image and the tool image that cfg describes.
func New(cfg Config) *Builder {
	common := image.NewCommonBaseImage(cfg.Engine, cfg.LockDir, cfg.BaseImage, cfg.User, cfg.UID, cfg.GID)
	return &Builder{
		tool:         cfg.Tool,
		commonImage:  common,
		toolImage:    image.NewToolImage(common, cfg.Tool.Name(), cfg.Tool.Dockerfile()),
		rebuildLevel: cfg.RebuildLevel,
		autoUpdate:   cfg.AutoUpdate,
		log:          cfg.Log,
	}
}

// ToolImageName returns the name of the tool image.
func (b *Builder) ToolImageName() string {
	return b.toolImage.Name()
}

// Plan decides what b must build. It reads the images and may fetch the latest tool version.
// It locks nothing and builds nothing.
// A failed version check of a tool image that exists returns an UpdateCheckError.
// A failed read of its version returns an UpdateError.
func (b *Builder) Plan(ctx context.Context) (Plan, error) {
	var plan Plan
	commonExists, err := b.commonImage.Exists(ctx)
	if err != nil {
		return plan, err
	}
	toolExists, err := b.toolImage.Exists(ctx)
	if err != nil {
		return plan, err
	}
	plan.buildsCommon = mustBuildCommon(commonExists, b.rebuildLevel)
	plan.forcesTool = b.rebuildLevel >= RebuildTool
	plan.buildsTool = !toolExists || plan.forcesTool || plan.buildsCommon
	if plan.buildsTool {
		plan.toolVersion = b.fetchVersionToInstall(ctx)
		return plan, nil
	}
	if !b.autoUpdate {
		return plan, nil
	}
	latest, err := b.tool.FetchLatestVersion(ctx)
	plan.updatesTool = true
	if err != nil {
		return plan, UpdateCheckError{err}
	}
	current, err := b.toolImage.ReadVersion(ctx)
	if err != nil {
		return plan, UpdateError{err}
	}
	plan.buildsTool = current != latest
	plan.toolVersion = latest
	return plan, nil
}

// Build builds the images as plan says. It does nothing when plan builds no tool image.
// It waits while another process holds the lock of an image.
// A failed build of the tool image returns a BuildError.
// Any error of an update comes back as an UpdateError.
func (b *Builder) Build(ctx context.Context, plan Plan) error {
	if !plan.buildsTool {
		return nil
	}
	err := b.buildUnderLocks(ctx, plan)
	if err != nil && plan.updatesTool {
		return UpdateError{err}
	}
	return err
}

// buildUnderLocks carries out plan under the image locks.
// It takes the lock of the lowest layer first and holds each lock until it returns.
// It skips a build that another process finished meanwhile.
// After a build it removes the old images.
// A failed build of the tool image returns a BuildError.
func (b *Builder) buildUnderLocks(ctx context.Context, plan Plan) error {
	builtCommon := false
	if plan.buildsCommon {
		commonLock, err := b.lockImage(ctx, b.commonImage)
		if err != nil {
			return err
		}
		defer commonLock.Unlock()
		builtCommon, err = b.buildCommonIfNeeded(ctx)
		if err != nil {
			return err
		}
	}
	toolLock, err := b.lockImage(ctx, b.toolImage)
	if err != nil {
		return err
	}
	defer toolLock.Unlock()

	builtByOther, err := toolImageBuiltByOther(ctx, b.toolImage, plan, builtCommon)
	if err != nil {
		return err
	}
	if builtByOther {
		return nil
	}

	b.log.Printf("building %s image %s ...", b.tool.Name(), b.toolImage.Name())
	err = b.toolImage.Build(ctx, plan.toolVersion, plan.forcesTool)
	if err != nil {
		return BuildError{err}
	}
	b.removeOldImages(ctx)
	return nil
}

// toolImageBuiltByOther reports whether another process already built img as plan needs it.
// The caller must hold the lock of img.
// It returns false when plan forces the tool build or builtCommon is true.
func toolImageBuiltByOther(ctx context.Context, img image.ToolImage, plan Plan, builtCommon bool) (bool, error) {
	if plan.forcesTool || builtCommon {
		return false, nil
	}
	if plan.updatesTool {
		current, err := img.ReadVersion(ctx)
		return current == plan.toolVersion, err
	}
	return img.Exists(ctx)
}

// lockable is an image with a lock.
type lockable interface {
	Name() string
	TryLock() (*image.HeldLock, error)
	Lock(ctx context.Context) (*image.HeldLock, error)
}

// lockImage takes the lock of img. It logs a line when it must wait for another process.
func (b *Builder) lockImage(ctx context.Context, img lockable) (*image.HeldLock, error) {
	lock, err := img.TryLock()
	if errors.Is(err, image.ErrBusy) {
		b.log.Printf("waiting for another process to build %s ...", img.Name())
		lock, err = img.Lock(ctx)
	}
	return lock, err
}

// buildCommonIfNeeded builds the common image when it is missing or the rebuild level asks for it.
// It reports whether it built the image.
func (b *Builder) buildCommonIfNeeded(ctx context.Context) (bool, error) {
	exists, err := b.commonImage.Exists(ctx)
	if err != nil {
		return false, err
	}
	if !mustBuildCommon(exists, b.rebuildLevel) {
		return false, nil
	}
	b.log.Printf("building common image %s ...", b.commonImage.Name())
	return true, b.commonImage.Build(ctx, b.rebuildLevel >= RebuildCommon, b.rebuildLevel == RebuildBase)
}

// mustBuildCommon reports whether a start must build the common image.
// It must when the image is missing or level asks for it.
func mustBuildCommon(exists bool, level RebuildLevel) bool {
	return !exists || level >= RebuildCommon
}

// fetchVersionToInstall returns the latest tool version for a build.
// It returns "" when the fetch fails.
// A failed fetch logs a line about the default version.
func (b *Builder) fetchVersionToInstall(ctx context.Context) string {
	version, err := b.tool.FetchLatestVersion(ctx)
	if err != nil {
		b.log.Printf("cannot check the latest %s version, installing the default one", b.tool.Name())
		return ""
	}
	return version
}

// removeOldImages removes the old images. It logs a line when that fails.
func (b *Builder) removeOldImages(ctx context.Context) {
	if err := b.toolImage.PruneUntagged(ctx); err != nil {
		b.log.Print("cannot remove the old images")
	}
}
