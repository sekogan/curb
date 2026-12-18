package image

import (
	"context"
	"errors"
	"reflect"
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
		{"node:lts-slim", 1000, "curb2-common:uid-1000-node-lts-slim", "curb2-x:uid-1000-node-lts-slim"},
		{"myrepo/dev:1.0", 501, "curb2-common:uid-501-myrepo-dev-1-0", "curb2-x:uid-501-myrepo-dev-1-0"},
		{"_fedora:40_", 0, "curb2-common:uid-0-fedora-40", "curb2-x:uid-0-fedora-40"},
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

func TestCommonBuild(t *testing.T) {
	t.Parallel()
	for _, flags := range []struct{ noCache, pull bool }{{false, false}, {true, false}, {true, true}} {
		e := newFakeEngine()
		c := NewCommonBaseImage(e, "/locks", "node:lts-slim", "alice", 1000, 1001)
		if err := c.Build(context.Background(), flags.noCache, flags.pull); err != nil {
			t.Fatal(err)
		}
		want := []podman.BuildOptions{{
			Tag:        "curb2-common:uid-1000-node-lts-slim",
			Dockerfile: commonDockerfile,
			Args: []string{
				"BASE_IMAGE=node:lts-slim",
				"USER_UID=1000",
				"USER_GID=1001",
				"USER_NAME=alice",
			},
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
		if err := ti.Build(context.Background(), tt.version, tt.noCache); err != nil {
			t.Fatal(err)
		}
		want := []podman.BuildOptions{{
			Tag:        "curb2-x:uid-1000-node-lts-slim",
			Dockerfile: "FROM scratch\n",
			Args: []string{
				"COMMON_IMAGE=curb2-common:uid-1000-node-lts-slim",
				"USER_NAME=alice",
				"TOOL_VERSION=" + tt.version,
			},
			Labels:  []string{"curb2.version=" + tt.version},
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
	if err := ti.Build(context.Background(), "1.0", false); !errors.Is(err, e.err) {
		t.Errorf("tool Build error = %v, want %v", err, e.err)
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
