// Package cli is the curb command line. It is the composition root of curb.
package cli

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/tool"
	"github.com/sekogan/curb/internal/tool/claude"
	"github.com/sekogan/curb/internal/tool/copilot"
)

// programName is the name of the binary.
const programName = "curb"

// version is the version of curb.
const version = "2.0.0"

// app is one curb process.
type app struct {
	workDir  string
	stdout   io.Writer
	stderr   io.Writer
	registry *tool.Registry
	log      *log.Logger
}

// Main runs curb with the command-line arguments args. It returns the exit code.
func Main(args []string) int {
	logger := newLogger(os.Stderr)
	workDir, err := os.Getwd()
	if err != nil {
		logError(logger, fmt.Errorf("cannot find the working directory: %w", err))
		return 1
	}
	registry, err := newRegistry()
	if err != nil {
		logError(logger, err)
		return 1
	}
	a := &app{
		workDir:  workDir,
		stdout:   os.Stdout,
		stderr:   os.Stderr,
		registry: registry,
		log:      logger,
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

// logError writes err to l as one message.
func logError(l *log.Logger, err error) {
	l.Print(err)
}

// run runs curb with the command-line arguments args. It returns the exit code.
func (a *app) run(args []string) int {
	if err := a.runCommand(args); err != nil {
		a.printError(err)
		return 1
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

// printError prints err to stderr. A usageError adds the usage text.
func (a *app) printError(err error) {
	logError(a.log, err)
	if _, ok := errors.AsType[usageError](err); ok {
		writeUsage(a.stderr, a.registry)
	}
}
