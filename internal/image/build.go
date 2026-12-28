package image

import (
	"context"
	_ "embed"
	"strconv"

	"github.com/sekogan/curb/internal/podman"
)

//go:embed Dockerfile.common
var commonDockerfile string

// CommonBaseImage is the base image plus the packages and the host user.
type CommonBaseImage struct {
	image
	base     string
	user     string
	uid, gid int
}

// NewCommonBaseImage returns the common image of a base image and a host user.
// Its name is curb2-common:uid-UID-SLUG.HASH. SLUG is the base with each run of
// characters outside a-z A-Z 0-9 replaced by one "-". A "-" at either end is
// removed. Then SLUG is cut to 60 characters. So a cut SLUG can end with "-".
// SLUG only helps a reader.
// HASH is the first 80 bits of the SHA-256 of the full base in lowercase base32. It identifies the base.
// For example uid 1000 and node:lts-slim give
// curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p.
func NewCommonBaseImage(e Engine, lockDir, base, user string, uid, gid int) CommonBaseImage {
	return CommonBaseImage{
		image: image{
			engine:     e,
			name:       "curb2-common:" + imageTag(uid, base),
			lockDir:    lockDir,
			dockerfile: commonDockerfile,
		},
		base: base,
		user: user,
		uid:  uid,
		gid:  gid,
	}
}

// ReadID reads the ID of the common image. A changed image has a new ID.
func (c CommonBaseImage) ReadID(ctx context.Context) (string, error) {
	return c.engine.ReadImageID(ctx, c.name)
}

// Build builds the common image with the hash of its Dockerfile as the label curb2.dockerfile.
// noCache rebuilds every step. pull pulls base again. The caller must hold the lock of this image.
func (c CommonBaseImage) Build(ctx context.Context, noCache, pull bool) error {
	return c.engine.BuildImage(ctx, podman.BuildOptions{
		Tag:        c.name,
		Dockerfile: c.dockerfile,
		Args: []string{
			"BASE_IMAGE=" + c.base,
			"USER_UID=" + strconv.Itoa(c.uid),
			"USER_GID=" + strconv.Itoa(c.gid),
			"USER_NAME=" + c.user,
		},
		Labels:  []string{dockerfileLabel + "=" + dockerfileHash(c.dockerfile)},
		NoCache: noCache,
		Pull:    pull,
	})
}

// ToolImage is one tool installed on top of a common image.
type ToolImage struct {
	image
	common string
	user   string
}

// NewToolImage returns the image of the named tool with dockerfile on common.
// Its name is curb2-TOOL:uid-UID-SLUG.HASH with the tag of common.
// For example tool x gives
// curb2-x:uid-1000-node-lts-slim.wsbaampr7y5iau2p.
//
// A tool Dockerfile gets three build arguments. They are COMMON_IMAGE and
// USER_NAME and TOOL_VERSION. These are curb names, not tool names. The
// Dockerfile sets its own ENTRYPOINT.
func NewToolImage(common CommonBaseImage, tool, dockerfile string) ToolImage {
	return ToolImage{
		image: image{
			engine:     common.engine,
			name:       "curb2-" + tool + ":" + imageTag(common.uid, common.base),
			lockDir:    common.lockDir,
			dockerfile: dockerfile,
		},
		common: common.name,
		user:   common.user,
	}
}

// ReadVersion reads the curb2.version label of the image. It is "" when the label is empty.
func (t ToolImage) ReadVersion(ctx context.Context) (string, error) {
	return t.engine.ReadImageLabel(ctx, t.name, versionLabel)
}

// ReadCommonID reads the curb2.common-id label of the image.
// It is the ID of the common image below it. It is "" when the image has no such label.
func (t ToolImage) ReadCommonID(ctx context.Context) (string, error) {
	return t.engine.ReadImageLabel(ctx, t.name, commonIDLabel)
}

// Build builds the tool image with version as TOOL_VERSION and as the label curb2.version.
// commonID is the ID of the current common image. It becomes the label curb2.common-id.
// The label curb2.dockerfile gets the hash of the Dockerfile.
// noCache rebuilds every step.
// An empty version installs the default version of the tool. The caller must hold the lock of this image.
func (t ToolImage) Build(ctx context.Context, version, commonID string, noCache bool) error {
	return t.engine.BuildImage(ctx, podman.BuildOptions{
		Tag:        t.name,
		Dockerfile: t.dockerfile,
		Args: []string{
			"COMMON_IMAGE=" + t.common,
			"USER_NAME=" + t.user,
			"TOOL_VERSION=" + version,
		},
		Labels: []string{
			versionLabel + "=" + version,
			dockerfileLabel + "=" + dockerfileHash(t.dockerfile),
			commonIDLabel + "=" + commonID,
		},
		NoCache: noCache,
	})
}
