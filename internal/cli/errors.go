package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/sekogan/curb/internal/imagebuilder"
)

// errInterrupted marks an image step that Ctrl+C stopped.
var errInterrupted = errors.New("interrupted")

// exitInterrupted is the exit code after Ctrl+C stopped a first or forced build.
const exitInterrupted = 130

// markInterrupted wraps err in errInterrupted when ctx has ended.
func markInterrupted(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("%w: %w", errInterrupted, err)
	}
	return err
}

// handleImageBuildError handles err, the result of the image steps of the tool toolName.
// imageName is the name of the tool image.
// It returns nil when the start goes on and an error when curb must exit.
// A failed update is an UpdateCheckError or an UpdateError in the chain of err.
// Any other error comes back unchanged.
// For a failed update it logs the cause.
// It skips the cause after Ctrl+C or when podman has already shown it.
// With noRun the line about the failed update comes back as the error.
// Otherwise it logs that line and waits for Enter unless Ctrl+C stopped the update.
// Then it returns nil.
func (a *app) handleImageBuildError(err error, toolName, imageName string, noRun bool) error {
	if err == nil || !isUpdateFailure(err) {
		return err
	}
	interrupted := errors.Is(err, errInterrupted)
	if !interrupted && !shownByPodman(err) {
		logError(a.log, err)
	}
	failure, fallback := failedUpdateMessage(err, interrupted, toolName, imageName)
	if noRun {
		return errors.New(failure)
	}
	a.log.Printf("%s, %s", failure, fallback)
	if !interrupted {
		a.waitForEnter()
	}
	return nil
}

// isUpdateFailure reports whether err is a failed check or a failed update of a tool image that exists.
func isUpdateFailure(err error) bool {
	_, isCheck := errors.AsType[imagebuilder.UpdateCheckError](err)
	_, isUpdate := errors.AsType[imagebuilder.UpdateError](err)
	return isCheck || isUpdate
}

// shownByPodman reports whether err is a failed podman build.
// Its output already went to the terminal.
func shownByPodman(err error) bool {
	_, isBuild := errors.AsType[imagebuilder.BuildError](err)
	_, isExit := errors.AsType[*exec.ExitError](err)
	return isBuild && isExit
}

// failedUpdateMessage returns the line for the failed update err of the tool toolName and its image imageName.
// failure says what failed. fallback says how the start goes on.
func failedUpdateMessage(err error, interrupted bool, toolName, imageName string) (failure, fallback string) {
	_, isCheck := errors.AsType[imagebuilder.UpdateCheckError](err)
	switch {
	case interrupted:
		return fmt.Sprintf("update of %s interrupted", imageName), "starting the old image"
	case isCheck:
		return fmt.Sprintf("cannot check for a %s update", toolName), "starting the current image"
	default:
		return fmt.Sprintf("update of %s failed", imageName), "starting the old image"
	}
}
