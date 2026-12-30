package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sekogan/curb/internal/imagebuilder"
	"github.com/sekogan/curb/internal/podman"
	"github.com/sekogan/curb/internal/tool"
)

const (
	testCommonImage = "curb2-common:uid-1000-node-lts-slim.wsbaampr7y5iau2p"
	testToolImage   = "curb2-demo:uid-1000-node-lts-slim.wsbaampr7y5iau2p"
)

type fakeEngine struct {
	mu       sync.Mutex
	images   map[string]map[string]string
	buildErr error
	labelErr error
}

// newFakeEngine returns an engine with current images.
// The tool image has the version 1.0.0. The engine keeps only the images in names.
func newFakeEngine(t *testing.T, names ...string) *fakeEngine {
	t.Helper()
	e := &fakeEngine{images: map[string]map[string]string{}}
	if err := planAndBuildImages(context.Background(), imagebuilder.New(demoConfig(t, e, "1.0.0", nil, newLogger(io.Discard)))); err != nil {
		t.Fatal(err)
	}
	maps.DeleteFunc(e.images, func(name string, _ map[string]string) bool { return !slices.Contains(names, name) })
	return e
}

func (e *fakeEngine) ImageExists(_ context.Context, name string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.images[name]
	return ok, nil
}

func (e *fakeEngine) ReadImageLabel(_ context.Context, name, key string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.labelErr != nil {
		return "", e.labelErr
	}
	labels, ok := e.images[name]
	if !ok {
		return "", errors.New("no image " + name)
	}
	return labels[key], nil
}

func (e *fakeEngine) ReadImageID(_ context.Context, name string) (string, error) {
	return "id of " + name, nil
}

func (e *fakeEngine) BuildImage(_ context.Context, b podman.BuildOptions) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.buildErr != nil {
		return e.buildErr
	}
	labels := map[string]string{}
	for _, label := range b.Labels {
		key, value, _ := strings.Cut(label, "=")
		labels[key] = value
	}
	e.images[b.Tag] = labels
	return nil
}

func (e *fakeEngine) PruneImages(context.Context, string) error {
	return nil
}

// fetchedTool is a tool whose latest version fetch returns latest and err.
type fetchedTool struct {
	tool.Tool
	latest string
	err    error
}

func (f fetchedTool) FetchLatestVersion(context.Context) (string, error) {
	return f.latest, f.err
}

var errOffline = errors.New("offline")

func newDemoBuilder(t *testing.T, e *fakeEngine, fetchErr error) (*app, *imagebuilder.Builder, *syncBuffer) {
	t.Helper()
	a := newTestApp(t, "", nil)
	return a, imagebuilder.New(demoConfig(t, e, "2.0.0", fetchErr, a.log)), a.stderr.(*syncBuffer)
}

func demoConfig(t *testing.T, e *fakeEngine, latest string, fetchErr error, logger *log.Logger) imagebuilder.Config {
	t.Helper()
	return imagebuilder.Config{
		Engine:       e,
		LockDir:      t.TempDir(),
		BaseImage:    "node:lts-slim",
		User:         "dev",
		UID:          1000,
		GID:          1000,
		Tool:         fetchedTool{Tool: demoTool(t, "http://127.0.0.1/"), latest: latest, err: fetchErr},
		RebuildLevel: imagebuilder.NoRebuild,
		AutoUpdate:   true,
		Log:          logger,
	}
}

func planAndBuildImages(ctx context.Context, b *imagebuilder.Builder) error {
	plan, err := b.Plan(ctx)
	if err == nil {
		err = b.Build(ctx, plan)
	}
	return err
}

func endImageSteps(t *testing.T, a *app, err error, b *imagebuilder.Builder, noRun bool) (code int, stops bool) {
	t.Helper()
	err = a.handleImageBuildError(err, "demo", b.ToolImageName(), noRun)
	if err == nil {
		return 0, false
	}
	a.printError(err)
	return exitCode(err), true
}

func TestHandleImageBuildError(t *testing.T) {
	t.Parallel()
	podmanFailed := fmt.Errorf("podman build of %s: %w", testToolImage, newExitError(t, 3))
	buildFailed := imagebuilder.BuildError{Err: podmanFailed}
	updateFailed := imagebuilder.UpdateError{Err: buildFailed}
	contextFailed := imagebuilder.UpdateError{Err: imagebuilder.BuildError{Err: errors.New("cannot create the build context: no space")}}
	labelFailed := imagebuilder.UpdateError{Err: fmt.Errorf("podman image inspect: %w: no such image", newExitError(t, 125))}
	lockFailed := imagebuilder.UpdateError{Err: errors.New("cannot lock")}
	checkFailed := imagebuilder.UpdateCheckError{Err: errors.New("HTTP 404")}
	interrupted := fmt.Errorf("%w: %w", errInterrupted, buildFailed)
	updateInterrupted := fmt.Errorf("%w: %w", errInterrupted, updateFailed)
	checkInterrupted := fmt.Errorf("%w: %w", errInterrupted, checkFailed)
	failedLine := "curb: update of " + testToolImage + " failed"
	interruptedLine := "curb: update of " + testToolImage + " interrupted"
	oldImage := ", starting the old image\n"
	tests := []struct {
		name       string
		err        error
		noRun      bool
		code       int
		stops      bool
		stderr     string
		enterWaits int
	}{
		{"success", nil, false, 0, false, "", 0},
		{"success no-run", nil, true, 0, false, "", 0},
		{"failed check", checkFailed, false, 0, false, "curb: HTTP 404\ncurb: cannot check for a demo update, starting the current image\n", 1},
		{"failed check no-run", checkFailed, true, 1, true, "curb: HTTP 404\ncurb: cannot check for a demo update\n", 0},
		{"failed update build", updateFailed, false, 0, false, failedLine + oldImage, 1},
		{"failed update build no-run", updateFailed, true, 1, true, failedLine + "\n", 0},
		{"failed update build context", contextFailed, false, 0, false, "curb: cannot create the build context: no space\n" + failedLine + oldImage, 1},
		{"failed update label read", labelFailed, false, 0, false, "curb: podman image inspect: exit status 125: no such image\n" + failedLine + oldImage, 1},
		{"failed update lock", lockFailed, false, 0, false, "curb: cannot lock\n" + failedLine + oldImage, 1},
		{"failed update lock no-run", lockFailed, true, 1, true, "curb: cannot lock\n" + failedLine + "\n", 0},
		{"interrupted update", updateInterrupted, false, 0, false, interruptedLine + oldImage, 0},
		{"interrupted update no-run", updateInterrupted, true, 1, true, interruptedLine + "\n", 0},
		{"interrupted check", checkInterrupted, false, 0, false, interruptedLine + oldImage, 0},
		{"failed build", buildFailed, false, 3, true, "curb: podman build of " + testToolImage + ": exit status 3\n", 0},
		{"failed build no-run", buildFailed, true, 3, true, "curb: podman build of " + testToolImage + ": exit status 3\n", 0},
		{"fatal error", errors.New("cannot lock"), false, 1, true, "curb: cannot lock\n", 0},
		{"interrupted build", interrupted, false, 130, true, "", 0},
		{"interrupted build no-run", interrupted, true, 130, true, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, b, stderr := newDemoBuilder(t, newFakeEngine(t), nil)
			enterWaits := 0
			a.waitForEnter = func() { enterWaits++ }
			code, stops := endImageSteps(t, a, tt.err, b, tt.noRun)
			if code != tt.code || stops != tt.stops {
				t.Errorf("got (%d, %v), want (%d, %v)", code, stops, tt.code, tt.stops)
			}
			if got := stderr.String(); got != tt.stderr {
				t.Errorf("stderr = %q, want %q", got, tt.stderr)
			}
			if enterWaits != tt.enterWaits {
				t.Errorf("Enter waits = %d, want %d", enterWaits, tt.enterWaits)
			}
		})
	}
}

func TestImageStepErrorsReachTheUser(t *testing.T) {
	t.Parallel()
	checking := "curb: checking the latest demo version...\n"
	building := "curb: building demo image " + testToolImage + "...\n"
	failedLine := "curb: update of " + testToolImage + " failed, starting the old image\n"
	stale := []string{testCommonImage, testToolImage}
	tests := []struct {
		name        string
		images      []string
		dropsHash   bool
		fetchErr    error
		labelErr    error
		buildErr    error
		interrupted bool
		code        int
		stops       bool
		stderr      string
		enterWaits  int
	}{
		{name: "failed check", images: stale, fetchErr: errOffline, stderr: checking + "curb: offline\ncurb: cannot check for a demo update, starting the current image\n", enterWaits: 1},
		{name: "failed label read", images: stale, labelErr: errors.New("no label"), stderr: "curb: no label\n" + failedLine, enterWaits: 1},
		{name: "failed update build", images: stale, buildErr: errors.New("no space"), stderr: checking + building + "curb: no space\n" + failedLine, enterWaits: 1},
		{name: "failed Dockerfile rebuild", images: stale, dropsHash: true, fetchErr: errOffline, buildErr: errors.New("no space"),
			stderr: checking + "curb: cannot check the latest demo version, installing 1.0.0 again\n" + building + "curb: no space\n" + failedLine, enterWaits: 1},
		{name: "interrupted update", images: stale, buildErr: errors.New("killed"), interrupted: true, stderr: checking + building + "curb: update of " + testToolImage + " interrupted, starting the old image\n"},
		{name: "failed first build", images: []string{testCommonImage}, buildErr: errors.New("no space"), code: 1, stops: true, stderr: checking + building + "curb: no space\n"},
		{name: "interrupted first build", images: []string{testCommonImage}, buildErr: errors.New("killed"), interrupted: true, code: exitInterrupted, stops: true, stderr: checking + building},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newFakeEngine(t, tt.images...)
			if tt.dropsHash {
				delete(e.images[testToolImage], "curb2.dockerfile")
			}
			e.labelErr = tt.labelErr
			e.buildErr = tt.buildErr
			a, b, stderr := newDemoBuilder(t, e, tt.fetchErr)
			enterWaits := 0
			a.waitForEnter = func() { enterWaits++ }
			ctx, cancel := context.WithCancel(context.Background())
			if tt.interrupted {
				cancel()
			}
			defer cancel()
			err := planAndBuildImages(ctx, b)
			code, stops := endImageSteps(t, a, markInterrupted(ctx, err), b, false)
			if code != tt.code || stops != tt.stops {
				t.Errorf("got (%d, %v), want (%d, %v)", code, stops, tt.code, tt.stops)
			}
			if got := stderr.String(); got != tt.stderr {
				t.Errorf("stderr = %q, want %q", got, tt.stderr)
			}
			if enterWaits != tt.enterWaits {
				t.Errorf("Enter waits = %d, want %d", enterWaits, tt.enterWaits)
			}
		})
	}
}
