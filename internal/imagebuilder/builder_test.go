package imagebuilder

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sekogan/curb/internal/podman"
)

const (
	testCommonImage = "curb2-common:uid-1000-node-lts-slim"
	testToolImage   = "curb2-demo:uid-1000-node-lts-slim"
)

type fakeBuild struct {
	tag, version  string
	noCache, pull bool
}

type fakeEngine struct {
	mu        sync.Mutex
	images    map[string]string
	builds    []fakeBuild
	prunes    int
	existsErr error
	pruneErr  error
	buildErr  error
	labelErr  error
}

func newFakeEngine(images map[string]string) *fakeEngine {
	return &fakeEngine{images: images}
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
	if key != "curb2.version" {
		return "", errors.New("unexpected label " + key)
	}
	version, ok := e.images[name]
	if !ok {
		return "", errors.New("no image " + name)
	}
	return version, nil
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
	e.images[b.Tag] = version
	return nil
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

func (e *fakeEngine) setImage(name, version string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.images[name] = version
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
				"building common image " + testCommonImage + " ...",
				"building demo image " + testToolImage + " ...",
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
			wantPlan:   Plan{buildsCommon: true, buildsTool: true, toolVersion: "2.0.0"},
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
		},
		{
			name:       "stale image",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			wantPlan:   Plan{buildsTool: true, updatesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
			wantOut:    []string{"building demo image " + testToolImage + " ..."},
		},
		{
			name:       "image without a version label is stale",
			images:     map[string]string{testCommonImage: "", testToolImage: ""},
			autoUpdate: true,
			wantPlan:   Plan{buildsTool: true, updatesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
		},
		{
			name:     "auto update off",
			images:   map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			tool:     offline,
			wantPlan: Plan{},
		},
		{
			name:       "failed check",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			tool:       offline,
			wantPlan:   Plan{updatesTool: true},
			wantErr:    UpdateCheckError{errOffline},
		},
		{
			name:       "failed prune goes on",
			images:     map[string]string{testCommonImage: "", testToolImage: "1.0.0"},
			autoUpdate: true,
			pruneErr:   errors.New("busy"),
			wantPlan:   Plan{buildsTool: true, updatesTool: true, toolVersion: "2.0.0"},
			wantBuilds: []fakeBuild{{tag: testToolImage, version: "2.0.0"}},
			wantPrunes: 1,
			wantOut:    []string{"cannot remove the old images"},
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
			if len(tt.wantBuilds) == 0 && out != "" {
				t.Errorf("output %q, want none", out)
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
			waitForOutput(t, stderr, "waiting for another process to build "+testToolImage+" ...\n")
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
	waitForOutput(t, stderr, "waiting for another process to build "+testCommonImage+" ...\n")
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
	waitForOutput(t, stderr, "waiting for another process to build "+testCommonImage+" ...\n")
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
	if got, want := b.commonImage.Name(), "curb2-common:uid-1000-fedora-41"; got != want {
		t.Errorf("common image = %q, want %q", got, want)
	}
	if got, want := b.ToolImageName(), "curb2-demo:uid-1000-fedora-41"; got != want {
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
