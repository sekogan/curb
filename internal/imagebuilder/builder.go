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
// updatesTool marks a tool image that exists and stays usable when the build fails.
// changesVersion marks an update from the installed tool version to toolVersion.
// toolVersion is the planned tool version. "" stands for the default version.
// Build may install another version when the plan keeps the installed one.
type Plan struct {
	buildsCommon   bool
	buildsTool     bool
	forcesTool     bool
	updatesTool    bool
	changesVersion bool
	toolVersion    string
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
// A failed version check of a current tool image returns an UpdateCheckError.
// A failed read of the labels returns an UpdateError when a usable tool image exists.
func (b *Builder) Plan(ctx context.Context) (Plan, error) {
	toolExists, err := b.toolImage.Exists(ctx)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{forcesTool: b.rebuildLevel >= RebuildTool}
	plan.updatesTool = toolExists && !plan.forcesTool
	plan.buildsCommon, err = b.mustBuildCommon(ctx)
	if err != nil {
		return plan, plan.markUpdateError(err)
	}
	if !plan.updatesTool {
		plan.buildsTool = true
		plan.toolVersion = b.fetchVersionToInstall(ctx)
		return plan, nil
	}
	if !plan.buildsCommon {
		current, err := b.toolImageIsCurrent(ctx)
		if err != nil {
			return plan, UpdateError{err}
		}
		if current {
			return b.planVersionUpdate(ctx, plan)
		}
	}
	return b.planReinstall(ctx, plan)
}

// planVersionUpdate completes plan for a current tool image.
// The tool image gets rebuilt only for a new tool version. It does nothing when the auto-update is off.
func (b *Builder) planVersionUpdate(ctx context.Context, plan Plan) (Plan, error) {
	if !b.autoUpdate {
		return plan, nil
	}
	latest, err := b.fetchLatestVersion(ctx)
	if err != nil {
		return plan, UpdateCheckError{err}
	}
	installed, err := b.toolImage.ReadVersion(ctx)
	if err != nil {
		return plan, UpdateError{err}
	}
	plan.toolVersion = latest
	plan.changesVersion = latest != installed
	plan.buildsTool = plan.changesVersion
	return plan, nil
}

// planReinstall completes plan for a stale tool image. The tool image always gets rebuilt.
func (b *Builder) planReinstall(ctx context.Context, plan Plan) (Plan, error) {
	installed, err := b.toolImage.ReadVersion(ctx)
	if err != nil {
		return plan, UpdateError{err}
	}
	plan.buildsTool = true
	plan.toolVersion = b.chooseVersionToReinstall(ctx, installed)
	plan.changesVersion = plan.toolVersion != installed
	return plan, nil
}

// markUpdateError wraps err in an UpdateError when plan updates a tool image that exists.
func (p Plan) markUpdateError(err error) error {
	if err != nil && p.updatesTool {
		return UpdateError{err}
	}
	return err
}

// Build builds the images as plan says. It does nothing when plan builds no tool image.
// It waits while another process holds the lock of an image.
// A failed build of the tool image returns a BuildError.
// Any error of an update comes back as an UpdateError.
func (b *Builder) Build(ctx context.Context, plan Plan) error {
	if !plan.buildsTool {
		return nil
	}
	return plan.markUpdateError(b.buildUnderLocks(ctx, plan))
}

// buildUnderLocks carries out plan under the image locks.
// It takes the lock of the lowest layer first and holds each lock until it returns.
// It skips a build that another process finished meanwhile.
// An update that keeps the tool version installs the version that the image holds under the lock.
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

	builtByOther, err := b.toolImageBuiltByOther(ctx, plan, builtCommon)
	if err != nil {
		return err
	}
	if builtByOther {
		return nil
	}

	version, err := b.chooseVersionToBuild(ctx, plan)
	if err != nil {
		return err
	}
	commonID, err := b.commonImage.ReadID(ctx)
	if err != nil {
		return err
	}
	b.log.Printf("building %s image %s...", b.tool.Name(), b.toolImage.Name())
	err = b.toolImage.Build(ctx, version, commonID, plan.forcesTool)
	if err != nil {
		return BuildError{err}
	}
	b.removeOldImages(ctx)
	return nil
}

// toolImageBuiltByOther reports whether another process already built the tool image as plan needs it.
// The caller must hold the lock of the tool image.
// It returns false when plan forces the tool build or builtCommon is true.
func (b *Builder) toolImageBuiltByOther(ctx context.Context, plan Plan, builtCommon bool) (bool, error) {
	if plan.forcesTool || builtCommon {
		return false, nil
	}
	exists, err := b.toolImage.Exists(ctx)
	if err != nil || !exists {
		return false, err
	}
	current, err := b.toolImageIsCurrent(ctx)
	if err != nil || !current || !plan.changesVersion {
		return current, err
	}
	installed, err := b.toolImage.ReadVersion(ctx)
	return installed == plan.toolVersion, err
}

// chooseVersionToBuild returns the tool version that the build of plan installs.
// A plan that keeps the installed version gets the version that the tool image holds now.
// Another process may have updated the tool image after Plan.
// A first build, a forced build and a missing tool image get the planned version.
// The caller must hold the lock of the tool image.
func (b *Builder) chooseVersionToBuild(ctx context.Context, plan Plan) (string, error) {
	if !plan.updatesTool || plan.changesVersion {
		return plan.toolVersion, nil
	}
	exists, err := b.toolImage.Exists(ctx)
	if err != nil || !exists {
		return plan.toolVersion, err
	}
	return b.toolImage.ReadVersion(ctx)
}

// toolImageIsCurrent reports whether the existing tool image was built from the current
// Dockerfile on the current common image. It does not check the tool version.
func (b *Builder) toolImageIsCurrent(ctx context.Context) (bool, error) {
	current, err := b.toolImage.HasCurrentDockerfile(ctx)
	if err != nil || !current {
		return false, err
	}
	commonID, err := b.commonImage.ReadID(ctx)
	if err != nil {
		return false, err
	}
	toolCommonID, err := b.toolImage.ReadCommonID(ctx)
	return err == nil && toolCommonID == commonID, err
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
		b.log.Printf("waiting for another process to build %s...", img.Name())
		lock, err = img.Lock(ctx)
	}
	return lock, err
}

// buildCommonIfNeeded builds the common image when it is missing or stale or the rebuild level asks for it.
// It reports whether it built the image.
func (b *Builder) buildCommonIfNeeded(ctx context.Context) (bool, error) {
	mustBuild, err := b.mustBuildCommon(ctx)
	if err != nil || !mustBuild {
		return false, err
	}
	b.log.Printf("building common image %s...", b.commonImage.Name())
	return true, b.commonImage.Build(ctx, b.rebuildLevel >= RebuildCommon, b.rebuildLevel == RebuildBase)
}

// mustBuildCommon reports whether a start must build the common image.
// It must when the image is missing, its Dockerfile changed or the rebuild level asks for it.
func (b *Builder) mustBuildCommon(ctx context.Context) (bool, error) {
	if b.rebuildLevel >= RebuildCommon {
		return true, nil
	}
	exists, err := b.commonImage.Exists(ctx)
	if err != nil || !exists {
		return err == nil, err
	}
	current, err := b.commonImage.HasCurrentDockerfile(ctx)
	return err == nil && !current, err
}

// chooseVersionToReinstall returns the tool version for the rebuild of a stale tool image.
// installed is the version in that image.
// It returns the latest version when the auto-update is on.
// It returns installed when the auto-update is off or the fetch fails.
// An unknown installed version is chosen as for a first build.
func (b *Builder) chooseVersionToReinstall(ctx context.Context, installed string) string {
	if installed == "" {
		return b.fetchVersionToInstall(ctx)
	}
	if !b.autoUpdate {
		return installed
	}
	latest, err := b.fetchLatestVersion(ctx)
	if err != nil {
		b.log.Printf("cannot check the latest %s version, installing %s again", b.tool.Name(), installed)
		return installed
	}
	return latest
}

// fetchVersionToInstall returns the latest tool version for a build.
// It returns "" when the fetch fails.
// A failed fetch logs a line about the default version.
func (b *Builder) fetchVersionToInstall(ctx context.Context) string {
	version, err := b.fetchLatestVersion(ctx)
	if err != nil {
		b.log.Printf("cannot check the latest %s version, installing the default one", b.tool.Name())
		return ""
	}
	return version
}

// fetchLatestVersion returns the latest tool version. It logs a line before the fetch.
func (b *Builder) fetchLatestVersion(ctx context.Context) (string, error) {
	b.log.Printf("checking the latest %s version...", b.tool.Name())
	return b.tool.FetchLatestVersion(ctx)
}

// removeOldImages removes the old images. It logs a line before the removal and another one when it fails.
func (b *Builder) removeOldImages(ctx context.Context) {
	b.log.Print("removing the old images...")
	if err := b.toolImage.PruneUntagged(ctx); err != nil {
		b.log.Print("cannot remove the old images")
	}
}
