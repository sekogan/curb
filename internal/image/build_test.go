package image

import (
	"context"
	"errors"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/podman"
)

func TestImageNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		base      string
		uid       int
		common    string
		toolImage string
	}{
		{"node:lts-slim", 1000, "curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p", "curb2-x:uid-1000-node-lts-slim.wsbaampr7y5iau2p"},
		{"myrepo/dev:1.0", 501, "curb2-common:uid-501-myrepo-dev-1-0.3eozsztsy34snsyq", "curb2-x:uid-501-myrepo-dev-1-0.3eozsztsy34snsyq"},
		{"_fedora:40_", 0, "curb2-common:uid-0-fedora-40.nxzqq6eycssppg4h", "curb2-x:uid-0-fedora-40.nxzqq6eycssppg4h"},
	}
	for _, tt := range tests {
		c := NewCommonBaseImage(newFakeEngine(), "/locks", tt.base, "alice", tt.uid, 100)
		if got := c.Name(); got != tt.common {
			t.Errorf("common name of %q = %q, want %q", tt.base, got, tt.common)
		}
		ti := NewToolImage(c, "x", "FROM scratch\n")
		if got := ti.Name(); got != tt.toolImage {
			t.Errorf("tool name of %q = %q, want %q", tt.base, got, tt.toolImage)
		}
	}
}

func TestEachBaseGetsItsOwnImagesAndLocks(t *testing.T) {
	t.Parallel()
	longBase := "registry.example.com/" + strings.Repeat("a", 200)
	groups := [][]string{
		{"ghcr.io/myorg/dev:latest", "ghcr.io/myorg-dev/latest", "ghcr.io-myorg.dev/latest", "ghcr.io/myorg-dev:latest"},
		{longBase + "b", longBase + "c"},
		{"", ":", "::"},
	}
	for _, bases := range groups {
		baseOf := map[string]string{}
		lockDir := t.TempDir()
		for _, base := range bases {
			c := NewCommonBaseImage(newFakeEngine(), lockDir, base, "alice", 1000, 1000)
			for _, i := range []image{c.image, NewToolImage(c, "x", "").image} {
				lockFile, err := i.openLockFile()
				if err != nil {
					t.Fatal(err)
				}
				lockFile.Close()
				for _, name := range []string{i.Name(), lockFile.Name()} {
					if other, ok := baseOf[name]; ok {
						t.Errorf("%q and %q share the name %s", base, other, name)
					}
					baseOf[name] = base
				}
			}
		}
	}
}

func TestTagIsValidForEveryBase(t *testing.T) {
	t.Parallel()
	validTag := regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	bases := []string{
		"", ":::", "ünï", "node:lts-slim",
		strings.Repeat("a", 59) + "/b",
		strings.Repeat("a", 5000),
		strings.Repeat("a/", 5000),
		"registry.example.com:5000/" + strings.Repeat("team/", 40) + "dev@sha256:" + strings.Repeat("0123456789abcdef", 4),
	}
	for _, base := range bases {
		if tag := imageTag(math.MaxUint32, base); !validTag.MatchString(tag) {
			t.Errorf("tag of %.80q = %q, want a valid tag of at most 128 characters", base, tag)
		}
	}
}

func TestTagHoldsOneDotForEveryBase(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"", "node:lts-slim", "a.b.c/d:1.2.3"} {
		if tag := imageTag(1000, base); strings.Count(tag, ".") != 1 {
			t.Errorf("tag of %q = %q, want one dot", base, tag)
		}
	}
}

func TestCommonBuild(t *testing.T) {
	t.Parallel()
	for _, flags := range []struct{ noCache, pull bool }{{false, false}, {true, false}, {true, true}} {
		e := newFakeEngine()
		c := NewCommonBaseImage(e, "/locks", "node:lts-slim", "alice", 1000, 1001)
		if err := c.Build(context.Background(), flags.noCache, flags.pull); err != nil {
			t.Fatal(err)
		}
		want := []podman.BuildOptions{{
			Tag:        "curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p",
			Dockerfile: commonDockerfile,
			Args: []string{
				"BASE_IMAGE=node:lts-slim",
				"USER_UID=1000",
				"USER_GID=1001",
				"USER_NAME=alice",
			},
			Labels:  []string{"curb2.dockerfile=" + dockerfileHash(commonDockerfile)},
			NoCache: flags.noCache,
			Pull:    flags.pull,
		}}
		if !reflect.DeepEqual(e.builds, want) {
			t.Errorf("builds = %+v, want %+v", e.builds, want)
		}
		if ok, _ := c.Exists(context.Background()); !ok {
			t.Error("common image does not exist after the build")
		}
	}
}

func TestToolBuild(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		version string
		noCache bool
	}{{"1.2.3", false}, {"", true}} {
		e := newFakeEngine()
		_, ti := newTestImages(e, "/locks")
		if err := ti.Build(context.Background(), tt.version, "c1", tt.noCache); err != nil {
			t.Fatal(err)
		}
		want := []podman.BuildOptions{{
			Tag:        "curb2-x:uid-1000-node-lts-slim.wsbaampr7y5iau2p",
			Dockerfile: "FROM scratch\n",
			Args: []string{
				"COMMON_IMAGE=curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p",
				"USER_NAME=alice",
				"TOOL_VERSION=" + tt.version,
			},
			Labels: []string{
				"curb2.version=" + tt.version,
				"curb2.dockerfile=bb57c7da220a8753d7bdabac0d3afdb6efa742e4c736c5bc93ab40dfd5e23b9b",
				"curb2.common-id=c1",
			},
			NoCache: tt.noCache,
		}}
		if !reflect.DeepEqual(e.builds, want) {
			t.Errorf("builds = %+v, want %+v", e.builds, want)
		}
	}
}

func TestBuildError(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	e.err = errors.New("build failed")
	c, ti := newTestImages(e, "/locks")
	if err := c.Build(context.Background(), false, false); !errors.Is(err, e.err) {
		t.Errorf("common Build error = %v, want %v", err, e.err)
	}
	if err := ti.Build(context.Background(), "1.0", "c1", false); !errors.Is(err, e.err) {
		t.Errorf("tool Build error = %v, want %v", err, e.err)
	}
}

func TestHasCurrentDockerfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newFakeEngine()
	c, ti := newTestImages(e, "/locks")
	if err := errors.Join(c.Build(ctx, false, false), ti.Build(ctx, "1.0", "c1", false)); err != nil {
		t.Fatal(err)
	}
	changed := NewToolImage(c, "x", "FROM scratch\n\n")
	unlabelled := NewToolImage(c, "y", "FROM scratch\n")
	e.images[unlabelled.Name()] = map[string]string{}
	tests := []struct {
		name string
		img  image
		want bool
	}{
		{"common image", c.image, true},
		{"tool image", ti.image, true},
		{"changed Dockerfile", changed.image, false},
		{"missing label", unlabelled.image, false},
	}
	for _, tt := range tests {
		if got, err := tt.img.HasCurrentDockerfile(ctx); err != nil || got != tt.want {
			t.Errorf("%s: HasCurrentDockerfile = %v, %v, want %v, nil", tt.name, got, err, tt.want)
		}
	}
	e.err = errors.New("podman failed")
	if got, err := c.HasCurrentDockerfile(ctx); got || !errors.Is(err, e.err) {
		t.Errorf("HasCurrentDockerfile = %v, %v, want false, %v", got, err, e.err)
	}
}

func TestReadCommonID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c, ti := newTestImages(newFakeEngine(), "/locks")
	id, err := c.ReadID(ctx)
	if err != nil || id == "" {
		t.Fatalf("ReadID = %q, %v, want an ID", id, err)
	}
	if err := ti.Build(ctx, "1.0", id, false); err != nil {
		t.Fatal(err)
	}
	if got, err := ti.ReadCommonID(ctx); err != nil || got != id {
		t.Errorf("ReadCommonID = %q, %v, want %q, nil", got, err, id)
	}
}

func TestReadVersion(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	_, ti := newTestImages(e, "/locks")
	e.images[ti.Name()] = map[string]string{"curb2.version": "2.0.1", "curb2.managed": "true"}
	got, err := ti.ReadVersion(context.Background())
	if err != nil || got != "2.0.1" {
		t.Fatalf("ReadVersion = %q, %v, want 2.0.1, nil", got, err)
	}
	e.images[ti.Name()] = map[string]string{"curb2.version": ""}
	got, err = ti.ReadVersion(context.Background())
	if err != nil || got != "" {
		t.Fatalf("ReadVersion = %q, %v, want empty, nil", got, err)
	}
}

func TestReadVersionError(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	_, ti := newTestImages(e, "/locks")
	if _, err := ti.ReadVersion(context.Background()); err == nil {
		t.Fatal("ReadVersion of a missing image succeeded")
	}
}

func TestCommonDockerfile(t *testing.T) {
	t.Parallel()
	for _, want := range []string{
		"ARG BASE_IMAGE=", "FROM ${BASE_IMAGE}", "LABEL curb2.managed=true",
		"ARG USER_UID=", "ARG USER_GID=", "ARG USER_NAME=", "USER ${USER_NAME}",
		"Unsupported base image: neither dnf nor apt-get found",
	} {
		if !strings.Contains(commonDockerfile, want) {
			t.Errorf("Dockerfile.common lacks %q", want)
		}
	}
	if strings.Contains(commonDockerfile, "PATH") {
		t.Error("Dockerfile.common sets PATH")
	}
}
