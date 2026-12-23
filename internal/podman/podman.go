// Package podman runs the podman command.
package podman

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const stopDelay = 30 * time.Second

// BuildOptions describe one podman build. Dockerfile is the text of the Dockerfile.
// The build context holds only the Dockerfile.
type BuildOptions struct {
	Tag, Dockerfile string
	Args            []string // KEY=VALUE
	Labels          []string // KEY=VALUE
	NoCache, Pull   bool
}

// CLI runs the podman binary at BinPath. A failed command wraps *exec.ExitError.
// When ctx ends during a command, CLI sends SIGINT to podman.
// podman then has 30 seconds to stop before it is killed.
type CLI struct{ BinPath string }

// ImageExists reports whether the image exists.
func (c CLI) ImageExists(ctx context.Context, image string) (bool, error) {
	_, err := c.output(ctx, existsArgs(image))
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// ReadImageLabel reads the value of the label key of the image.
func (c CLI) ReadImageLabel(ctx context.Context, image, key string) (string, error) {
	out, err := c.output(ctx, labelArgs(image, key))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}

// ReadImageID reads the ID of the image.
func (c CLI) ReadImageID(ctx context.Context, image string) (string, error) {
	out, err := c.output(ctx, idArgs(image))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}

// BuildImage builds the image that b describes.
// The build output goes to the stdout and stderr of the process.
func (c CLI) BuildImage(ctx context.Context, b BuildOptions) error {
	contextDir, err := os.MkdirTemp("", "curb2-build-")
	if err != nil {
		return fmt.Errorf("cannot create the build context: %w", err)
	}
	defer os.RemoveAll(contextDir)
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(b.Dockerfile), 0o644); err != nil {
		return fmt.Errorf("cannot write the Dockerfile: %w", err)
	}
	cmd := c.command(ctx, buildArgs(b, contextDir))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("podman build of %s: %w", b.Tag, err)
	}
	return nil
}

// PruneImages removes the untagged images that carry the label.
func (c CLI) PruneImages(ctx context.Context, label string) error {
	_, err := c.output(ctx, pruneArgs(label))
	return err
}

func existsArgs(image string) []string {
	return []string{"image", "exists", image}
}

func labelArgs(image, key string) []string {
	return []string{"image", "inspect", "--format", fmt.Sprintf("{{index .Labels %q}}", key), image}
}

func idArgs(image string) []string {
	return []string{"image", "inspect", "--format", "{{.ID}}", image}
}

func buildArgs(b BuildOptions, contextDir string) []string {
	args := []string{"build"}
	if b.NoCache {
		args = append(args, "--no-cache")
	}
	if b.Pull {
		args = append(args, "--pull=always")
	}
	for _, arg := range b.Args {
		args = append(args, "--build-arg", arg)
	}
	for _, label := range b.Labels {
		args = append(args, "--label", label)
	}
	return append(args, "-f", filepath.Join(contextDir, "Dockerfile"), "-t", b.Tag, contextDir)
}

func pruneArgs(label string) []string {
	return []string{"image", "prune", "-f", "--filter", "label=" + label}
}

func (c CLI) command(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.BinPath, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = stopDelay
	return cmd
}

func (c CLI) output(ctx context.Context, args []string) (string, error) {
	cmd := c.command(ctx, args)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		name := "podman " + strings.Join(args, " ")
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return stdout.String(), nil
}
