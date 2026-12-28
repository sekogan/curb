// Package cli is the curb command line. It is the composition root of curb.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sekogan/curb/internal/approval"
	"github.com/sekogan/curb/internal/bindings"
	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/imagebuilder"
	"github.com/sekogan/curb/internal/mount"
	"github.com/sekogan/curb/internal/podman"
	"github.com/sekogan/curb/internal/tool"
	"github.com/sekogan/curb/internal/tool/claude"
	"github.com/sekogan/curb/internal/tool/copilot"
)

// programName is the name of the binary.
const programName = "curb"

// version is the version of curb.
const version = "2.1.0"

// app is one curb process.
// getenv returns the value of an environment variable, or "" when it is not set.
// podmanCommand is the podman command. A name without a slash is looked up on PATH.
// currentUser returns the name of the current user.
// isInteractive means that the user can read stderr and answer on stdin.
type app struct {
	getenv        func(string) string
	workDir       string
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	podmanCommand string
	currentUser   func() (string, error)
	registry      *tool.Registry
	log           *log.Logger
	waitForEnter  func()
	isInteractive bool
}

// options are the options in effect for one start.
// They merge the command line and the workspace configuration.
// givenWorkspaceDir is the path of the workspace as the user gave it. workspaceDir is its physical path.
type options struct {
	givenWorkspaceDir string
	workspaceDir      string
	baseImage         config.BaseImage
	autoUpdate        bool
	mounts            []mount.Mount
	rebuildLevel      imagebuilder.RebuildLevel
	noRun             bool
	args              []string
}

// Main runs curb with the command-line arguments args. It returns the exit code.
func Main(args []string) int {
	logger := newLogger(os.Stderr)
	workDir, err := os.Getwd()
	if err != nil {
		logError(logger, fmt.Errorf("cannot find the working directory: %w", err))
		return exitCode(err)
	}
	registry, err := newRegistry()
	if err != nil {
		logError(logger, err)
		return exitCode(err)
	}
	a := &app{
		getenv:        os.Getenv,
		workDir:       workDir,
		stdin:         os.Stdin,
		stdout:        os.Stdout,
		stderr:        os.Stderr,
		podmanCommand: "podman",
		currentUser:   currentUserName,
		registry:      registry,
		log:           logger,
		waitForEnter:  func() { waitForEnterKey(os.Stdin, logger) },
		isInteractive: isTerminal(os.Stdin) && isTerminal(os.Stderr),
	}
	return a.run(args)
}

// newRegistry returns the registry of all tools.
func newRegistry() (*tool.Registry, error) {
	return tool.NewRegistry(claude.Spec(), copilot.Spec())
}

// newLogger returns the logger of the messages to w. Each message gets the prefix "curb: ".
func newLogger(w io.Writer) *log.Logger {
	return log.New(w, programName+": ", 0)
}

// waitForEnterKey asks on l for Enter and reads one line from in.
// It does nothing when in is not a terminal.
// Ctrl+C during the wait ends curb.
func waitForEnterKey(in *os.File, l *log.Logger) {
	if !isTerminal(in) {
		return
	}
	l.Print("press Enter to go on")
	_, _ = bufio.NewReader(in).ReadString('\n')
}

// isTerminal reports whether f is a character device other than /dev/null.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}

// logError writes each line of err to l as one message.
func logError(l *log.Logger, err error) {
	for line := range strings.SplitSeq(err.Error(), "\n") {
		l.Print(line)
	}
}

// exitCode returns the exit code for err.
// An interrupted image step gives exitInterrupted. A failed podman command gives its own exit code.
// Any other error gives 1.
func exitCode(err error) int {
	if errors.Is(err, errInterrupted) {
		return exitInterrupted
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() > 0 {
		return exitErr.ExitCode()
	}
	return 1
}

// run runs curb with the command-line arguments args. It returns the exit code.
func (a *app) run(args []string) int {
	if err := a.runCommand(args); err != nil {
		a.printError(err)
		return exitCode(err)
	}
	return 0
}

// runCommand runs the command that args name.
func (a *app) runCommand(args []string) error {
	opts, err := parseCommandLine(args, a.workDir, a.registry.Names())
	if err != nil {
		return err
	}
	switch opts.command {
	case helpCommand:
		a.runHelpCommand()
	case versionCommand:
		a.runVersionCommand()
	case initCommand:
		return a.runInitCommand(opts.init)
	case toolCommand:
		return a.runToolCommand(opts.tool)
	}
	return nil
}

// runHelpCommand prints the usage text to stdout.
func (a *app) runHelpCommand() {
	writeUsage(a.stdout, a.registry)
}

// runVersionCommand prints the program name and the version to stdout.
func (a *app) runVersionCommand() {
	fmt.Fprintln(a.stdout, programName, version)
}

// runInitCommand runs the init command with opts in the working directory.
// It writes a new configuration file there. It prints the path of the new file to stderr.
func (a *app) runInitCommand(opts initOptions) error {
	if existingPath := config.FindWorkspaceConfig(a.workDir); existingPath != "" {
		return fmt.Errorf("'%s' already exists: delete it to reinitialize", existingPath)
	}
	configPath, err := config.CreateWorkspaceConfig(a.workDir, opts.baseImage)
	if err != nil {
		return err
	}
	a.log.Printf("created %s", configPath)
	return nil
}

// runToolCommand starts the tool opts.name with opts. The name must be in the registry.
// The options override the configuration files.
// It brings the images up to date and replaces curb with the container.
// A bad mount fails before any image work.
// curb then asks for the approval of a new base image. Without --no-run it also asks for new mounts.
// A path that changed during the image work fails before the container starts.
// Ctrl+C stops the image steps. It returns only on failure or for --no-run.
func (a *app) runToolCommand(opts toolOptions) error {
	t, _ := a.registry.Find(opts.name)
	hostHomeDir, err := hostHomeDir(a.getenv)
	if err != nil {
		return err
	}
	userName, err := a.currentUser()
	if err != nil {
		return err
	}
	workspaceConfig, err := config.Read(hostHomeDir, opts.workspaceDir)
	if err != nil {
		return err
	}
	o := mergeOptions(opts, workspaceConfig)
	containerHomeDir := containerHomeDir(userName)
	b := bindings.New(bindings.Config{
		ContainerHomeDir:  containerHomeDir,
		HostHomeDir:       hostHomeDir,
		WorkspaceDir:      o.workspaceDir,
		Mounts:            mount.RemoveDuplicates(o.mounts),
		RequiredHomePaths: t.RequiredPaths(),
		Getenv:            a.getenv,
	})
	protectedPaths := append(b.ProtectedPaths(), joinPaths(containerHomeDir, t.ProtectedPaths())...)
	if err := mount.CheckMounts(o.mounts, o.workspaceDir, protectedPaths); err != nil {
		return err
	}
	linkDirs, err := mount.LinkDirs(hostHomeDir)
	if err != nil {
		return err
	}
	homeMounts, err := mount.ResolveHomeSources(b.HomeMounts(), linkDirs)
	if err != nil {
		return err
	}
	stateDir := stateDir(a.getenv, hostHomeDir)
	approvalDir := filepath.Join(stateDir, "approvals")
	protectedHostPaths := append(config.ProtectedUserPaths(hostHomeDir), approvalDir)
	if err := checkPaths(o, homeMounts, linkDirs, protectedHostPaths); err != nil {
		return err
	}
	podmanPath, err := exec.LookPath(a.podmanCommand)
	if err != nil {
		return errors.New("cannot find podman on PATH")
	}
	if err := a.approveStart(approval.NewStore(approvalDir), o); err != nil {
		return err
	}
	builder := imagebuilder.New(imagebuilder.Config{
		Engine:       podman.CLI{BinPath: podmanPath},
		LockDir:      stateDir,
		BaseImage:    o.baseImage.Name,
		User:         userName,
		UID:          os.Getuid(),
		GID:          os.Getgid(),
		Tool:         t,
		RebuildLevel: o.rebuildLevel,
		AutoUpdate:   o.autoUpdate,
		Log:          a.log,
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	plan, err := builder.Plan(ctx)
	if err == nil {
		err = builder.Build(ctx, plan)
	}
	err = markInterrupted(ctx, err)
	stop()
	if err = a.handleImageBuildError(err, t.Name(), builder.ToolImageName(), o.noRun); err != nil {
		return err
	}
	if o.noRun {
		return nil
	}
	if err := t.CreateRequiredPaths(hostHomeDir); err != nil {
		return err
	}
	if err := checkPaths(o, homeMounts, linkDirs, protectedHostPaths); err != nil {
		return err
	}
	return podman.CLI{BinPath: podmanPath}.ExecRun(b.RunOptions(builder.ToolImageName(), homeMounts, o.args))
}

// checkPaths returns an error when the path of a mount goes through a symlink outside linkDirs.
// It also returns an error when the path of the workspace goes through a symlink inside the workspace.
// It also returns an error when the container could change one of protectedHostPaths.
// It also returns an error when a path no longer leads to its physical path in o or homeMounts.
func checkPaths(o options, homeMounts []mount.Mount, linkDirs, protectedHostPaths []string) error {
	if err := mount.CheckWorkspace(o.givenWorkspaceDir, o.workspaceDir); err != nil {
		return err
	}
	if err := mount.CheckSources(o.mounts, linkDirs); err != nil {
		return err
	}
	if err := mount.CheckHomeSources(homeMounts, linkDirs); err != nil {
		return err
	}
	return mount.CheckExposure(slices.Concat(o.mounts, homeMounts), o.workspaceDir, protectedHostPaths)
}

// hostHomeDir returns the home directory that $HOME names. It must be an absolute path.
// getenv reads the environment.
func hostHomeDir(getenv func(string) string) (string, error) {
	hostHomeDir := getenv("HOME")
	if hostHomeDir == "" {
		return "", errors.New("cannot find the home directory: $HOME is not set")
	}
	if !filepath.IsAbs(hostHomeDir) {
		return "", fmt.Errorf("cannot use the home directory %q: $HOME must be an absolute path", hostHomeDir)
	}
	return hostHomeDir, nil
}

// currentUserName returns the name of the current user.
func currentUserName() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("cannot find the user name: %w", err)
	}
	return u.Username, nil
}

// stateDirName is the name of the directory of curb in the state directory of the user.
const stateDirName = "curb2"

// stateDir returns the state directory of curb under the home directory hostHomeDir.
// It is $XDG_STATE_HOME/curb2, or ~/.local/state/curb2 when XDG_STATE_HOME is not set.
// It ignores a relative XDG_STATE_HOME, as the XDG specification demands.
// getenv reads the environment.
func stateDir(getenv func(string) string, hostHomeDir string) string {
	if userStateDir := getenv("XDG_STATE_HOME"); filepath.IsAbs(userStateDir) {
		return filepath.Join(userStateDir, stateDirName)
	}
	return filepath.Join(hostHomeDir, ".local", "state", stateDirName)
}

// mergeOptions returns the options in effect. An option on the command line wins.
// The mounts add up. The mounts of the configuration come first.
func mergeOptions(opts toolOptions, workspaceConfig config.Config) options {
	o := options{
		givenWorkspaceDir: opts.givenWorkspaceDir,
		workspaceDir:      opts.workspaceDir,
		baseImage:         workspaceConfig.BaseImage,
		autoUpdate:        workspaceConfig.AutoUpdate,
		mounts:            slices.Concat(workspaceConfig.Mounts, opts.mounts),
		rebuildLevel:      opts.rebuildLevel,
		noRun:             opts.noRun,
		args:              opts.args,
	}
	if opts.baseImage != "" {
		o.baseImage = config.BaseImage{Name: opts.baseImage, Trusted: true}
	}
	if opts.noAutoUpdate {
		o.autoUpdate = false
	}
	return o
}

// containerHomeDir returns the home of the container user.
func containerHomeDir(user string) string {
	return path.Join("/home", user)
}

// joinPaths returns each of relPaths joined with baseDir.
func joinPaths(baseDir string, relPaths []string) []string {
	paths := make([]string, 0, len(relPaths))
	for _, p := range relPaths {
		paths = append(paths, path.Join(baseDir, p))
	}
	return paths
}

// printError prints err to stderr. A usageError adds the usage text.
// An interrupted image step prints nothing.
func (a *app) printError(err error) {
	if errors.Is(err, errInterrupted) {
		return
	}
	logError(a.log, err)
	if _, ok := errors.AsType[usageError](err); ok {
		writeUsage(a.stderr, a.registry)
	}
}
