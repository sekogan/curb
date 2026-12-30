package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sekogan/curb/internal/bindings"
	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/imagebuilder"
	"github.com/sekogan/curb/internal/mount"
	"github.com/sekogan/curb/internal/tool"
)

// command is what the command line asks for.
type command string

const (
	helpCommand    command = "help"
	versionCommand command = "version"
	initCommand    command = "init"
	toolCommand    command = "tool"
)

// usageError is a wrong use of the command line.
type usageError string

func (e usageError) Error() string { return string(e) }

// errNoTool means that the command line names no tool.
var errNoTool error = usageError("no tool specified")

// cliOptions are the parsed command line.
type cliOptions struct {
	command command
	init    initOptions
	tool    toolOptions
}

// initOptions are the options of the init command.
type initOptions struct {
	baseImage string
}

// toolOptions are the options of a tool start.
// workspaceDir is the physical path of the workspace.
// env holds the container variables in order. Each one is NAME or NAME=VALUE.
type toolOptions struct {
	name         string
	workspaceDir string
	baseImage    string
	mounts       []mount.Mount
	env          []string
	disabled     bindings.Disabled
	rebuildLevel imagebuilder.RebuildLevel
	noRun        bool
	noAutoUpdate bool
	args         []string
}

// parseCommandLine parses args, the command line after the program name.
// workDir is the working directory. toolNames are the known tools.
// A help option or "help" as the first word gives the help command.
// "--version" as the first word gives the version command.
// "init" as the first word gives the init command.
// Any other first word gives the tool command. It must be one of toolNames.
// A help option among the options of a command gives the help command.
// It returns errNoTool for empty args. An unknown tool fails before any option is read.
func parseCommandLine(args []string, workDir string, toolNames []string) (cliOptions, error) {
	if len(args) == 0 {
		return cliOptions{}, errNoTool
	}
	first, rest := args[0], args[1:]
	switch {
	case isHelpOption(first) || first == string(helpCommand):
		return cliOptions{command: helpCommand}, nil
	case first == "--version":
		return cliOptions{command: versionCommand}, nil
	case first == string(initCommand):
		return parseInitOptions(rest)
	case !slices.Contains(toolNames, first):
		return cliOptions{}, fmt.Errorf("unknown tool '%s'", first)
	default:
		return parseToolOptions(first, rest, workDir)
	}
}

// parseInitOptions parses the options of the init command in order.
// A help option gives the help command.
func parseInitOptions(args []string) (cliOptions, error) {
	o := initOptions{baseImage: config.Default().BaseImage}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case longOptionName(arg) == "--base-image":
			value, err := takeOptionValue(args, &i)
			if err != nil {
				return cliOptions{}, err
			}
			o.baseImage = value
		case isHelpOption(arg):
			return cliOptions{command: helpCommand}, nil
		case strings.HasPrefix(arg, "-"):
			return cliOptions{}, usageError("unknown option for 'init': " + arg)
		default:
			return cliOptions{}, usageError("unexpected argument for 'init': " + arg)
		}
	}
	return cliOptions{command: initCommand, init: o}, nil
}

// parseToolOptions parses the options of the tool command of the tool name.
// Each -C joins its value to the directory so far. The first directory is workDir.
// Each -C must name a directory.
// The workspace is the physical path of the last directory.
// A relative mount source is relative to the workspace.
// A help option gives the help command.
func parseToolOptions(name string, args []string, workDir string) (cliOptions, error) {
	o := toolOptions{name: name}
	selectedDir := workDir
	level := ""
	var specs []string
loop:
	for i := 0; i < len(args); i++ {
		switch longOptionName(args[i]) {
		case "--directory":
			optionDir, err := takeOptionValue(args, &i)
			if err == nil {
				selectedDir, err = joinExistingDir(selectedDir, optionDir)
			}
			if err != nil {
				return cliOptions{}, err
			}
		case "--base-image":
			value, err := takeOptionValue(args, &i)
			if err != nil {
				return cliOptions{}, err
			}
			o.baseImage = value
		case "--mount":
			value, err := takeOptionValue(args, &i)
			if err != nil {
				return cliOptions{}, err
			}
			specs = append(specs, value)
		case "--env":
			value, err := takeOptionValue(args, &i)
			if err == nil {
				err = checkEnvSpec(value)
			}
			if err != nil {
				return cliOptions{}, err
			}
			o.env = append(o.env, value)
		case "--option":
			value, err := takeOptionValue(args, &i)
			if err == nil {
				err = applySwitches(value, &o.disabled)
			}
			if err != nil {
				return cliOptions{}, err
			}
		case "--rebuild":
			level = "tool"
		case "--no-run":
			o.noRun = true
		case "--no-auto-update":
			o.noAutoUpdate = true
		case "--help":
			return cliOptions{command: helpCommand}, nil
		case "--":
			o.args = args[i+1:]
			break loop
		default:
			arg := args[i]
			if value, ok := strings.CutPrefix(arg, "--rebuild="); ok {
				level = value
				continue
			}
			if strings.HasPrefix(arg, "--env=") || strings.HasPrefix(arg, "-e") {
				return cliOptions{}, usageError("--env requires a space before the variable")
			}
			if strings.HasPrefix(arg, "--option=") || strings.HasPrefix(arg, "-o") {
				return cliOptions{}, usageError("--option requires a space before the name")
			}
			if strings.HasPrefix(arg, "-") {
				return cliOptions{}, usageError("unknown option: " + arg)
			}
			return cliOptions{}, usageError("unexpected argument: " + arg)
		}
	}
	var err error
	if o.rebuildLevel, err = parseRebuildLevel(level); err != nil {
		return cliOptions{}, err
	}
	if o.workspaceDir, err = filepath.EvalSymlinks(selectedDir); err != nil {
		return cliOptions{}, err
	}
	for _, spec := range specs {
		m, err := mount.ParseSpec(spec, o.workspaceDir)
		if err != nil {
			return cliOptions{}, err
		}
		m.TrustedOrigin = true
		o.mounts = append(o.mounts, m)
	}
	return cliOptions{command: toolCommand, tool: o}, nil
}

func isHelpOption(arg string) bool {
	return longOptionName(arg) == "--help"
}

func longOptionName(option string) string {
	switch option {
	case "-C":
		return "--directory"
	case "-b":
		return "--base-image"
	case "-m":
		return "--mount"
	case "-e":
		return "--env"
	case "-o":
		return "--option"
	case "-h":
		return "--help"
	}
	return option
}

// takeOptionValue returns the value of the option at args[*i] and moves *i to it.
// An empty or missing value is a usage error.
func takeOptionValue(args []string, i *int) (string, error) {
	if *i+1 == len(args) || args[*i+1] == "" {
		return "", usageError(longOptionName(args[*i]) + " requires an argument")
	}
	*i++
	return args[*i], nil
}

// checkEnvSpec checks spec, a container variable in the form NAME or NAME=VALUE.
// An empty NAME is a usage error. So is a NAME that starts with "-".
// So is a pattern of host variables such as "NAME*".
// The error does not show spec, because it may hold a secret.
func checkEnvSpec(spec string) error {
	name, _, hasValue := strings.Cut(spec, "=")
	if name == "" {
		return usageError("--env requires a variable name before '='")
	}
	if strings.HasPrefix(name, "-") {
		return usageError("--env does not accept a name that starts with '-'")
	}
	if !hasValue && strings.HasSuffix(name, "*") {
		return usageError("--env does not accept a name that ends in '*': name each variable")
	}
	return nil
}

// commonSwitches are the switches of --option that every tool has.
// disabled returns the field that holds the state of the switch.
var commonSwitches = []struct {
	name     string
	disabled func(*bindings.Disabled) *bool
}{
	{"ssh-agent", func(d *bindings.Disabled) *bool { return &d.SSHAgent }},
	{"git-config", func(d *bindings.Disabled) *bool { return &d.GitConfig }},
	{"editor", func(d *bindings.Disabled) *bool { return &d.Editor }},
	{"sudo", func(d *bindings.Disabled) *bool { return &d.Sudo }},
}

// applySwitches applies list, a comma-separated value of --option, to disabled in order.
// The item NAME turns a switch on. The item no-NAME turns it off.
// An empty item, an unknown name and a switch with a value are usage errors.
func applySwitches(list string, disabled *bindings.Disabled) error {
	for item := range strings.SplitSeq(list, ",") {
		if err := applySwitch(item, disabled); err != nil {
			return err
		}
	}
	return nil
}

func applySwitch(item string, disabled *bindings.Disabled) error {
	if item == "" {
		return usageError("--option does not accept an empty name")
	}
	if strings.HasPrefix(item, "-") {
		return usageError("--option does not accept a name that starts with '-'")
	}
	name, _, hasValue := strings.Cut(item, "=")
	names := make([]string, 0, len(commonSwitches))
	for _, s := range commonSwitches {
		if name == s.name || name == "no-"+s.name {
			if hasValue {
				return usageError(fmt.Sprintf("--option %s does not accept a value", name))
			}
			*s.disabled(disabled) = name != s.name
			return nil
		}
		names = append(names, s.name)
	}
	return usageError(fmt.Sprintf("unknown name '%s' for --option: expected NAME or no-NAME with NAME one of %s", name, strings.Join(names, ", ")))
}

// joinExistingDir joins optionDir to baseDir. The result must be an existing directory.
// The error names optionDir and wraps the OS error.
func joinExistingDir(baseDir, optionDir string) (string, error) {
	joinedDir := optionDir
	if !filepath.IsAbs(optionDir) {
		joinedDir = filepath.Join(baseDir, optionDir)
	}
	info, err := os.Stat(joinedDir)
	if err != nil {
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
			err = pathErr.Err
		}
		return baseDir, fmt.Errorf("-C %s: %w", optionDir, err)
	}
	if !info.IsDir() {
		return baseDir, fmt.Errorf("-C %s: %w", optionDir, syscall.ENOTDIR)
	}
	return joinedDir, nil
}

// parseRebuildLevel turns a rebuild level name into a level. "" means no rebuild.
func parseRebuildLevel(name string) (imagebuilder.RebuildLevel, error) {
	switch name {
	case "":
		return imagebuilder.NoRebuild, nil
	case "tool":
		return imagebuilder.RebuildTool, nil
	case "curb":
		return imagebuilder.RebuildCommon, nil
	case "base":
		return imagebuilder.RebuildBase, nil
	}
	return imagebuilder.NoRebuild, usageError(fmt.Sprintf("invalid rebuild level '%s': expected tool, curb or base", name))
}

// writeUsage writes the usage text with the tool names of registry to w.
func writeUsage(w io.Writer, registry *tool.Registry) {
	fmt.Fprintf(w, usageFormat, strings.Join(registry.Names(), ", "), config.FileName, config.Default().BaseImage, config.LocalFileName)
}

const usageFormat = `Usage: curb TOOL [OPTIONS] [-- TOOL_ARGS...]
       curb init [-b IMAGE]
       curb help
       curb --version

Run TOOL in an isolated podman container. The container mounts the current
directory, or the directory given by -C, at the same path in the container.

Tools: %[1]s

curb builds the container image at the first start. At each start it checks
for a new release of the tool. It rebuilds the tool layer when there is one.
It also rebuilds the images when their Dockerfiles in curb have changed.

Commands:
  help    Show this help message.
  init    Write %[2]s in the current directory.
          Fails if %[2]s or %[4]s already exists there
          or in .config.
    -b, --base-image IMAGE     Base image to write into the file
                               (default: %[3]s)

Configuration is read from ~/.config/%[2]s, then from %[2]s and
%[4]s in the workspace directory. If neither of the two exists
there, both are read from .config in the workspace directory instead. Each
file is optional. Later files take precedence over earlier ones.
The files are YAML with the keys base-image, auto-update and mounts.
The mounts of all files add up. Options take precedence over all files.
curb asks before it uses a new mount from a workspace file.

Options:
  -C, --directory DIR        Use DIR as the workspace. A relative DIR is
                             relative to the previous -C.
  -b, --base-image IMAGE     Base image to build the tool on
                             (default: %[3]s). It must be
                             Debian/Ubuntu (apt-get) or RHEL/Fedora/UBI (dnf)
                             compatible. Each distinct base image gets its own
                             cached image.
  -m, --mount SPEC           Mount an extra host path into the container.
                             SPEC is SRC[:DEST][:ro|rw]. DEST defaults to
                             the physical path of SRC. The mode defaults to
                             ro (read-only). May be repeated. Adds to the
                             mounts from the configuration files.
                             Mounts are relabelled for SELinux. Do not mount
                             shared system directories.
  -e, --env NAME[=VALUE]     Set a variable in the container. Without =VALUE
                             the value comes from the host. A variable that
                             the host does not set is skipped. May be
                             repeated. The last value of a name wins, also
                             over a value that curb sets. Other users of the
                             host may see VALUE in the process list.
  -o, --option LIST          Turn parts of the container on or off. LIST is
                             a comma-separated list. NAME turns a part on and
                             no-NAME turns it off. All parts are on by
                             default. May be repeated. The last one wins.
                             A part that the host lacks is skipped.
                               ssh-agent   the SSH agent of the host
                               git-config  the git configuration of the host
                               editor      the variable EDITOR of the host
                               sudo        the use of sudo in the container
  --rebuild[=LEVEL]          Rebuild the image without cache, from LEVEL up:
                               tool  the tool only (default)
                               curb  everything curb adds to the base image
                               base  pull the base image, then rebuild
                                     everything
  --no-run                   Build missing images and images with a changed
                             Dockerfile. Update the tool layer unless the
                             update is off. With --rebuild,
                             rebuild instead. Then exit without starting
                             the tool. Exit non-zero if the check or the
                             update failed. Asks nothing.
                             Arguments after -- are ignored.
  --no-auto-update           Do not check for a new release of the tool
                             (default: check at each start). Images with a
                             changed Dockerfile still get rebuilt.
  -h, --help                 Show this help message
  --version                  Show the version (only as the first argument)

Arguments after -- go to the tool inside the container unchanged.
`
