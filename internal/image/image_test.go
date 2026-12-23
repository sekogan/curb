package image

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/podman"
)

type fakeEngine struct {
	images map[string]map[string]string
	builds []podman.BuildOptions
	pruned []string
	err    error
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{images: map[string]map[string]string{}}
}

func (f *fakeEngine) ImageExists(_ context.Context, name string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	_, ok := f.images[name]
	return ok, nil
}

func (f *fakeEngine) ReadImageLabel(_ context.Context, name, key string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	labels, ok := f.images[name]
	if !ok {
		return "", errors.New("no such image " + name)
	}
	return labels[key], nil
}

func (f *fakeEngine) ReadImageID(_ context.Context, name string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return "id of " + name, nil
}

func (f *fakeEngine) BuildImage(_ context.Context, b podman.BuildOptions) error {
	f.builds = append(f.builds, b)
	if f.err != nil {
		return f.err
	}
	labels := map[string]string{}
	for _, label := range b.Labels {
		key, value, _ := strings.Cut(label, "=")
		labels[key] = value
	}
	f.images[b.Tag] = labels
	return nil
}

func (f *fakeEngine) PruneImages(_ context.Context, label string) error {
	f.pruned = append(f.pruned, label)
	return f.err
}

// newTestImages returns a common image and the tool image x on engine e.
func newTestImages(e *fakeEngine, lockDir string) (CommonBaseImage, ToolImage) {
	c := NewCommonBaseImage(e, lockDir, "node:lts-slim", "alice", 1000, 1000)
	return c, NewToolImage(c, "x", "FROM scratch\n")
}

func TestSlug(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"node:lts-slim", "node-lts-slim"},
		{"myrepo/dev:1.0", "myrepo-dev-1-0"},
		{"registry.example.com:5000/a/b:tag", "registry-example-com-5000-a-b-tag"},
		{"--node::lts--", "node-lts"},
		{"@#node$%", "node"},
		{"/ubuntu/", "ubuntu"},
		{"Fedora40", "Fedora40"},
		{"a__b..c", "a-b-c"},
		{"ünï", "n"},
		{"", ""},
		{":::", ""},
	}
	for _, tt := range tests {
		if got := slug(tt.in); got != tt.want {
			t.Errorf("slug(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestExists(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	c, _ := newTestImages(e, t.TempDir())
	ctx := context.Background()
	if ok, err := c.Exists(ctx); err != nil || ok {
		t.Fatalf("Exists = %v, %v before build, want false, nil", ok, err)
	}
	e.images[c.Name()] = map[string]string{}
	if ok, err := c.Exists(ctx); err != nil || !ok {
		t.Fatalf("Exists = %v, %v after build, want true, nil", ok, err)
	}
}

func TestExistsError(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	e.err = errors.New("podman failed")
	c, _ := newTestImages(e, t.TempDir())
	if _, err := c.Exists(context.Background()); !errors.Is(err, e.err) {
		t.Fatalf("Exists error = %v, want %v", err, e.err)
	}
}

func TestPruneUntagged(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	c, _ := newTestImages(e, t.TempDir())
	if err := c.PruneUntagged(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.pruned) != 1 || e.pruned[0] != "curb2.managed=true" {
		t.Fatalf("pruned labels = %q, want [curb2.managed=true]", e.pruned)
	}
}

func TestPruneUntaggedError(t *testing.T) {
	t.Parallel()
	e := newFakeEngine()
	e.err = errors.New("podman failed")
	c, _ := newTestImages(e, t.TempDir())
	if err := c.PruneUntagged(context.Background()); !errors.Is(err, e.err) {
		t.Fatalf("PruneUntagged error = %v, want %v", err, e.err)
	}
}
