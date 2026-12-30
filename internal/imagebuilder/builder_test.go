package imagebuilder

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sekogan/curb/internal/image"
	"github.com/sekogan/curb/internal/podman"
)

const (
	testCommonImage = "curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p"
	testToolImage   = "curb2-demo:uid-1000-node-lts-slim.wsbaampr7y5iau2p"
)

type fakeBuild struct {
	tag, version  string
	noCache, pull bool
}

type fakeImage struct {
	id     string
	labels map[string]string
}

type fakeEngine struct {
	mu        sync.Mutex
	images    map[string]fakeImage
	lastID    int
	builds    []fakeBuild
	prunes    int
	existsErr error
	pruneErr  error
	buildErr  error
	labelErr  error
}

// newFakeEngine returns an engine with current images. versions maps the image names to tool versions.
// A tool image without a common image has an empty curb2.common-id label.
func newFakeEngine(versions map[string]string) *fakeEngine {
	e := &fakeEngine{images: map[string]fakeImage{}}
	for _, name := range []string{testCommonImage, testToolImage} {
		if version, ok := versions[name]; ok {
			e.setImage(name, version)
		}
	}
	return e
}

func (e *fakeEngine) ImageExists(_ context.Context, name string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.existsErr != nil {
		return false, e.existsErr
	}
	_, ok := e.images[name]
	return ok, nil
}

func (e *fakeEngine) ReadImageLabel(_ context.Context, name, key string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.labelErr != nil {
		return "", e.labelErr
	}
	img, ok := e.images[name]
	if !ok {
		return "", errors.New("no image " + name)
	}
	return img.labels[key], nil
}

func (e *fakeEngine) ReadImageID(_ context.Context, name string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	img, ok := e.images[name]
	if !ok {
		return "", errors.New("no image " + name)
	}
	return img.id, nil
}

func (e *fakeEngine) BuildImage(_ context.Context, b podman.BuildOptions) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.buildErr != nil {
		return e.buildErr
	}
	version := ""
	for _, arg := range b.Args {
		if v, ok := strings.CutPrefix(arg, "TOOL_VERSION="); ok {
			version = v
		}
	}
	e.builds = append(e.builds, fakeBuild{tag: b.Tag, version: version, noCache: b.NoCache, pull: b.Pull})
	e.storeImage(b)
	return nil
}

// storeImage stores the image of b under a new ID. The caller must hold mu.
func (e *fakeEngine) storeImage(b podman.BuildOptions) {
	labels := map[string]string{}
	for _, label := range b.Labels {
		key, value, _ := strings.Cut(label, "=")
		labels[key] = value
	}
	e.lastID++
	e.images[b.Tag] = fakeImage{id: strconv.Itoa(e.lastID), labels: labels}
}

func (e *fakeEngine) PruneImages(_ context.Context, label string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if label != "curb2.managed=true" {
		return errors.New("unexpected label " + label)
	}
	e.prunes++
	return e.pruneErr
}

// otherProcess builds images on the engine without a record in builds.
type otherProcess struct{ *fakeEngine }

func (o otherProcess) BuildImage(_ context.Context, b podman.BuildOptions) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.storeImage(b)
	return nil
}

// setImage builds the image name as another process does. version is the version of a tool image.
func (e *fakeEngine) setImage(name, version string) {
	ctx := context.Background()
	common := image.NewCommonBaseImage(otherProcess{e}, "", "node:lts-slim", "dev", 1000, 1000)
	if name == common.Name() {
		_ = common.Build(ctx, false, false)
		return
	}
	commonID, _ := common.ReadID(ctx)
	_ = image.NewToolImage(common, "demo", latest.Dockerfile()).Build(ctx, version, commonID, false)
}

// setToolImageOnOldCommon builds the tool image as another process does on a replaced common image.
func (e *fakeEngine) setToolImageOnOldCommon(version string) {
	e.setImage(testToolImage, version)
	e.setLabel(testToolImage, "curb2.common-id", "old")
}

func (e *fakeEngine) removeImage(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.images, name)
}

// setLabel changes one label of the image name. An empty value stands for a missing label.
func (e *fakeEngine) setLabel(name, key, value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.images[name].labels[key] = value
}

func (e *fakeEngine) readLabel(name, key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.images[name].labels[key]
}

func (e *fakeEngine) buildsAndPrunes() ([]fakeBuild, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]fakeBuild(nil), e.builds...), e.prunes
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type fakeTool struct {
	latest string
	err    error
}

func (fakeTool) Name() string { return "demo" }

func (fakeTool) Dockerfile() string { return "FROM x" }

func (f fakeTool) FetchLatestVersion(context.Context) (string, error) { return f.latest, f.err }

var (
	errOffline = errors.New("offline")
	latest     = fakeTool{latest: "2.0.0"}
	offline    = fakeTool{err: errOffline}
)

func newDemoBuilder(t *testing.T, e *fakeEngine) (*Builder, *syncBuffer) {
	t.Helper()
	stderr := &syncBuffer{}
	b := New(Config{
		Engine:     e,
		LockDir:    t.TempDir(),
		BaseImage:  "node:lts-slim",
		User:       "dev",
		UID:        1000,
		GID:        1000,
		Tool:       latest,
		AutoUpdate: true,
		Log:        log.New(stderr, "", 0),
	})
	return b, stderr
}

func TestImageSteps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		images     map[string]string
		rebuild    RebuildLevel
		autoUpdate bool
		tool       Tool
		pruneErr   error
		wantPlan   Plan
		wantBuilds []fakeBuild
		wantPrunes int
		wantErr    error
		wantOut    []string
	}{
		{
			name:       "first build",
			images:     map[string]string{},
			autoUpdate: true,
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage}, {tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
			wantOut: []string{
				"building common image " + testCommonImage + "...",
				"building demo image " + testToolImage + "...",
			},
		},
		{
			name:       "first build with auto update off still fetches",
			images:     map[string]string{},
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage}, {tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
		},
		{
			name:       "first build with a failed fetch installs the default version",
			images:     map[string]string{},
			tool:       offline,
			wantPlan:   Plan{buildsCommon: true, buildsTool: true},
			wantBuilds: []fakeBuild{{tag: testCommonImage}, {tag: testToolImage}},
			wantPrunes: 1,
			wantOut:    []string{"cannot check the latest demo version, installing the default one"},
		},
		{
			name:       "missing common image forces the tool image",
			images:     map[string]string{testToolImage: "2.0.0"},
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, updatesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage}, {tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
		},
		{
			name:       "rebuild tool",
			images:     map[string]string{testCommonImage: "", testToolImage: "2.0.0"},
			rebuild:    RebuildTool,
			autoUpdate: true,
			wantPlan:   Plan{buildsTool: true, forcesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0", noCache: true}},
			wantPrunes: 1,
		},
		{
			name:       "rebuild tool builds a missing common image",
			images:     map[string]string{testToolImage: "2.0.0"},
			rebuild:    RebuildTool,
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, forcesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage}, {tag: testToolImage, version: "2.0.0", noCache: true}},
			wantPrunes: 1,
		},
		{
			name:       "rebuild curb",
			images:     map[string]string{testCommonImage: "", testToolImage: "2.0.0"},
			rebuild:    RebuildCommon,
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, forcesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage, noCache: true}, {tag: testToolImage, version: "2.0.0", noCache: true}},
			wantPrunes: 1,
		},
		{
			name:       "rebuild base",
			images:     map[string]string{testCommonImage: "", testToolImage: "2.0.0"},
			rebuild:    RebuildBase,
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, forcesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testCommonImage, noCache: true, pull: true}, {tag: testToolImage, version: "2.0.0", noCache: true}},
			wantPrunes: 1,
		},
		{
			name:       "fresh image",
			images:     map[string]string{testCommonImage: "", testToolImage: "2.0.0"},
			autoUpdate: true,
			wantPlan:   Plan{updatesTool: true, toolVersion: "2.0.0"},
			wantOut:    []string{"checking the latest demo version..."},
		},
		{
			name:       "stale image",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			wantPlan:   Plan{buildsTool: true, updatesTool: true, changesVersion: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
			wantOut:    []string{"building demo image " + testToolImage + "..."},
		},
		{
			name:       "image without a version label is stale",
			images:     map[string]string{testCommonImage: "", testToolImage: ""},
			autoUpdate: true,
			wantPlan:   Plan{buildsTool: true, updatesTool: true, changesVersion: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
		},
		{
			name:     "auto update off",
			images:   map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			tool:     offline,
			wantPlan: Plan{updatesTool: true},
		},
		{
			name:       "failed check",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			tool:       offline,
			wantPlan:   Plan{updatesTool: true},
			wantErr:    UpdateCheckError{errOffline},
			wantOut:    []string{"checking the latest demo version..."},
		},
		{
			name:       "failed prune goes on",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			pruneErr:   errors.New("busy"),
			wantPlan:   Plan{buildsTool: true, updatesTool: true, changesVersion: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
			wantOut:    []string{"removing the old images...", "cannot remove the old images"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(tt.images)
			e.pruneErr = tt.pruneErr
			b, stderr := newDemoBuilder(t, e)
			b.rebuildLevel = tt.rebuild
			b.autoUpdate = tt.autoUpdate
			if tt.tool != nil {
				b.tool = tt.tool
			}
			plan, err := planAndBuildImages(context.Background(), b)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error %v, want %v", err, tt.wantErr)
			}
			if plan != tt.wantPlan {
				t.Errorf("plan %+v, want %+v", plan, tt.wantPlan)
			}
			builds, prunes := e.buildsAndPrunes()
			if len(builds) != 0 || len(tt.wantBuilds) != 0 {
				if !reflect.DeepEqual(builds, tt.wantBuilds) {
					t.Errorf("builds %+v, want %+v", builds, tt.wantBuilds)
				}
			}
			if prunes != tt.wantPrunes {
				t.Errorf("prunes %d, want %d", prunes, tt.wantPrunes)
			}
			out := stderr.String()
			for _, line := range tt.wantOut {
				if !strings.Contains(out, line+"\n") {
					t.Errorf("output %q lacks %q", out, line)
				}
			}
			if lines := strings.Count(out, "\n"); len(tt.wantBuilds) == 0 && lines != len(tt.wantOut) {
				t.Errorf("output %q, want only %q", out, tt.wantOut)
			}
		})
	}
}

func TestFailedBuildSkipsPrune(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{testCommonImage: ""})
	buildErr := errors.New("build failed")
	e.buildErr = buildErr
	b, _ := newDemoBuilder(t, e)
	_, err := planAndBuildImages(context.Background(), b)
	if !errors.Is(err, buildErr) {
		t.Fatalf("error %v, want %v", err, buildErr)
	}
	if _, prunes := e.buildsAndPrunes(); prunes != 0 {
		t.Errorf("prunes %d, want 0", prunes)
	}
}

func TestErrorTypes(t *testing.T) {
	t.Parallel()
	failed := errors.New("failed")
	stale := map[string]string{testCommonImage: "", testToolImage: "1.0.0"}
	tests := []struct {
		name                 string
		images               map[string]string
		tool                 Tool
		existsErr            error
		labelErr             error
		buildErr             error
		build, check, update bool
	}{
		{name: "failed image read", images: stale, existsErr: failed},
		{name: "failed check", images: stale, tool: offline, check: true},
		{name: "failed label read", images: stale, labelErr: failed, update: true},
		{name: "failed update build", images: stale, buildErr: failed, build: true, update: true},
		{name: "failed first build", images: map[string]string{testCommonImage: ""}, buildErr: failed, build: true},
		{name: "failed common build", images: map[string]string{}, buildErr: failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(tt.images)
			e.existsErr = tt.existsErr
			e.labelErr = tt.labelErr
			e.buildErr = tt.buildErr
			b, _ := newDemoBuilder(t, e)
			if tt.tool != nil {
				b.tool = tt.tool
			}
			_, err := planAndBuildImages(context.Background(), b)
			if wantCause := cmp.Or(tt.existsErr, tt.labelErr, tt.buildErr, errOffline); !errors.Is(err, wantCause) {
				t.Fatalf("error %v, want %v", err, wantCause)
			}
			_, isBuild := errors.AsType[BuildError](err)
			_, isCheck := errors.AsType[UpdateCheckError](err)
			_, isUpdate := errors.AsType[UpdateError](err)
			got := []bool{isBuild, isCheck, isUpdate}
			if want := []bool{tt.build, tt.check, tt.update}; !reflect.DeepEqual(got, want) {
				t.Errorf("build, check and update error = %v, want %v", got, want)
			}
		})
	}
}

func TestErrorTextIsTheCause(t *testing.T) {
	t.Parallel()
	cause := errors.New("no space")
	for _, err := range []error{BuildError{cause}, UpdateCheckError{cause}, UpdateError{BuildError{cause}}} {
		if err.Error() != "no space" || !errors.Is(err, cause) {
			t.Errorf("%#v: text %q, want the text of its cause", err, err)
		}
	}
}

func TestBuildUnderLocksReleasesLocks(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{})
	b, _ := newDemoBuilder(t, e)
	if _, err := planAndBuildImages(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	for _, img := range []lockable{b.commonImage, b.toolImage} {
		lock, err := img.TryLock()
		if err != nil {
			t.Fatalf("lock of %s: %v", img.Name(), err)
		}
		lock.Unlock()
	}
}

func TestBuildUnderLocksWaitsForOtherBuild(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		images   map[string]string
		finished string
	}{
		{name: "missing image", images: map[string]string{testCommonImage: ""}, finished: ""},
		{name: "stale image", images: map[string]string{testCommonImage: "", testToolImage: "1.0.0"}, finished: "2.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(tt.images)
			b, stderr := newDemoBuilder(t, e)
			held, err := b.toolImage.TryLock()
			if err != nil {
				t.Fatal(err)
			}
			done := buildInBackground(context.Background(), b)
			waitForOutput(t, stderr, "waiting for another process to build "+testToolImage+"...\n")
			e.setImage(testToolImage, tt.finished)
			held.Unlock()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if builds, prunes := e.buildsAndPrunes(); len(builds) != 0 || prunes != 0 {
				t.Errorf("builds %+v and prunes %d, want none", builds, prunes)
			}
		})
	}
}

func TestBuildUnderLocksStillStaleAfterWait(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{testCommonImage: "", testToolImage: "1.0.0"})
	b, stderr := newDemoBuilder(t, e)
	held, err := b.toolImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	done := buildInBackground(context.Background(), b)
	waitForOutput(t, stderr, "waiting for another process")
	held.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	builds, _ := e.buildsAndPrunes()
	want := []fakeBuild{{tag: testToolImage, version: "2.0.0"}}
	if !reflect.DeepEqual(builds, want) {
		t.Errorf("builds %+v, want %+v", builds, want)
	}
}

func TestBuildUnderLocksLocksCommonFirst(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{})
	b, stderr := newDemoBuilder(t, e)
	held, err := b.commonImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	done := buildInBackground(context.Background(), b)
	waitForOutput(t, stderr, "waiting for another process to build "+testCommonImage+"...\n")
	toolLock, err := b.toolImage.TryLock()
	if err != nil {
		t.Fatalf("tool lock taken before the common lock: %v", err)
	}
	toolLock.Unlock()
	held.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLockWaitEndsWithContext(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{testCommonImage: ""})
	b, stderr := newDemoBuilder(t, e)
	held, err := b.toolImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := buildInBackground(ctx, b)
	waitForOutput(t, stderr, "waiting for another process")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want %v", err, context.Canceled)
	}
}

func TestBuildUnderLocksAfterOtherBuiltBoth(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{})
	b, stderr := newDemoBuilder(t, e)
	held, err := b.commonImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	done := buildInBackground(context.Background(), b)
	waitForOutput(t, stderr, "waiting for another process to build "+testCommonImage+"...\n")
	e.setImage(testCommonImage, "")
	e.setImage(testToolImage, "2.0.0")
	held.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if builds, prunes := e.buildsAndPrunes(); len(builds) != 0 || prunes != 0 {
		t.Errorf("builds %+v and prunes %d, want none", builds, prunes)
	}
}

const (
	building          = "building demo image " + testToolImage + "...\n"
	buildingCommon    = "building common image " + testCommonImage + "...\n"
	checking          = "checking the latest demo version...\n"
	removing          = "removing the old images...\n"
	oldDockerfileHash = "0123"
)

func TestStaleDockerfile(t *testing.T) {
	t.Parallel()
	const reinstalling = "cannot check the latest demo version, installing 1.0.0 again\n"
	toolBuild := func(version string) fakeBuild { return fakeBuild{tag: testToolImage, version: version} }
	commonBuild := fakeBuild{tag: testCommonImage}
	tests := []struct {
		name       string
		image      string
		key, value string
		installed  string
		autoUpdate bool
		rebuild    RebuildLevel
		tool       Tool
		wantBuilds []fakeBuild
		wantOut    string
	}{
		{name: "missing tool label", image: testToolImage, key: "curb2.dockerfile", installed: "1.0.0", tool: offline, wantBuilds: []fakeBuild{toolBuild("1.0.0")}, wantOut: building + removing},
		{name: "changed tool label", image: testToolImage, key: "curb2.dockerfile", value: oldDockerfileHash, installed: "1.0.0", tool: offline, wantBuilds: []fakeBuild{toolBuild("1.0.0")}, wantOut: building + removing},
		{name: "missing common label", image: testCommonImage, key: "curb2.dockerfile", installed: "1.0.0", tool: offline, wantBuilds: []fakeBuild{commonBuild, toolBuild("1.0.0")}, wantOut: buildingCommon + building + removing},
		{name: "changed common label", image: testCommonImage, key: "curb2.dockerfile", value: oldDockerfileHash, installed: "1.0.0", tool: offline, wantBuilds: []fakeBuild{commonBuild, toolBuild("1.0.0")}, wantOut: buildingCommon + building + removing},
		{name: "tool image on an old common image", image: testToolImage, key: "curb2.common-id", value: "old", installed: "1.0.0", tool: offline, wantBuilds: []fakeBuild{toolBuild("1.0.0")}, wantOut: building + removing},
		{name: "same version with auto update", image: testToolImage, key: "curb2.dockerfile", installed: "2.0.0", autoUpdate: true, tool: latest, wantBuilds: []fakeBuild{toolBuild("2.0.0")}, wantOut: checking + building + removing},
		{name: "new version with auto update", image: testToolImage, key: "curb2.dockerfile", installed: "1.0.0", autoUpdate: true, tool: latest, wantBuilds: []fakeBuild{toolBuild("2.0.0")}, wantOut: checking + building + removing},
		{name: "new version with auto update off", image: testToolImage, key: "curb2.dockerfile", installed: "1.0.0", tool: latest, wantBuilds: []fakeBuild{toolBuild("1.0.0")}, wantOut: building + removing},
		{name: "failed fetch", image: testToolImage, key: "curb2.dockerfile", installed: "1.0.0", autoUpdate: true, tool: offline, wantBuilds: []fakeBuild{toolBuild("1.0.0")}, wantOut: checking + reinstalling + building + removing},
		{name: "unknown installed version", image: testToolImage, key: "curb2.dockerfile", tool: latest, wantBuilds: []fakeBuild{toolBuild("2.0.0")}, wantOut: checking + building + removing},
		{name: "forced tool build with a stale common image", image: testCommonImage, key: "curb2.dockerfile", installed: "1.0.0", rebuild: RebuildTool, tool: latest, wantBuilds: []fakeBuild{commonBuild, {tag: testToolImage, version: "2.0.0", noCache: true}}, wantOut: checking + buildingCommon + building + removing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(map[string]string{testCommonImage: "", testToolImage: tt.installed})
			e.setLabel(tt.image, tt.key, tt.value)
			b, stderr := newDemoBuilder(t, e)
			b.autoUpdate = tt.autoUpdate
			b.rebuildLevel = tt.rebuild
			b.tool = tt.tool
			if _, err := planAndBuildImages(context.Background(), b); err != nil {
				t.Fatal(err)
			}
			checkBuilds(t, e, tt.wantBuilds)
			if got := stderr.String(); got != tt.wantOut {
				t.Errorf("output %q, want %q", got, tt.wantOut)
			}
			wantVersion := tt.wantBuilds[len(tt.wantBuilds)-1].version
			if got := e.readLabel(testToolImage, "curb2.version"); got != wantVersion {
				t.Errorf("version label %q, want %q", got, wantVersion)
			}
			b.autoUpdate = false
			b.rebuildLevel = NoRebuild
			if _, err := planAndBuildImages(context.Background(), b); err != nil {
				t.Fatal(err)
			}
			checkBuilds(t, e, tt.wantBuilds)
		})
	}
}

func TestFailedStaleRebuildIsAnUpdateErrorUntilItSucceeds(t *testing.T) {
	t.Parallel()
	for _, name := range []string{testCommonImage, testToolImage} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(map[string]string{testCommonImage: "", testToolImage: "1.0.0"})
			e.setLabel(name, "curb2.dockerfile", oldDockerfileHash)
			e.buildErr = errors.New("build failed")
			b, _ := newDemoBuilder(t, e)
			b.autoUpdate = false
			for range 2 {
				_, err := planAndBuildImages(context.Background(), b)
				if _, isUpdate := errors.AsType[UpdateError](err); !isUpdate || !errors.Is(err, e.buildErr) {
					t.Fatalf("error %v, want an UpdateError of %v", err, e.buildErr)
				}
			}
			if got := e.readLabel(testToolImage, "curb2.version"); got != "1.0.0" {
				t.Errorf("version label %q, want the old image", got)
			}
		})
	}
}

func TestStaleRebuildAfterWait(t *testing.T) {
	t.Parallel()
	toolBuild := []fakeBuild{{tag: testToolImage, version: "1.0.0"}}
	tests := []struct {
		name       string
		staleImage string
		finish     func(e *fakeEngine)
		wantBuilds []fakeBuild
	}{
		{"other built the tool image", testToolImage, func(e *fakeEngine) { e.setImage(testToolImage, "1.0.0") }, nil},
		{"other built a newer tool version", testToolImage, func(e *fakeEngine) { e.setImage(testToolImage, "2.0.0") }, nil},
		{"other built nothing", testToolImage, func(*fakeEngine) {}, toolBuild},
		{"other built both images", testCommonImage, func(e *fakeEngine) {
			e.setImage(testCommonImage, "")
			e.setImage(testToolImage, "1.0.0")
		}, nil},
		{"other built only the common image", testCommonImage, func(e *fakeEngine) { e.setImage(testCommonImage, "") }, toolBuild},
		{"other updated the tool on an old common image", testToolImage, func(e *fakeEngine) {
			e.setToolImageOnOldCommon("2.0.0")
		}, []fakeBuild{{tag: testToolImage, version: "2.0.0"}}},
		{"other removed the tool image", testToolImage, func(e *fakeEngine) { e.removeImage(testToolImage) }, toolBuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(map[string]string{testCommonImage: "", testToolImage: "1.0.0"})
			e.setLabel(tt.staleImage, "curb2.dockerfile", oldDockerfileHash)
			b, stderr := newDemoBuilder(t, e)
			b.autoUpdate = false
			waitForStaleBuild(t, e, b, stderr, tt.staleImage, tt.finish)
			checkBuilds(t, e, tt.wantBuilds)
		})
	}
}

func TestStaleRebuildOnNewCommonImageKeepsToolUpdateOfOtherProcess(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		tool       Tool
		autoUpdate bool
	}{
		{"auto update off", latest, false},
		{"failed fetch", offline, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(map[string]string{testCommonImage: "", testToolImage: "1.0.0"})
			e.setLabel(testCommonImage, "curb2.dockerfile", oldDockerfileHash)
			b, stderr := newDemoBuilder(t, e)
			b.tool = tt.tool
			b.autoUpdate = tt.autoUpdate
			waitForStaleBuild(t, e, b, stderr, testToolImage, func(e *fakeEngine) { e.setImage(testToolImage, "2.0.0") })
			checkBuilds(t, e, []fakeBuild{{tag: testCommonImage}, {tag: testToolImage, version: "2.0.0"}})
		})
	}
}

func TestFirstAndForcedBuildsKeepPlannedVersionAfterWait(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		images  map[string]string
		rebuild RebuildLevel
	}{
		{"first build", map[string]string{testCommonImage: ""}, NoRebuild},
		{"forced build", map[string]string{testCommonImage: "", testToolImage: "1.0.0"}, RebuildTool},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(tt.images)
			b, stderr := newDemoBuilder(t, e)
			b.rebuildLevel = tt.rebuild
			waitForStaleBuild(t, e, b, stderr, testToolImage, func(e *fakeEngine) { e.setToolImageOnOldCommon("1.0.0") })
			checkBuilds(t, e, []fakeBuild{{tag: testToolImage, version: "2.0.0", noCache: tt.rebuild == RebuildTool}})
		})
	}
}

func TestMissingCommonImageBuiltByOtherToolAfterWait(t *testing.T) {
	t.Parallel()
	e := newFakeEngine(map[string]string{testToolImage: "1.0.0"})
	b, stderr := newDemoBuilder(t, e)
	b.autoUpdate = false
	waitForStaleBuild(t, e, b, stderr, testCommonImage, func(e *fakeEngine) { e.setImage(testCommonImage, "") })
	checkBuilds(t, e, []fakeBuild{{tag: testToolImage, version: "1.0.0"}})
}

// waitForStaleBuild runs b while another process holds the lock of the image lockedImage.
// The other process calls finish before it releases the lock.
func waitForStaleBuild(t *testing.T, e *fakeEngine, b *Builder, stderr *syncBuffer, lockedImage string, finish func(*fakeEngine)) {
	t.Helper()
	locked := lockable(b.toolImage)
	if lockedImage == testCommonImage {
		locked = b.commonImage
	}
	held, err := locked.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	done := buildInBackground(context.Background(), b)
	waitForOutput(t, stderr, "waiting for another process to build "+lockedImage+"...\n")
	finish(e)
	held.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func checkBuilds(t *testing.T, e *fakeEngine, want []fakeBuild) {
	t.Helper()
	if builds, _ := e.buildsAndPrunes(); !slices.Equal(builds, want) {
		t.Errorf("builds %+v, want %+v", builds, want)
	}
}

func planAndBuildImages(ctx context.Context, b *Builder) (Plan, error) {
	plan, err := b.Plan(ctx)
	if err == nil {
		err = b.Build(ctx, plan)
	}
	return plan, err
}

func buildInBackground(ctx context.Context, b *Builder) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := planAndBuildImages(ctx, b)
		done <- err
	}()
	return done
}

func waitForOutput(t *testing.T, out *syncBuffer, text string) {
	t.Helper()
	if !waitUntil(func() bool { return strings.Contains(out.String(), text) }) {
		t.Fatalf("output %q lacks %q", out.String(), text)
	}
}

// waitUntil polls cond until it holds. It returns false when cond still fails after 5 seconds.
func waitUntil(cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
	return true
}

func TestNew(t *testing.T) {
	t.Parallel()
	lockDir := filepath.Join(t.TempDir(), "locks")
	logger := log.New(&bytes.Buffer{}, "", 0)
	b := New(Config{
		Engine:       newFakeEngine(map[string]string{}),
		LockDir:      lockDir,
		BaseImage:    "fedora:41",
		User:         "dev",
		UID:          1000,
		GID:          1001,
		Tool:         latest,
		RebuildLevel: RebuildCommon,
		AutoUpdate:   true,
		Log:          logger,
	})
	if got, want := b.commonImage.Name(), "curb2-common:uid-1000-fedora-41.2fnkrdqba4vmir5o"; got != want {
		t.Errorf("common image = %q, want %q", got, want)
	}
	if got, want := b.ToolImageName(), "curb2-demo:uid-1000-fedora-41.2fnkrdqba4vmir5o"; got != want {
		t.Errorf("tool image = %q, want %q", got, want)
	}
	if b.tool != latest || b.rebuildLevel != RebuildCommon || !b.autoUpdate || b.log != logger {
		t.Errorf("builder = %+v", b)
	}
	lock, err := b.commonImage.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	lock.Unlock()
	if matches, _ := filepath.Glob(filepath.Join(lockDir, "*.lock")); len(matches) != 1 {
		t.Errorf("lock files %q, want one in %s", matches, lockDir)
	}
}
