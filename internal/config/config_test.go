package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/mount"
)

type testDirs struct {
	hostHomeDir, workspaceDir string
}

func newTestDirs(t *testing.T) testDirs {
	t.Helper()
	return testDirs{hostHomeDir: physicalPath(t, t.TempDir()), workspaceDir: physicalPath(t, t.TempDir())}
}

func physicalPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeDirs(t *testing.T, rootDir string, relDirs ...string) {
	t.Helper()
	for _, d := range relDirs {
		if err := os.MkdirAll(filepath.Join(rootDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func (d testDirs) readText(t *testing.T, c *Config, text string) (string, error) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), FileName)
	writeFile(t, configPath, text)
	return configPath, c.readFile(configPath, d.hostHomeDir, d.workspaceDir)
}

func mountSpecs(c Config, workspaceDir string) []string {
	var specs []string
	for _, m := range c.Mounts {
		spec := m.HostPath
		if rel, err := filepath.Rel(workspaceDir, m.HostPath); err == nil && !strings.HasPrefix(rel, "..") {
			spec = rel
		}
		if m.ContainerPath != m.HostPath {
			spec += ":" + m.ContainerPath
		}
		if m.RW {
			spec += ":rw"
		}
		specs = append(specs, spec)
	}
	return specs
}

func TestDefault(t *testing.T) {
	t.Parallel()
	want := Config{BaseImage: BaseImage{Name: "node:lts-slim", Trusted: true}, AutoUpdate: true}
	if got := Default(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Default() = %+v, want %+v", got, want)
	}
}

func TestReadFile(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "a", "b", "rel/dir", "sub/~/w", "~user/v")
	makeDirs(t, d.hostHomeDir, "datasets", "x")
	old := mount.Mount{HostPath: "/old", ContainerPath: "/old"}
	tests := []struct {
		name      string
		text      string
		want      func(*Config)
		wantSpecs []string
	}{
		{"empty file", "", nil, nil},
		{"comments and blank lines", "# base-image: x\n\n   \n  # mounts: [/y]\n", nil, nil},
		{"base image", "base-image: fedora:41\n", func(c *Config) { c.BaseImage.Name = "fedora:41" }, nil},
		{"quoted base image", "base-image: \"ubuntu:24.04\"", func(c *Config) { c.BaseImage.Name = "ubuntu:24.04" }, nil},
		{"auto update false", "auto-update: false\n", func(c *Config) { c.AutoUpdate = false }, nil},
		{"auto update true", "auto-update: true\n", nil, nil},
		{"mounts add", "mounts:\n  - a\n  - b:/c:rw\n  - rel/dir\n", nil, []string{"a", "b:/c:rw", "rel/dir"}},
		{"flow mounts", "mounts: [a, b]\n", nil, []string{"a", "b"}},
		{"empty mounts keep earlier mounts", "mounts: []\n", nil, nil},
		{"null values change nothing", "base-image:\nauto-update:\nmounts:\n", nil, nil},
		{
			"home in mount source",
			"mounts:\n  - ~/datasets\n  - ~/x:/y:rw\n  - sub/~/w\n  - ~user/v\n",
			nil,
			[]string{filepath.Join(d.hostHomeDir, "datasets"), filepath.Join(d.hostHomeDir, "x") + ":/y:rw", "sub/~/w", "~user/v"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := Config{BaseImage: BaseImage{Name: "node:lts-slim"}, AutoUpdate: true, Mounts: []mount.Mount{old}}
			want := c
			if tt.want != nil {
				tt.want(&want)
			}
			if _, err := d.readText(t, &c, tt.text); err != nil {
				t.Fatalf("readFile: %v", err)
			}
			if c.BaseImage.Name != want.BaseImage.Name || c.AutoUpdate != want.AutoUpdate {
				t.Errorf("got %+v, want %+v", c, want)
			}
			if wantSpecs := append([]string{"/old"}, tt.wantSpecs...); !slices.Equal(mountSpecs(c, d.workspaceDir), wantSpecs) {
				t.Errorf("mount specs %q, want %q", mountSpecs(c, d.workspaceDir), wantSpecs)
			}
			if c.Mounts[0] != old {
				t.Errorf("first mount %+v, want %+v", c.Mounts[0], old)
			}
		})
	}
}

func TestReadFileParsesMounts(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "a")
	makeDirs(t, d.hostHomeDir, "h")
	c := Default()
	configPath, err := d.readText(t, &c, "mounts: [a, '~/h:/data:rw']\n")
	if err != nil {
		t.Fatal(err)
	}
	aDir := filepath.Join(d.workspaceDir, "a")
	hDir := filepath.Join(d.hostHomeDir, "h")
	want := []mount.Mount{
		{HostPath: aDir, ContainerPath: aDir, Relabel: true, ConfigPath: configPath, SourcePath: aDir},
		{HostPath: hDir, ContainerPath: "/data", RW: true, Relabel: true, ConfigPath: configPath, SourcePath: hDir},
	}
	if !reflect.DeepEqual(c.Mounts, want) {
		t.Errorf("mounts %+v, want %+v", c.Mounts, want)
	}
}

func TestReadFileErrors(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "a")
	tests := []struct {
		name string
		text string
		want string
	}{
		{"unknown key", "base-image: x\nfoo: bar\n", ": line 2: unknown key \"foo\""},
		{"old key", "# c\n\nBASE_IMAGE: x\n", ": line 3: unknown key \"BASE_IMAGE\""},
		{"old mount key", "mount: /a\n", ": line 1: unknown key \"mount\""},
		{"key = value line", "base-image = x\n", ": line 1: the configuration must be a mapping of keys to values"},
		{"list file", "- a\n", ": line 1: the configuration must be a mapping of keys to values"},
		{"bad auto update", "auto-update: maybe\n", ": line 1: auto-update must be true or false"},
		{"quoted auto update", "auto-update: \"true\"\n", ": line 1: auto-update must be true or false"},
		{"list auto update", "auto-update: [true]\n", ": line 1: auto-update must be true or false"},
		{"mounts not a list", "mounts: /a\n", ": line 1: mounts must be a list of strings"},
		{"mount not a string", "mounts:\n  - /a\n  - {x: 1}\n", ": line 3: mounts must be a list of strings"},
		{"nested mount list", "mounts:\n  - [/a]\n", ": line 2: mounts must be a list of strings"},
		{"base image not a string", "base-image: [x]\n", ": line 1: base-image must be a string"},
		{"empty base image", "base-image: \"\"\n", ": line 1: base-image must not be empty"},
		{"syntax", "mounts: [\n", ": line 1: did not find expected node content"},
		{"duplicate key", "base-image: x\nbase-image: y\n", `: line 2: mapping key "base-image" already defined at line 1`},
		{"bad mount spec", "base-image: x\nmounts: [a, 'a:b']\n", ": invalid mount spec \"a:b\": \"b\" is neither an absolute DEST nor ro/rw"},
		{"missing mount source", "mounts: [missing]\n", ": mount source \"missing\" does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := Default()
			configPath, err := d.readText(t, &c, tt.text)
			if err == nil {
				t.Fatal("readFile succeeded, want error")
			}
			if want := strconv.Quote(configPath) + tt.want; err.Error() != want {
				t.Fatalf("error %q, want %q", err, want)
			}
			if !reflect.DeepEqual(c, Default()) {
				t.Fatalf("configuration changed on error: %+v", c)
			}
		})
	}
}

func TestReadFileReportsEveryValueError(t *testing.T) {
	t.Parallel()
	c := Default()
	configPath, err := newTestDirs(t).readText(t, &c, "foo: 1\nauto-update: maybe\nmounts: x\n")
	quotedPath := strconv.Quote(configPath)
	want := quotedPath + ": line 1: unknown key \"foo\"\n" +
		quotedPath + ": line 2: auto-update must be true or false\n" +
		quotedPath + ": line 3: mounts must be a list of strings"
	if err == nil || err.Error() != want {
		t.Fatalf("error %v, want %q", err, want)
	}
}

func TestReadFileErrorsEscapeText(t *testing.T) {
	t.Parallel()
	const hostile = `\e[2J\nrun\u202e`
	const escaped = `\x1b[2J\nrun\u202e`
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "a")
	tests := []struct {
		name, text string
		want       []string
	}{
		{"unknown key", `"` + hostile + `": 1`, []string{`line 1: unknown key "` + escaped + `"`}},
		{"unknown keys", `"` + hostile + `": 1` + "\nother: 1", []string{`line 1: unknown key "` + escaped + `"`, `line 2: unknown key "other"`}},
		{"duplicate key", `{"` + hostile + `": 1, "` + hostile + `": 2}`, []string{`line 1: mapping key "` + escaped + `" already defined at line 1`}},
		{"text instead of a mapping", `"` + hostile + `"`, []string{"line 1: the configuration must be a mapping of keys to values"}},
		{"mount spec", `mounts: ["a:` + hostile + `"]`, []string{`invalid mount spec "a:` + escaped + `": "` + escaped + `" is neither an absolute DEST nor ro/rw`}},
		{"two destinations", `mounts: ["a:/x:/` + hostile + `"]`, []string{`invalid mount spec "a:/x:/` + escaped + `": more than one destination`}},
		{"two modes", `mounts: ["a:/` + hostile + `:ro:rw"]`, []string{`invalid mount spec "a:/` + escaped + `:ro:rw": more than one mode`}},
		{"empty source", `mounts: [":/` + hostile + `"]`, []string{`invalid mount spec ":/` + escaped + `": empty source`}},
		{"missing source", `mounts: ["` + hostile + `"]`, []string{`mount source "` + escaped + `" does not exist`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := Default()
			configPath, err := d.readText(t, &c, tt.text)
			var lines []string
			for _, line := range tt.want {
				lines = append(lines, strconv.Quote(configPath)+": "+line)
			}
			if want := strings.Join(lines, "\n"); err == nil || err.Error() != want {
				t.Errorf("error %q, want %q", err, want)
			}
		})
	}
}

func TestParserErrorIsEscaped(t *testing.T) {
	t.Parallel()
	got := yamlError("/a\x1b", errors.New("yaml: bad \"\x1b[2J\n\u202e\"")).Error()
	if want := `"/a\x1b": bad "\x1b[2J\n\u202e"`; got != want {
		t.Errorf("yamlError = %q, want %q", got, want)
	}
}

func TestFileErrorsQuoteThePath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "a\x1b[2J\nb")
	makeDirs(t, dir, FileName)
	configPath := filepath.Join(dir, FileName)
	c := Default()
	if err, want := c.readFile(configPath, "/home/user", "/work"), "read "+strconv.Quote(configPath)+": is a directory"; err == nil || err.Error() != want {
		t.Errorf("readFile error = %q, want %q", err, want)
	}
	if _, err := CreateWorkspaceConfig(dir, "x"); err == nil || err.Error() != "open "+strconv.Quote(configPath)+": file exists" {
		t.Errorf("CreateWorkspaceConfig error = %q, want the quoted path", err)
	}
}

func TestReadFileUnreadable(t *testing.T) {
	t.Parallel()
	c := Default()
	if err := c.readFile(t.TempDir(), "/home/user", "/work"); err == nil {
		t.Fatal("readFile of a directory succeeded, want error")
	}
}

func TestRead(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "u1", "u2", "w1")
	writeFile(t, filepath.Join(d.hostHomeDir, ".config", FileName), "base-image: fedora:41\nauto-update: false\nmounts: [u1, u2]\n")
	writeFile(t, filepath.Join(d.workspaceDir, FileName), "mounts: [w1]\n")
	c, err := Read(d.hostHomeDir, d.workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseImage.Name != "fedora:41" || c.AutoUpdate {
		t.Errorf("got %+v, want fedora:41 without auto update", c)
	}
	if got, want := mountSpecs(c, d.workspaceDir), []string{"u1", "u2", "w1"}; !slices.Equal(got, want) {
		t.Errorf("mount specs %q, want %q", got, want)
	}
	if got, want := c.Mounts[0].HostPath, filepath.Join(d.workspaceDir, "u1"); got != want {
		t.Errorf("user mount at %q, want %q", got, want)
	}
}

func TestReadTrustsOnlyTheUserFile(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.workspaceDir, "u", "w", "l")
	userConfigPath := filepath.Join(d.hostHomeDir, ".config", FileName)
	writeFile(t, userConfigPath, "mounts: [u]\n")
	if err := os.Symlink(userConfigPath, filepath.Join(d.workspaceDir, FileName)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(d.workspaceDir, LocalFileName), "mounts: [l]\n")
	c, err := Read(d.hostHomeDir, d.workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	for _, m := range c.Mounts {
		got = append(got, m.TrustedOrigin)
	}
	if want := []bool{true, false, false}; !slices.Equal(got, want) {
		t.Errorf("trusted origins = %v, want %v", got, want)
	}
}

func TestReadBaseImageOrigin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, userFile, sharedFile, localFile string
		wantName, wantFile                    string
		wantTrusted                           bool
	}{
		{"default", "", "", "", "node:lts-slim", "", true},
		{"user file", "base-image: user:1", "", "", "user:1", "user", true},
		{"shared file", "", "base-image: a:1", "", "a:1", "shared", false},
		{"local file", "", "mounts: []", "base-image: a:1", "a:1", "local", false},
		{"local file over shared file", "", "base-image: a:1", "base-image: b:1", "b:1", "local", false},
		{"local file without a base image", "", "base-image: a:1", "auto-update: false\nbase-image:", "a:1", "shared", false},
		{"both workspace files with one name", "", "base-image: a:1", "base-image: a:1", "a:1", "local", false},
		{"shared file over user file", "base-image: user:1", "base-image: a:1", "", "a:1", "shared", false},
		{"shared file repeats the default", "", "base-image: node:lts-slim", "", "node:lts-slim", "shared", true},
		{"shared file repeats the user file", "base-image: user:1", "base-image: user:1", "", "user:1", "shared", true},
		{"local file repeats the user file", "base-image: user:1", "base-image: a:1", "base-image: user:1", "user:1", "local", true},
		{"shared file goes back to the default", "base-image: user:1", "base-image: node:lts-slim", "", "node:lts-slim", "shared", true},
		{"almost the default", "", "base-image: 'node:lts-slim '", "", "node:lts-slim ", "shared", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t)
			paths := map[string]string{
				"user":   filepath.Join(d.hostHomeDir, ".config", FileName),
				"shared": filepath.Join(d.workspaceDir, FileName),
				"local":  filepath.Join(d.workspaceDir, LocalFileName),
			}
			writeFile(t, paths["user"], tt.userFile)
			writeFile(t, paths["shared"], tt.sharedFile)
			writeFile(t, paths["local"], tt.localFile)
			c, err := Read(d.hostHomeDir, d.workspaceDir)
			if err != nil {
				t.Fatal(err)
			}
			if want := (BaseImage{Name: tt.wantName, ConfigPath: paths[tt.wantFile], Trusted: tt.wantTrusted}); c.BaseImage != want {
				t.Errorf("base image = %+v, want %+v", c.BaseImage, want)
			}
		})
	}
}

func TestReadWorkspaceConfigWins(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	writeFile(t, filepath.Join(d.hostHomeDir, ".config", FileName), "base-image: user:1\n")
	workspaceConfigPath := filepath.Join(d.workspaceDir, ".config", FileName)
	writeFile(t, workspaceConfigPath, "base-image: workspace:1\nauto-update: false\n")
	c, err := Read(d.hostHomeDir, d.workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Config{BaseImage: BaseImage{Name: "workspace:1", ConfigPath: workspaceConfigPath}}); !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestReadLocalConfig(t *testing.T) {
	t.Parallel()
	const userText = "base-image: user:1\nmounts: [u]\n"
	const workspaceText = "base-image: workspace:1\nauto-update: false\nmounts: [w]\n"
	configDirFile := filepath.Join(".config", FileName)
	configDirLocalFile := filepath.Join(".config", LocalFileName)
	tests := []struct {
		name           string
		workspaceFiles map[string]string
		wantBaseImage  string
		wantAutoUpdate bool
		wantSpecs      []string
	}{
		{
			"overrides the workspace file",
			map[string]string{FileName: workspaceText, LocalFileName: "base-image: local:1\nauto-update: true\nmounts: [l]\n"},
			"local:1", true, []string{"u", "w", "l"},
		},
		{
			"keeps values that it does not set",
			map[string]string{FileName: workspaceText, LocalFileName: "mounts: [l]\n"},
			"workspace:1", false, []string{"u", "w", "l"},
		},
		{
			"next to the file in .config",
			map[string]string{configDirFile: workspaceText, configDirLocalFile: "base-image: local:1\nmounts: [l]\n"},
			"local:1", false, []string{"u", "w", "l"},
		},
		{
			"not next to the workspace file",
			map[string]string{FileName: workspaceText, configDirLocalFile: "base-image: local:1\n"},
			"workspace:1", false, []string{"u", "w"},
		},
		{
			"not next to the file in .config",
			map[string]string{configDirFile: workspaceText, LocalFileName: "base-image: local:1\n"},
			"workspace:1", false, []string{"u", "w"},
		},
		{
			"without a workspace file",
			map[string]string{LocalFileName: "base-image: local:1\n", configDirLocalFile: "base-image: local:2\n"},
			"user:1", true, []string{"u"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t)
			makeDirs(t, d.workspaceDir, "u", "w", "l")
			writeFile(t, filepath.Join(d.hostHomeDir, ".config", FileName), userText)
			for relPath, text := range tt.workspaceFiles {
				writeFile(t, filepath.Join(d.workspaceDir, relPath), text)
			}
			c, err := Read(d.hostHomeDir, d.workspaceDir)
			if err != nil {
				t.Fatal(err)
			}
			if c.BaseImage.Name != tt.wantBaseImage || c.AutoUpdate != tt.wantAutoUpdate {
				t.Errorf("got %+v, want base image %q and auto update %v", c, tt.wantBaseImage, tt.wantAutoUpdate)
			}
			if got := mountSpecs(c, d.workspaceDir); !slices.Equal(got, tt.wantSpecs) {
				t.Errorf("mount specs %q, want %q", got, tt.wantSpecs)
			}
		})
	}
}

func TestReadLocalConfigError(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	writeFile(t, filepath.Join(d.workspaceDir, FileName), "")
	localConfigPath := filepath.Join(d.workspaceDir, LocalFileName)
	writeFile(t, localConfigPath, "mounts: [missing]\n")
	_, err := Read(d.hostHomeDir, d.workspaceDir)
	if want := strconv.Quote(localConfigPath) + ": mount source \"missing\" does not exist"; err == nil || err.Error() != want {
		t.Errorf("error %v, want %q", err, want)
	}
}

func TestReadMissingFiles(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	c, err := Read(d.hostHomeDir, d.workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Errorf("got %+v, want %+v", c, Default())
	}
}

func TestReadErrors(t *testing.T) {
	t.Parallel()
	for _, configPathTemplate := range []string{filepath.Join("{home}", ".config", FileName), filepath.Join("{workspace}", FileName)} {
		t.Run(configPathTemplate, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t)
			configPath := strings.NewReplacer("{home}", d.hostHomeDir, "{workspace}", d.workspaceDir).Replace(configPathTemplate)
			writeFile(t, configPath, "mounts: [missing]\n")
			_, err := Read(d.hostHomeDir, d.workspaceDir)
			if want := strconv.Quote(configPath) + ": mount source \"missing\" does not exist"; err == nil || err.Error() != want {
				t.Errorf("error %v, want %q", err, want)
			}
		})
	}
}

func TestFindWorkspaceConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		filePaths []string
		relDirs   []string
		want      string
	}{
		{"none", nil, nil, ""},
		{"top", []string{FileName}, nil, FileName},
		{"config", []string{".config/" + FileName}, nil, ".config/" + FileName},
		{"both prefers top", []string{FileName, ".config/" + FileName}, nil, FileName},
		{"top is a dir", []string{".config/" + FileName}, []string{FileName}, ".config/" + FileName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			workspaceDir := t.TempDir()
			for _, f := range tt.filePaths {
				writeFile(t, filepath.Join(workspaceDir, f), "")
			}
			makeDirs(t, workspaceDir, tt.relDirs...)
			want := ""
			if tt.want != "" {
				want = filepath.Join(workspaceDir, tt.want)
			}
			if got := FindWorkspaceConfig(workspaceDir); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestTemplateReadsDefaults(t *testing.T) {
	t.Parallel()
	c := Default()
	c.BaseImage.Name = "other"
	if _, err := newTestDirs(t).readText(t, &c, string(template("node:lts-slim"))); err != nil {
		t.Fatalf("readFile: %v", err)
	}
	if c.BaseImage.Name != Default().BaseImage.Name || !c.AutoUpdate || c.Mounts != nil {
		t.Fatalf("got %+v, want the values of %+v", c, Default())
	}
}

func TestTemplateBaseImage(t *testing.T) {
	t.Parallel()
	for _, image := range []string{"registry.example/ubi9:latest", "true", "a: b", "#x", "'q'"} {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			c := Default()
			if _, err := newTestDirs(t).readText(t, &c, string(template(image))); err != nil {
				t.Fatalf("readFile: %v", err)
			}
			if c.BaseImage.Name != image {
				t.Fatalf("BaseImage = %q, want %q", c.BaseImage.Name, image)
			}
		})
	}
}

func TestTemplateExamplesRead(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t)
	makeDirs(t, d.hostHomeDir, "datasets")
	sharedDir := filepath.Join(d.workspaceDir, "shared")
	makeDirs(t, d.workspaceDir, "shared")
	text := string(template("node:lts-slim"))
	for _, example := range []string{"auto-update: true", "mounts:", "  - ~/datasets", "  - /srv/shared:/mnt/shared:rw"} {
		text = strings.Replace(text, "\n# "+example+"\n", "\n"+example+"\n", 1)
	}
	text = strings.Replace(text, "\n  - /srv/shared:", "\n  - "+sharedDir+":", 1)
	c := Default()
	if _, err := d.readText(t, &c, text); err != nil {
		t.Fatalf("readFile: %v", err)
	}
	if c.BaseImage.Name != "node:lts-slim" || !c.AutoUpdate {
		t.Errorf("got %+v, want the defaults", c)
	}
	want := []string{filepath.Join(d.hostHomeDir, "datasets"), "shared:/mnt/shared:rw"}
	if !slices.Equal(mountSpecs(c, d.workspaceDir), want) {
		t.Errorf("mount specs %q, want %q", mountSpecs(c, d.workspaceDir), want)
	}
}

func TestTemplateCommentedExamples(t *testing.T) {
	t.Parallel()
	text := string(template("node:lts-slim"))
	for _, want := range []string{
		"\n# auto-update: true\n",
		"\n# mounts:\n#   - ~/datasets\n#   - /srv/shared:/mnt/shared:rw\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("template lacks %q:\n%s", want, text)
		}
	}
}

func TestCreateWorkspaceConfig(t *testing.T) {
	t.Parallel()
	workspaceDir := t.TempDir()
	configPath, err := CreateWorkspaceConfig(workspaceDir, "fedora:41")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(workspaceDir, FileName); configPath != want {
		t.Errorf("path = %q, want %q", configPath, want)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(template("fedora:41")) {
		t.Errorf("file content:\n%s\nwant the template for fedora:41", data)
	}
}

func TestCreateWorkspaceConfigKeepsExistingFile(t *testing.T) {
	t.Parallel()
	workspaceDir := t.TempDir()
	configPath := filepath.Join(workspaceDir, FileName)
	writeFile(t, configPath, "old")
	_, err := CreateWorkspaceConfig(workspaceDir, "x")
	if want := "open " + strconv.Quote(configPath) + ": file exists"; err == nil || err.Error() != want {
		t.Errorf("CreateWorkspaceConfig error = %v, want %q", err, want)
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != "old" {
		t.Errorf("existing file changed: %q, %v", data, err)
	}
}

func TestCreateWorkspaceConfigFailsInMissingDir(t *testing.T) {
	t.Parallel()
	if _, err := CreateWorkspaceConfig(filepath.Join(t.TempDir(), "gone"), "x"); err == nil {
		t.Error("CreateWorkspaceConfig in a missing dir = nil, want an error")
	}
}
