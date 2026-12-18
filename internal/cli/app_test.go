package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/tool"
)

type runResult struct {
	code           int
	stdout, stderr string
}

// newTestApp returns an app in workDir.
func newTestApp(t *testing.T, workDir string) *app {
	t.Helper()
	stderr := &bytes.Buffer{}
	return &app{
		workDir:  workDir,
		stdout:   &bytes.Buffer{},
		stderr:   stderr,
		registry: newTestRegistry(t),
		log:      newLogger(stderr),
	}
}

func runInDir(t *testing.T, workDir string, args ...string) runResult {
	t.Helper()
	a := newTestApp(t, workDir)
	code := a.run(args)
	return runResult{code, a.stdout.(*bytes.Buffer).String(), a.stderr.(*bytes.Buffer).String()}
}

func newTestRegistry(t *testing.T) *tool.Registry {
	t.Helper()
	registry, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func usageText(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	writeUsage(&b, newTestRegistry(t))
	return b.String()
}

func physicalPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}

func makeDirs(t *testing.T, rootDir string, relDirs ...string) {
	t.Helper()
	for _, d := range relDirs {
		if err := os.MkdirAll(filepath.Join(rootDir, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunCommandLine(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	tests := []struct {
		name string
		args []string
		want runResult
	}{
		{"help first", []string{"-h"}, runResult{0, usage, ""}},
		{"long help first", []string{"--help", "--bogus"}, runResult{0, usage, ""}},
		{"help word", []string{"help"}, runResult{0, usage, ""}},
		{"help word before more words", []string{"help", "claude", "--bogus"}, runResult{0, usage, ""}},
		{"version first", []string{"--version"}, runResult{0, "curb " + version + "\n", ""}},
		{"version before more words", []string{"--version", "claude", "--bogus"}, runResult{0, "curb " + version + "\n", ""}},
		{"no tool", nil, runResult{1, "", "curb: no tool specified\n" + usage}},
		{"unknown tool", []string{"vim"}, runResult{1, "", "curb: unknown tool 'vim'\n"}},
		{"unknown tool before options", []string{"foo", "--bad"}, runResult{1, "", "curb: unknown tool 'foo'\n"}},
		{"option before tool", []string{"--no-run", "claude"}, runResult{1, "", "curb: unknown tool '--no-run'\n"}},
		{"help after tool", []string{"claude", "--no-run", "-h"}, runResult{0, usage, ""}},
		{"help after bad level", []string{"copilot", "--rebuild=x", "--help"}, runResult{0, usage, ""}},
		{"unknown option", []string{"claude", "--bogus", "-h"}, runResult{1, "", "curb: unknown option: --bogus\n" + usage}},
		{"short unknown option", []string{"claude", "-x"}, runResult{1, "", "curb: unknown option: -x\n" + usage}},
		{"long form with value", []string{"claude", "--directory=."}, runResult{1, "", "curb: unknown option: --directory=.\n" + usage}},
		{"stray argument", []string{"claude", "stray"}, runResult{1, "", "curb: unexpected argument: stray\n" + usage}},
		{"missing directory value", []string{"claude", "-C"}, runResult{1, "", "curb: --directory requires an argument\n" + usage}},
		{"empty directory value", []string{"claude", "--directory", "", "-h"}, runResult{1, "", "curb: --directory requires an argument\n" + usage}},
		{"missing base image value", []string{"claude", "-b"}, runResult{1, "", "curb: --base-image requires an argument\n" + usage}},
		{"empty base image value", []string{"claude", "--base-image", ""}, runResult{1, "", "curb: --base-image requires an argument\n" + usage}},
		{"missing mount value", []string{"claude", "--mount"}, runResult{1, "", "curb: --mount requires an argument\n" + usage}},
		{"empty mount value", []string{"claude", "-m", ""}, runResult{1, "", "curb: --mount requires an argument\n" + usage}},
		{"invalid rebuild level", []string{"claude", "--rebuild=all", "--no-run"}, runResult{1, "", "curb: invalid rebuild level 'all': expected tool, curb or base\n" + usage}},
		{"level checked after all options", []string{"claude", "--rebuild=all", "stray"}, runResult{1, "", "curb: unexpected argument: stray\n" + usage}},
		{"later level wins", []string{"claude", "--rebuild=all", "--rebuild", "-x"}, runResult{1, "", "curb: unknown option: -x\n" + usage}},
		{"missing -C directory", []string{"claude", "-C", "missing", "-h"}, runResult{1, "", "curb: -C missing: no such file or directory\n"}},
		{"options after -- go to the tool", []string{"claude", "--rebuild=all", "--", "--bogus"}, runResult{1, "", "curb: invalid rebuild level 'all': expected tool, curb or base\n" + usage}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := runInDir(t, t.TempDir(), tt.args...)
			if got != tt.want {
				t.Errorf("run(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestInitWritesFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		args      []string
		wantImage string
	}{
		{"default image", []string{"init"}, "node:lts-slim"},
		{"short option", []string{"init", "-b", "fedora:41"}, "fedora:41"},
		{"later option wins", []string{"init", "-b", "x", "--base-image", "registry.example/a b"}, "registry.example/a b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			configPath := filepath.Join(workDir, "curb.yaml")
			got := runInDir(t, workDir, tt.args...)
			want := runResult{0, "", "curb: created " + configPath + "\n"}
			if got != want {
				t.Fatalf("run(%q) = %+v, want %+v", tt.args, got, want)
			}
			c, err := config.Read(t.TempDir(), workDir)
			if err != nil {
				t.Fatalf("the new file does not read: %v", err)
			}
			if c.BaseImage != tt.wantImage {
				t.Errorf("read base image %q, want %q", c.BaseImage, tt.wantImage)
			}
			if found := config.FindWorkspaceConfig(workDir); found != configPath {
				t.Errorf("FindWorkspaceConfig = %q, want %q", found, configPath)
			}
		})
	}
}

func TestInitRefusesExistingFile(t *testing.T) {
	t.Parallel()
	for _, existingPath := range []string{"curb.yaml", filepath.Join(".config", "curb.yaml")} {
		t.Run(existingPath, func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			configPath := filepath.Join(workDir, existingPath)
			writeTestFile(t, configPath, "old")
			got := runInDir(t, workDir, "init", "-b", "x")
			want := runResult{1, "", "curb: '" + configPath + "' already exists: delete it to reinitialize\n"}
			if got != want {
				t.Errorf("run = %+v, want %+v", got, want)
			}
			data, err := os.ReadFile(configPath)
			if err != nil || string(data) != "old" {
				t.Errorf("existing file changed: %q, %v", data, err)
			}
			if existingPath != "curb.yaml" {
				if _, err := os.Stat(filepath.Join(workDir, "curb.yaml")); err == nil {
					t.Error("init wrote curb.yaml next to an existing file")
				}
			}
		})
	}
}

func TestInitFailsInMissingDir(t *testing.T) {
	t.Parallel()
	workDir := filepath.Join(t.TempDir(), "gone")
	got := runInDir(t, workDir, "init")
	if got.code != 1 || got.stdout != "" || got.stderr == "" {
		t.Errorf("run = %+v, want exit 1 with an error", got)
	}
}

func TestLogErrorPrintsPrefix(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	logError(newLogger(&b), errors.New("boom"))
	if got, want := b.String(), "curb: boom\n"; got != want {
		t.Errorf("logError wrote %q, want %q", got, want)
	}
}

func TestPrintErrorPrintsUsageOnlyForUsageErrors(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"usage", usageError("bad"), "curb: bad\n" + usage},
		{"other", &exec.Error{Name: "podman", Err: exec.ErrNotFound}, "curb: exec: \"podman\": executable file not found in $PATH\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newTestApp(t, "")
			a.printError(tt.err)
			if got := (runResult{0, a.stdout.(*bytes.Buffer).String(), a.stderr.(*bytes.Buffer).String()}); got != (runResult{0, "", tt.want}) {
				t.Errorf("printError(%v) wrote %+v, want stderr %q", tt.err, got, tt.want)
			}
		})
	}
}
