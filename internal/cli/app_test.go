package cli

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/imagebuilder"
	"github.com/sekogan/curb/internal/mount"
	"github.com/sekogan/curb/internal/tool"
)

type runResult struct {
	code           int
	stdout, stderr string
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

type testDirs struct {
	hostHomeDir, workspaceDir string
}

func (d testDirs) app(t *testing.T) *app {
	t.Helper()
	return newTestApp(t, d.workspaceDir, map[string]string{"HOME": d.hostHomeDir})
}

func (d testDirs) expandDirs(s string) string {
	return strings.NewReplacer("{home}", d.hostHomeDir, "{workspace}", d.workspaceDir).Replace(s)
}

// newTestApp returns an app in workDir with the environment env and the user dev.
// Its podman command names a missing file. It has no terminal.
func newTestApp(t *testing.T, workDir string, env map[string]string) *app {
	t.Helper()
	stderr := &syncBuffer{}
	return &app{
		getenv:        envOf(env),
		workDir:       workDir,
		stdin:         strings.NewReader(""),
		stdout:        &syncBuffer{},
		stderr:        stderr,
		podmanCommand: filepath.Join(t.TempDir(), "missing-podman"),
		currentUser:   func() (string, error) { return "dev", nil },
		registry:      newTestRegistry(t),
		log:           newLogger(stderr),
		waitForEnter:  func() { t.Error("unexpected wait for Enter") },
	}
}

// envOf returns a getenv that reads the variables in vars.
func envOf(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func newTestDirs(t *testing.T, userFile, workspaceFile string) testDirs {
	t.Helper()
	d := testDirs{hostHomeDir: physicalPath(t, t.TempDir()), workspaceDir: physicalPath(t, t.TempDir())}
	if userFile != "" {
		writeTestFile(t, filepath.Join(d.hostHomeDir, ".config", "curb.yaml"), userFile)
	}
	if workspaceFile != "" {
		writeTestFile(t, filepath.Join(d.workspaceDir, "curb.yaml"), workspaceFile)
	}
	return d
}

// demoRegistry returns a registry of the tool demo. Its latest version is the body of versionURL.
func demoRegistry(t *testing.T, versionURL string) *tool.Registry {
	t.Helper()
	registry, err := tool.NewRegistry(tool.Spec{
		Name:               "demo",
		Dockerfile:         "FROM x",
		RequiredDirs:       []string{".demo"},
		LatestVersionURL:   versionURL,
		ParseLatestVersion: func(body []byte) (string, error) { return string(body), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// demoTool returns the tool demo. Its latest version is the body of versionURL.
func demoTool(t *testing.T, versionURL string) tool.Tool {
	t.Helper()
	demo, _ := demoRegistry(t, versionURL).Find("demo")
	return demo
}

func runInDir(t *testing.T, workDir string, args ...string) runResult {
	t.Helper()
	a := newTestApp(t, workDir, map[string]string{"HOME": t.TempDir()})
	code := a.run(args)
	return runResult{code, a.stdout.(*syncBuffer).String(), a.stderr.(*syncBuffer).String()}
}

func newTestRegistry(t *testing.T) *tool.Registry {
	t.Helper()
	registry, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func mergeTestOptions(t *testing.T, a *app, args ...string) options {
	t.Helper()
	opts, err := parseCommandLine(append([]string{"claude"}, args...), a.workDir, a.registry.Names())
	if err != nil {
		t.Fatal(err)
	}
	workspaceConfig, err := config.Read(a.getenv("HOME"), opts.tool.workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	return mergeOptions(opts.tool, workspaceConfig)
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

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func newExitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		t.Fatalf("sh: got %v, want an exit error", err)
	}
	return err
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
		{"missing variable", []string{"claude", "-e"}, runResult{1, "", "curb: --env requires an argument\n" + usage}},
		{"empty variable", []string{"claude", "--env", ""}, runResult{1, "", "curb: --env requires an argument\n" + usage}},
		{"variable without a name", []string{"claude", "-e", "=x"}, runResult{1, "", "curb: --env requires a variable name before '='\n" + usage}},
		{"variable prefix", []string{"claude", "-e", "A*"}, runResult{1, "", "curb: --env does not accept a name that ends in '*': name each variable\n" + usage}},
		{"all variables", []string{"claude", "--env", "*"}, runResult{1, "", "curb: --env does not accept a name that ends in '*': name each variable\n" + usage}},
		{"option in place of a variable", []string{"claude", "-e", "--no-run"}, runResult{1, "", "curb: --env does not accept a name that starts with '-'\n" + usage}},
		{"double dash in place of a variable", []string{"claude", "--env", "--", "x"}, runResult{1, "", "curb: --env does not accept a name that starts with '-'\n" + usage}},
		{"variable name with a dash hides the value", []string{"claude", "-e", "-A=s3cret"}, runResult{1, "", "curb: --env does not accept a name that starts with '-'\n" + usage}},
		{"long variable form hides the value", []string{"claude", "--env=A=s3cret"}, runResult{1, "", "curb: --env requires a space before the variable\n" + usage}},
		{"short variable form hides the value", []string{"claude", "-eA=s3cret"}, runResult{1, "", "curb: --env requires a space before the variable\n" + usage}},
		{"short variable form with = hides the value", []string{"claude", "-e=A=s3cret"}, runResult{1, "", "curb: --env requires a space before the variable\n" + usage}},
		{"longer option name", []string{"claude", "--environment"}, runResult{1, "", "curb: unknown option: --environment\n" + usage}},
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
			if found := config.FindWorkspaceConfigs(workDir); !slices.Equal(found, []string{configPath}) {
				t.Errorf("FindWorkspaceConfigs = %q, want only %q", found, configPath)
			}
		})
	}
}

func TestInitRefusesExistingFile(t *testing.T) {
	t.Parallel()
	for _, existingPath := range []string{"curb.yaml", "curb.local.yaml", ".config/curb.yaml", ".config/curb.local.yaml"} {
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

func TestToolCommandErrorOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		userFile      string
		workspaceFile string
		args          []string
		want          string
	}{
		{
			"options before rebuild level",
			"bogus: 1\n", "bogus: 2\n",
			[]string{"-m", "a:b", "--rebuild=x", "--bogus", "-C", "missing"},
			"unknown option: --bogus",
		},
		{
			"missing -C directory at once",
			"bogus: 1\n", "bogus: 2\n",
			[]string{"--rebuild=x", "-C", "missing", "--bogus"},
			"-C missing: no such file or directory",
		},
		{
			"rebuild level before mount specs",
			"bogus: 1\n", "bogus: 2\n",
			[]string{"--rebuild=x", "-m", "a:b"},
			"invalid rebuild level 'x': expected tool, curb or base",
		},
		{
			"flag mount specs before files",
			"bogus: 1\n", "bogus: 2\n",
			[]string{"-m", "a:b", "-C", "/"},
			"invalid mount spec \"a:b\": \"b\" is neither an absolute DEST nor ro/rw",
		},
		{
			"user file before workspace file",
			"bogus: 1\n", "bogus: 2\n",
			nil,
			"\"{home}/.config/curb.yaml\": line 1: unknown key \"bogus\"",
		},
		{
			"workspace file before mount checks",
			"mounts: [/etc]\n", "bogus: 2\nauto-update: maybe\n",
			nil,
			"\"{workspace}/curb.yaml\": line 1: unknown key \"bogus\"\n" +
				"\"{workspace}/curb.yaml\": line 2: auto-update must be true or false",
		},
		{
			"value errors before mount specs of a file",
			"", "auto-update: maybe\nmounts: [c:d]\n",
			nil,
			"\"{workspace}/curb.yaml\": line 1: auto-update must be true or false",
		},
		{
			"mount spec of a file",
			"", "mounts: [c:d]\n",
			nil,
			"\"{workspace}/curb.yaml\": invalid mount spec \"c:d\": \"d\" is neither an absolute DEST nor ro/rw",
		},
		{
			"user file mounts before flag mounts",
			"mounts: [/etc]\n", "",
			[]string{"-m", "/usr"},
			"\"{home}/.config/curb.yaml\": cannot mount \"/etc\": \"/etc\" is a protected path",
		},
		{
			"workspace file mounts before flag mounts",
			"", "mounts: [/etc]\n",
			[]string{"-m", "/usr"},
			"\"{workspace}/curb.yaml\": cannot mount \"/etc\": \"/etc\" is a protected path",
		},
		{
			"flag mount after file mounts",
			"mounts: [~/.config]\n", "",
			[]string{"-m", "/usr"},
			"cannot mount \"/usr\": \"/usr\" is a protected path",
		},
		{
			"default DEST before workspace",
			"", "",
			[]string{"-m", "/etc", "-C", "/"},
			"cannot mount \"/etc\": \"/etc\" is a protected path",
		},
		{
			"workspace",
			"", "",
			[]string{"-C", "/"},
			"cannot use \"/\" as the workspace: \"/\" hides \"/home/dev/.gitconfig\"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, tt.userFile, tt.workspaceFile)
			err := d.app(t).runCommand(append([]string{"claude"}, tt.args...))
			if want := d.expandDirs(tt.want); err == nil || err.Error() != want {
				t.Errorf("runCommand(claude %q) error = %v, want %q", tt.args, err, want)
			}
		})
	}
}

func TestToolCommandChecksHomeAndUserAfterCommandLine(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "bogus: 1\n", "")
	a := newTestApp(t, d.workspaceDir, map[string]string{})
	if err := a.runCommand([]string{"claude", "--bogus"}); err == nil || err.Error() != "unknown option: --bogus" {
		t.Errorf("tool command without home error = %v, want the option error", err)
	}
	if err := a.runCommand([]string{"claude"}); err == nil || err.Error() != "cannot find the home directory: $HOME is not set" {
		t.Errorf("tool command without home error = %v", err)
	}
	a = d.app(t)
	errNoUser := errors.New("cannot find the user name")
	a.currentUser = func() (string, error) { return "", errNoUser }
	if err := a.runCommand([]string{"claude"}); !errors.Is(err, errNoUser) {
		t.Errorf("tool command without user error = %v, want %v", err, errNoUser)
	}
}

func TestHostHomeDir(t *testing.T) {
	t.Parallel()
	if hostHomeDir, err := hostHomeDir(envOf(nil)); err == nil || err.Error() != "cannot find the home directory: $HOME is not set" {
		t.Errorf("hostHomeDir without HOME = %q, %v, want the missing home error", hostHomeDir, err)
	}
	if hostHomeDir, err := hostHomeDir(envOf(map[string]string{"HOME": "/h"})); hostHomeDir != "/h" || err != nil {
		t.Errorf("hostHomeDir = %q, %v, want /h", hostHomeDir, err)
	}
	want := `cannot use the home directory "rel": $HOME must be an absolute path`
	if hostHomeDir, err := hostHomeDir(envOf(map[string]string{"HOME": "rel"})); err == nil || err.Error() != want {
		t.Errorf("hostHomeDir with a relative HOME = %q, %v, want %q", hostHomeDir, err, want)
	}
}

func TestCurrentUserName(t *testing.T) {
	t.Parallel()
	if name, err := currentUserName(); name == "" || err != nil {
		t.Errorf("currentUserName = %q, %v, want a name", name, err)
	}
}

func TestStateDir(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, userStateDir, want string }{
		{"not set", "", "/h/.local/state/curb2"},
		{"absolute", "/state", "/state/curb2"},
		{"relative", "state", "/h/.local/state/curb2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stateDir(envOf(map[string]string{"XDG_STATE_HOME": tt.userStateDir}), "/h"); got != tt.want {
				t.Errorf("stateDir = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMergeOptions(t *testing.T) {
	t.Parallel()
	fileMount := mount.Mount{HostPath: "/f", ContainerPath: "/f"}
	flagMount := mount.Mount{HostPath: "/m", ContainerPath: "/m"}
	workspaceConfig := config.Config{BaseImage: "file:1", AutoUpdate: true, Mounts: []mount.Mount{fileMount}}
	tests := []struct {
		name string
		opts toolOptions
		want options
	}{
		{
			"configuration without options",
			toolOptions{workspaceDir: "/w"},
			options{workspaceDir: "/w", baseImage: "file:1", autoUpdate: true, mounts: []mount.Mount{fileMount}},
		},
		{
			"options win and mounts add up",
			toolOptions{
				name: "claude", workspaceDir: "/w", baseImage: "flag:1", mounts: []mount.Mount{flagMount}, env: []string{"A=1", "B"},
				rebuildLevel: imagebuilder.RebuildCommon, noRun: true, noAutoUpdate: true, args: []string{"-x"},
			},
			options{
				workspaceDir: "/w", baseImage: "flag:1", mounts: []mount.Mount{fileMount, flagMount}, env: []string{"A=1", "B"},
				rebuildLevel: imagebuilder.RebuildCommon, noRun: true, args: []string{"-x"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mergeOptions(tt.opts, workspaceConfig); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeOptions = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMergedOptionsPrecedence(t *testing.T) {
	t.Parallel()
	const userFile = "base-image: fedora:41\nauto-update: false\nmounts: [a]\n"
	tests := []struct {
		name          string
		userFile      string
		workspaceFile string
		args          []string
		wantBase      string
		wantUpdate    bool
		wantMounts    []string
	}{
		{"defaults", "", "", nil, "node:lts-slim", true, nil},
		{"user file", userFile, "", nil, "fedora:41", false, []string{"{workspace}/a"}},
		{
			"workspace file over user file",
			userFile, "base-image: ubuntu:24.04\nauto-update: true\nmounts: [b:rw]\n", nil,
			"ubuntu:24.04", true, []string{"{workspace}/a", "{workspace}/b"},
		},
		{"empty workspace mounts keep user mounts", userFile, "mounts: []\n", nil, "fedora:41", false, []string{"{workspace}/a"}},
		{
			"flags last",
			userFile, "auto-update: true\nmounts: [b]\n",
			[]string{"-m", "c", "-b", "debian:12", "--no-auto-update", "--mount", "{home}/h"},
			"debian:12", false, []string{"{workspace}/a", "{workspace}/b", "{workspace}/c", "{home}/h"},
		},
		{"home in user file", "mounts: [~/h]\n", "", nil, "node:lts-slim", true, []string{"{home}/h"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, tt.userFile, tt.workspaceFile)
			makeDirs(t, d.workspaceDir, "a", "b", "c")
			makeDirs(t, d.hostHomeDir, "h")
			var args []string
			for _, a := range tt.args {
				args = append(args, d.expandDirs(a))
			}
			o := mergeTestOptions(t, d.app(t), args...)
			if o.baseImage != tt.wantBase {
				t.Errorf("baseImage = %q, want %q", o.baseImage, tt.wantBase)
			}
			if o.autoUpdate != tt.wantUpdate {
				t.Errorf("autoUpdate = %v, want %v", o.autoUpdate, tt.wantUpdate)
			}
			var got, want []string
			for _, m := range o.mounts {
				got = append(got, m.HostPath)
			}
			for _, m := range tt.wantMounts {
				want = append(want, d.expandDirs(m))
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("mounts = %q, want %q", got, want)
			}
		})
	}
}

func TestMergedOptionsWorkspaceConfigFromFinalDirectory(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "base-image: user:1\n", "base-image: start:1\n")
	writeTestFile(t, filepath.Join(d.workspaceDir, "sub", ".config", "curb.yaml"), "base-image: sub:1\n")
	o := mergeTestOptions(t, d.app(t), "-C", "sub")
	if o.baseImage != "sub:1" {
		t.Errorf("baseImage = %q, want sub:1", o.baseImage)
	}
	if got, want := o.workspaceDir, filepath.Join(d.workspaceDir, "sub"); got != want {
		t.Errorf("workspace = %q, want %q", got, want)
	}
}

func TestMergedOptionsUsePhysicalWorkspace(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	makeDirs(t, d.workspaceDir, "real/src")
	if err := os.Symlink("real", filepath.Join(d.workspaceDir, "link")); err != nil {
		t.Fatal(err)
	}
	o := mergeTestOptions(t, d.app(t), "-C", "link", "-m", "src")
	realDir := filepath.Join(d.workspaceDir, "real")
	if o.workspaceDir != realDir {
		t.Errorf("workspace = %q, want %q", o.workspaceDir, realDir)
	}
	srcDir := filepath.Join(realDir, "src")
	want := []mount.Mount{{HostPath: srcDir, ContainerPath: srcDir, Relabel: true, TrustedOrigin: true}}
	if !reflect.DeepEqual(o.mounts, want) {
		t.Errorf("mounts = %+v, want %+v", o.mounts, want)
	}
}

func TestMergedOptionsKeepExplicitDest(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	makeDirs(t, d.workspaceDir, "a")
	o := mergeTestOptions(t, d.app(t), "-m", "a:/usr:rw")
	want := []mount.Mount{{HostPath: filepath.Join(d.workspaceDir, "a"), ContainerPath: "/usr", RW: true, Relabel: true, TrustedOrigin: true}}
	if !reflect.DeepEqual(o.mounts, want) {
		t.Errorf("mounts = %+v, want %+v", o.mounts, want)
	}
}

func TestMergedOptionsFromCommandLine(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	o := mergeTestOptions(t, d.app(t), "--rebuild=curb", "--no-run", "--", "-x", "y")
	want := options{
		workspaceDir: d.workspaceDir,
		baseImage:    config.Default().BaseImage,
		autoUpdate:   true,
		rebuildLevel: imagebuilder.RebuildCommon,
		noRun:        true,
		args:         []string{"-x", "y"},
	}
	if !reflect.DeepEqual(o, want) {
		t.Errorf("options = %+v, want %+v", o, want)
	}
}

func TestRunPrintsMountErrorOnOneLine(t *testing.T) {
	t.Parallel()
	got := runInDir(t, t.TempDir(), "claude", "-m", "/etc:rw")
	want := runResult{1, "", "curb: cannot mount \"/etc\": \"/etc\" is a protected path\n"}
	if got != want {
		t.Errorf("run = %+v, want %+v", got, want)
	}
}

func TestRunEscapesTextOfAWorkspaceFile(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", `mounts: ["x:\e[2J\nrun this"]`+"\n")
	a := d.app(t)
	code := a.run([]string{"claude"})
	want := d.expandDirs(`curb: "{workspace}/curb.yaml": invalid mount spec "x:\x1b[2J\nrun this": "\x1b[2J\nrun this" is neither an absolute DEST nor ro/rw` + "\n")
	if got := a.stderr.(*syncBuffer).String(); code != 1 || got != want {
		t.Errorf("run = %d with stderr %q, want 1 with %q", code, got, want)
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

func TestLogErrorPrefixesEachLine(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	logError(newLogger(&b), errors.Join(errors.New("one"), errors.New("two")))
	if got, want := b.String(), "curb: one\ncurb: two\n"; got != want {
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
		{"interrupted", fmt.Errorf("%w: %w", errInterrupted, errors.New("killed")), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newTestApp(t, "", nil)
			a.printError(tt.err)
			if got := (runResult{0, a.stdout.(*syncBuffer).String(), a.stderr.(*syncBuffer).String()}); got != (runResult{0, "", tt.want}) {
				t.Errorf("printError(%v) wrote %+v, want stderr %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"plain error", errors.New("bad"), 1},
		{"usage error", usageError("bad"), 1},
		{"exit error", newExitError(t, 7), 7},
		{"joined exit error", errors.Join(errors.New("bad"), newExitError(t, 2)), 2},
		{"interrupted", fmt.Errorf("%w: %w", errInterrupted, errors.New("killed")), exitInterrupted},
		{"interrupted exit error", fmt.Errorf("%w: %w", errInterrupted, newExitError(t, 2)), exitInterrupted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("exitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestRunStopsAtFailedImageCheck(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	a := d.app(t)
	a.podmanCommand = filepath.Join(t.TempDir(), "podman")
	script := "#!/bin/sh\necho 'cannot read the image store' >&2\nexit 125\n"
	writeTestScript(t, a.podmanCommand, script)
	if code := a.run([]string{"claude", "--no-run"}); code != 125 {
		t.Errorf("run = %d, want 125", code)
	}
	stderr := a.stderr.(*syncBuffer).String()
	if !strings.HasPrefix(stderr, "curb: podman image exists ") || !strings.HasSuffix(stderr, ": exit status 125: cannot read the image store\n") {
		t.Errorf("stderr = %q, want the failed image check", stderr)
	}
	if pathExists(filepath.Join(d.hostHomeDir, ".claude")) {
		t.Error("a failed start created the tool paths")
	}
}

// fileHash returns the SHA-256 of the file p in hex.
func fileHash(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestToolCommandWithCurrentImagesStopsForNoRun(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	a := d.app(t)
	a.podmanCommand = filepath.Join(t.TempDir(), "podman")
	script := "#!/bin/sh\n" +
		"case \"$1 $2 $4 $5\" in\n" +
		"'image exists '*) exit 0 ;;\n" +
		"'image inspect '*curb2.version*) echo 2.0.0 ;;\n" +
		"'image inspect '*curb2.dockerfile*curb2-common:*) echo " + fileHash(t, "../image/Dockerfile.common") + " ;;\n" +
		"'image inspect '*curb2.dockerfile*) printf 'FROM x' | sha256sum | cut -d ' ' -f 1 ;;\n" +
		"'image inspect '*) echo 0123abcd ;;\n" +
		"*) exit 1 ;;\n" +
		"esac\n"
	writeTestScript(t, a.podmanCommand, script)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "2.0.0")
	}))
	defer server.Close()
	a.registry = demoRegistry(t, server.URL)
	if err := a.runCommand([]string{"demo", "--no-run"}); err != nil {
		t.Fatalf("runCommand(demo --no-run) = %v, want nil", err)
	}
	if got, want := a.stderr.(*syncBuffer).String(), "curb: checking the latest demo version...\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if pathExists(filepath.Join(d.hostHomeDir, ".demo")) {
		t.Error("a start with --no-run created the tool paths")
	}
}

func TestRunWithoutPodman(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	tests := []struct {
		name string
		args []string
		want func(workDir string) runResult
	}{
		{"help", []string{"--help"}, func(string) runResult { return runResult{0, usage, ""} }},
		{"init", []string{"init"}, func(workDir string) runResult {
			return runResult{0, "", "curb: created " + filepath.Join(workDir, "curb.yaml") + "\n"}
		}},
		{"tool", []string{"claude"}, func(string) runResult { return runResult{1, "", "curb: cannot find podman on PATH\n"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			workDir := physicalPath(t, t.TempDir())
			if got, want := runInDir(t, workDir, tt.args...), tt.want(workDir); got != want {
				t.Errorf("run(%q) = %+v, want %+v", tt.args, got, want)
			}
		})
	}
}

func TestToolCommandChecksPodmanAfterMounts(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	a := d.app(t)
	want := "cannot mount \"/etc\": \"/etc\" is a protected path"
	if err := a.runCommand([]string{"claude", "-m", "/etc"}); err == nil || err.Error() != want {
		t.Errorf("tool command with a bad mount and no podman error = %v, want %q", err, want)
	}
	if err := a.runCommand([]string{"claude"}); err == nil || err.Error() != "cannot find podman on PATH" {
		t.Errorf("tool command without podman error = %v, want the missing podman error", err)
	}
	if pathExists(filepath.Join(d.hostHomeDir, ".claude")) {
		t.Error("a start without podman created the tool paths")
	}
}

func TestWaitForEnterKeySkipsNonTerminal(t *testing.T) {
	t.Parallel()
	file, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	pipeReader, pipeWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipeReader.Close()
	defer pipeWriter.Close()
	for _, in := range []*os.File{file, null, pipeReader, nil} {
		var stderr syncBuffer
		waitForEnterKey(in, newLogger(&stderr))
		if got := stderr.String(); got != "" {
			t.Errorf("stderr = %q, want nothing", got)
		}
	}
}

func TestJoinPaths(t *testing.T) {
	t.Parallel()
	got := joinPaths("/home/dev", []string{".tool.json", ".config/tool", "dir/"})
	want := []string{"/home/dev/.tool.json", "/home/dev/.config/tool", "/home/dev/dir"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("joinPaths = %q, want %q", got, want)
	}
}

func TestJoinPathsOfNone(t *testing.T) {
	t.Parallel()
	if got := joinPaths("/home/dev", nil); len(got) != 0 {
		t.Errorf("joinPaths of none = %q, want none", got)
	}
}

func TestToolCommandProtectsToolHomePaths(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	makeDirs(t, d.workspaceDir, "data")
	dataDir := filepath.Join(d.workspaceDir, "data")
	registry, err := tool.NewRegistry(tool.Spec{
		Name:               "demo",
		ImagePaths:         []string{"../.." + dataDir},
		LatestVersionURL:   "http://127.0.0.1/",
		ParseLatestVersion: func(body []byte) (string, error) { return string(body), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	a := d.app(t)
	a.registry = registry
	err = a.runCommand([]string{"demo", "-m", "data", "--no-run"})
	want := "cannot mount \"" + dataDir + "\": \"" + dataDir + "\" is a protected path"
	if err == nil || err.Error() != want {
		t.Errorf("runCommand(demo) error = %v, want %q", err, want)
	}
}
