package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/sekogan/curb/internal/bindings"
	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/imagebuilder"
	"github.com/sekogan/curb/internal/mount"
)

func TestParseCommandLineCommands(t *testing.T) {
	t.Parallel()
	workDir := physicalPath(t, t.TempDir())
	help := cliOptions{command: helpCommand}
	tests := []struct {
		name string
		args []string
		want cliOptions
	}{
		{"short help option", []string{"-h", "--bogus"}, help},
		{"long help option", []string{"--help", "claude"}, help},
		{"help word", []string{"help"}, help},
		{"help word before more words", []string{"help", "init", "--bogus"}, help},
		{"version option", []string{"--version", "--bogus"}, cliOptions{command: versionCommand}},
		{"init", []string{"init"}, cliOptions{command: initCommand, init: initOptions{baseImage: config.Default().BaseImage}}},
		{"init with base image", []string{"init", "-b", "x"}, cliOptions{command: initCommand, init: initOptions{baseImage: "x"}}},
		{"help option of init", []string{"init", "-b", "x", "-h"}, help},
		{"tool", []string{"copilot", "--no-run"}, cliOptions{command: toolCommand, tool: toolOptions{name: "copilot", workspaceDir: workDir, noRun: true}}},
		{"help option of a tool", []string{"claude", "--no-run", "-h", "--bogus"}, help},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseCommandLine(tt.args, workDir, []string{"claude", "copilot"})
			if err != nil {
				t.Fatalf("parseCommandLine(%q) error: %v", tt.args, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseCommandLine(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestParseCommandLineChecksToolBeforeOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		args    []string
		wantMsg string
	}{
		{"no tool", nil, "no tool specified"},
		{"unknown tool before a bad option", []string{"foo", "--bad"}, "unknown tool 'foo'"},
		{"unknown tool before help", []string{"foo", "-h"}, "unknown tool 'foo'"},
		{"option in place of a tool", []string{"--no-run", "claude"}, "unknown tool '--no-run'"},
		{"command type as a word", []string{"tool"}, "unknown tool 'tool'"},
		{"version without dashes", []string{"version"}, "unknown tool 'version'"},
		{"version option of a known tool", []string{"claude", "--version"}, "unknown option: --version"},
		{"bad option of a known tool", []string{"claude", "--bad", "-C", "missing"}, "unknown option: --bad"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseCommandLine(tt.args, t.TempDir(), []string{"claude"})
			if err == nil || err.Error() != tt.wantMsg {
				t.Errorf("parseCommandLine(%q) error = %v, want %q", tt.args, err, tt.wantMsg)
			}
		})
	}
	if _, err := parseCommandLine(nil, t.TempDir(), nil); !errors.Is(err, errNoTool) {
		t.Errorf("parseCommandLine(nil) error = %v, want errNoTool", err)
	}
	_, err := parseCommandLine([]string{"foo"}, t.TempDir(), nil)
	if _, ok := errors.AsType[usageError](err); ok {
		t.Errorf("parseCommandLine(foo) error %v is a usage error", err)
	}
}

func TestInitCommandLineErrors(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	tests := []struct {
		name string
		args []string
		want runResult
	}{
		{"help", []string{"init", "-h"}, runResult{0, usage, ""}},
		{"long help after image", []string{"init", "-b", "x", "--help"}, runResult{0, usage, ""}},
		{"missing image", []string{"init", "-b"}, runResult{1, "", "curb: --base-image requires an argument\n" + usage}},
		{"empty image", []string{"init", "--base-image", ""}, runResult{1, "", "curb: --base-image requires an argument\n" + usage}},
		{"unknown option", []string{"init", "--no-run", "-h"}, runResult{1, "", "curb: unknown option for 'init': --no-run\n" + usage}},
		{"double dash", []string{"init", "--"}, runResult{1, "", "curb: unknown option for 'init': --\n" + usage}},
		{"stray argument", []string{"init", "claude"}, runResult{1, "", "curb: unexpected argument for 'init': claude\n" + usage}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			got := runInDir(t, workDir, tt.args...)
			if got != tt.want {
				t.Errorf("run(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
			if found := config.FindWorkspaceConfigs(workDir); len(found) > 0 {
				t.Errorf("init wrote %q", found)
			}
		})
	}
}

func TestParseToolOptionsValues(t *testing.T) {
	t.Parallel()
	startDir := physicalPath(t, t.TempDir())
	makeDirs(t, startDir, "a/b", "c", "x", "y")
	xDir := filepath.Join(startDir, "x")
	yDir := filepath.Join(startDir, "y")
	tests := []struct {
		name string
		args []string
		want toolOptions
	}{
		{"none", nil, toolOptions{workspaceDir: startDir}},
		{"chained -C", []string{"-C", "a", "--directory", "b"}, toolOptions{workspaceDir: filepath.Join(startDir, "a", "b")}},
		{"-C back up", []string{"-C", "a/b", "-C", "../../c"}, toolOptions{workspaceDir: filepath.Join(startDir, "c")}},
		{"absolute -C", []string{"-C", "a", "-C", filepath.Join(startDir, "c")}, toolOptions{workspaceDir: filepath.Join(startDir, "c")}},
		{"-C after other options", []string{"--no-run", "-C", "c"}, toolOptions{workspaceDir: filepath.Join(startDir, "c"), noRun: true}},
		{"later base image wins", []string{"-b", "fedora:41", "--base-image", "ubuntu:24.04"}, toolOptions{workspaceDir: startDir, baseImage: "ubuntu:24.04"}},
		{
			"mounts in order", []string{"-m", "x", "--mount", "y:/y:rw"},
			toolOptions{workspaceDir: startDir, mounts: []mount.Mount{
				{HostPath: xDir, ContainerPath: xDir, Relabel: true, TrustedOrigin: true},
				{HostPath: yDir, ContainerPath: "/y", RW: true, Relabel: true, TrustedOrigin: true},
			}},
		},
		{
			"mounts against the final workspace", []string{"-m", "b", "-C", "a"},
			toolOptions{workspaceDir: filepath.Join(startDir, "a"), mounts: []mount.Mount{
				{HostPath: filepath.Join(startDir, "a", "b"), ContainerPath: filepath.Join(startDir, "a", "b"), Relabel: true, TrustedOrigin: true},
			}},
		},
		{"variables in order", []string{"-e", "B=1", "--env", "A=2", "-e", "C"}, toolOptions{workspaceDir: startDir, env: []string{"B=1", "A=2", "C"}}},
		{"repeated variable", []string{"-e", "A=1", "-e", "A", "-e", "A=1"}, toolOptions{workspaceDir: startDir, env: []string{"A=1", "A", "A=1"}}},
		{"variable values", []string{"-e", "A=", "-e", "B=x=y", "-e", "C=*", "-e", "D*=x"}, toolOptions{workspaceDir: startDir, env: []string{"A=", "B=x=y", "C=*", "D*=x"}}},
		{"parts off", []string{"-o", "no-ssh-agent,no-git-config", "--option", "no-editor", "-o", "no-sudo"}, toolOptions{workspaceDir: startDir, disabled: bindings.Disabled{SSHAgent: true, GitConfig: true, Editor: true, Sudo: true}}},
		{"parts on", []string{"-o", "ssh-agent,git-config,editor,sudo"}, toolOptions{workspaceDir: startDir}},
		{"later part wins in a list", []string{"-o", "no-sudo,sudo,editor,no-editor"}, toolOptions{workspaceDir: startDir, disabled: bindings.Disabled{Editor: true}}},
		{"later part wins across options", []string{"-o", "no-sudo,editor", "-o", "sudo,no-editor"}, toolOptions{workspaceDir: startDir, disabled: bindings.Disabled{Editor: true}}},
		{"rebuild alone", []string{"--rebuild"}, toolOptions{workspaceDir: startDir, rebuildLevel: imagebuilder.RebuildTool}},
		{"rebuild curb", []string{"--rebuild=curb"}, toolOptions{workspaceDir: startDir, rebuildLevel: imagebuilder.RebuildCommon}},
		{"rebuild base", []string{"--rebuild=base"}, toolOptions{workspaceDir: startDir, rebuildLevel: imagebuilder.RebuildBase}},
		{"later rebuild wins", []string{"--rebuild=base", "--rebuild"}, toolOptions{workspaceDir: startDir, rebuildLevel: imagebuilder.RebuildTool}},
		{"empty rebuild level", []string{"--rebuild=tool", "--rebuild="}, toolOptions{workspaceDir: startDir}},
		{"flags", []string{"--no-run", "--no-auto-update"}, toolOptions{workspaceDir: startDir, noRun: true, noAutoUpdate: true}},
		{"tool args", []string{"--no-run", "--", "-h", "--", "x"}, toolOptions{workspaceDir: startDir, noRun: true, args: []string{"-h", "--", "x"}}},
		{"empty tool args", []string{"--"}, toolOptions{workspaceDir: startDir, args: []string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"demo"}, tt.args...)
			got, err := parseCommandLine(args, startDir, []string{"demo"})
			if err != nil {
				t.Fatalf("parseCommandLine(%q) error: %v", args, err)
			}
			want := cliOptions{command: toolCommand, tool: tt.want}
			want.tool.name = "demo"
			if !reflect.DeepEqual(got, want) {
				t.Errorf("parseCommandLine(%q) = %+v, want %+v", args, got, want)
			}
		})
	}
}

func TestParseToolOptionsDirectoryErrors(t *testing.T) {
	t.Parallel()
	startDir := t.TempDir()
	filePath := filepath.Join(startDir, "file")
	if err := os.WriteFile(filePath, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		args    []string
		wantMsg string
		wantErr error
	}{
		{"missing", []string{"-C", "missing"}, "-C missing: no such file or directory", fs.ErrNotExist},
		{"missing after a valid -C", []string{"-C", ".", "-C", "nope/deeper"}, "-C nope/deeper: no such file or directory", syscall.ENOENT},
		{"a file", []string{"-C", "file"}, "-C file: not a directory", syscall.ENOTDIR},
		{"inside a file", []string{"-C", "file/x"}, "-C file/x: not a directory", syscall.ENOTDIR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := append(append([]string{"demo"}, tt.args...), "--bogus")
			_, err := parseCommandLine(args, startDir, []string{"demo"})
			if err == nil || err.Error() != tt.wantMsg {
				t.Fatalf("parseCommandLine(%q) error = %v, want %q", args, err, tt.wantMsg)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("error %v does not wrap %v", err, tt.wantErr)
			}
			if _, ok := errors.AsType[usageError](err); ok {
				t.Errorf("error %v is a usage error", err)
			}
		})
	}
}

func TestParseToolOptionsSwitchErrors(t *testing.T) {
	t.Parallel()
	const expected = " for --option: expected NAME or no-NAME with NAME one of ssh-agent, git-config, editor, sudo"
	tests := []struct {
		name    string
		args    []string
		wantMsg string
	}{
		{"missing", []string{"-o"}, "--option requires an argument"},
		{"empty", []string{"--option", ""}, "--option requires an argument"},
		{"unknown", []string{"-o", "foo"}, "unknown name 'foo'" + expected},
		{"unknown after a known one", []string{"-o", "sudo,no-foo"}, "unknown name 'no-foo'" + expected},
		{"unknown with a value", []string{"-o", "foo=1"}, "unknown name 'foo'" + expected},
		{"double no", []string{"-o", "no-no-sudo"}, "unknown name 'no-no-sudo'" + expected},
		{"no without a dash", []string{"-o", "nosudo"}, "unknown name 'nosudo'" + expected},
		{"upper case", []string{"-o", "SUDO"}, "unknown name 'SUDO'" + expected},
		{"space in the list", []string{"-o", "sudo, editor"}, "unknown name ' editor'" + expected},
		{"empty first item", []string{"-o", ",sudo"}, "--option does not accept an empty name"},
		{"empty middle item", []string{"-o", "sudo,,editor"}, "--option does not accept an empty name"},
		{"empty last item", []string{"-o", "sudo,"}, "--option does not accept an empty name"},
		{"value", []string{"-o", "sudo=1"}, "--option sudo does not accept a value"},
		{"empty value", []string{"-o", "no-sudo="}, "--option no-sudo does not accept a value"},
		{"another option in place of the list", []string{"-o", "--no-run"}, "--option does not accept a name that starts with '-'"},
		{"list after an equals sign", []string{"--option=no-sudo"}, "--option requires a space before the name"},
		{"list without a space", []string{"-ono-sudo"}, "--option requires a space before the name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"demo"}, tt.args...)
			_, err := parseCommandLine(args, t.TempDir(), []string{"demo"})
			if err == nil || err.Error() != tt.wantMsg {
				t.Fatalf("parseCommandLine(%q) error = %v, want %q", args, err, tt.wantMsg)
			}
			if _, ok := errors.AsType[usageError](err); !ok {
				t.Errorf("error %v is not a usage error", err)
			}
		})
	}
}

func TestUsageListsSwitches(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	for _, s := range commonSwitches {
		if !strings.Contains(usage, "\n                               "+s.name+" ") {
			t.Errorf("usage text lacks the switch %q", s.name)
		}
	}
}

func TestParseRebuildLevel(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]imagebuilder.RebuildLevel{"": imagebuilder.NoRebuild, "tool": imagebuilder.RebuildTool, "curb": imagebuilder.RebuildCommon, "base": imagebuilder.RebuildBase} {
		got, err := parseRebuildLevel(name)
		if err != nil || got != want {
			t.Errorf("parseRebuildLevel(%q) = %v, %v, want %v", name, got, err, want)
		}
	}
	_, err := parseRebuildLevel("TOOL")
	if _, ok := errors.AsType[usageError](err); !ok {
		t.Errorf("parseRebuildLevel(TOOL) error = %v, want a usage error", err)
	}
}

func TestUsageListsRegisteredTools(t *testing.T) {
	t.Parallel()
	usage := usageText(t)
	for _, want := range []string{
		"Tools: claude, copilot\n",
		"curb TOOL [OPTIONS] [-- TOOL_ARGS...]",
		"curb init",
		"-C, --directory DIR",
		"-b, --base-image IMAGE",
		"-m, --mount SPEC",
		"-e, --env NAME[=VALUE]",
		"-o, --option LIST",
		"--rebuild[=LEVEL]",
		"--no-run",
		"--no-auto-update",
		"-h, --help",
		"(default: node:lts-slim)",
		"~/.config/curb.yaml",
		"then from curb.yaml and\ncurb.local.yaml in the workspace directory.",
		"If neither of the two exists\nthere, both are read from .config in the workspace directory instead.",
		"The files are YAML with the keys base-image, auto-update",
		"The mounts of all files add up.",
		"curb asks before it uses a new mount from a workspace file.",
		"Asks nothing.",
		"relabelled for SELinux",
		"Arguments after -- go to the tool",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage text lacks %q", want)
		}
	}
	if strings.Contains(usage, "%!") {
		t.Errorf("usage text has a format error:\n%s", usage)
	}
}
