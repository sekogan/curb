package cli

import (
	"bufio"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sekogan/curb/internal/approval"
	"github.com/sekogan/curb/internal/mount"
)

// approveMounts asks the user to approve the new mounts of the workspace workspaceDir and stores the approvals.
// Only mounts without a trusted origin need an approval.
// It returns nil when nothing is new or the user agrees.
// It lists what is new on stderr. Without a terminal it then asks nothing and returns an error.
func (a *app) approveMounts(store approval.Store, workspaceDir string, mounts []mount.Mount) error {
	newMounts, err := selectNewMounts(store, workspaceDir, mount.SelectUntrusted(mounts))
	if err != nil {
		return fmt.Errorf("cannot read the approvals: %w", err)
	}
	if len(newMounts) == 0 {
		return nil
	}
	fmt.Fprint(a.stderr, formatNewMounts(newMounts))
	if !a.isInteractive {
		return errors.New("cannot ask for approval without a terminal\nstart curb once in a terminal to approve")
	}
	if !a.askApproval(formatQuestion(len(newMounts))) {
		return notApprovedError(newMounts)
	}
	return storeApprovals(store, workspaceDir, newMounts)
}

// selectNewMounts returns the mounts whose approval store does not hold.
func selectNewMounts(store approval.Store, workspaceDir string, mounts []mount.Mount) ([]mount.Mount, error) {
	var newMounts []mount.Mount
	for _, m := range mounts {
		approved, err := store.Has(approval.ForMount(workspaceDir, m))
		if err != nil {
			return nil, err
		}
		if !approved {
			newMounts = append(newMounts, m)
		}
	}
	return newMounts, nil
}

// formatNewMounts returns the list of mounts. Each configuration file gets a heading and its mounts.
// A blank line follows each heading and each group of mounts.
func formatNewMounts(mounts []mount.Mount) string {
	var text strings.Builder
	for _, configPath := range findConfigPaths(mounts) {
		var lines []string
		for _, m := range mounts {
			if m.ConfigPath == configPath {
				lines = append(lines, formatNewMount(m))
			}
		}
		noun := "mounts"
		if len(lines) == 1 {
			noun = "mount"
		}
		fmt.Fprintf(&text, "%d new %s detected in %q:\n\n%s\n\n", len(lines), noun, configPath, strings.Join(lines, "\n"))
	}
	return text.String()
}

// formatNewMount returns the line of m in the list of new mounts.
func formatNewMount(m mount.Mount) string {
	line := fmt.Sprintf("- %q", m.HostPath)
	if m.ContainerPath != m.HostPath {
		line += fmt.Sprintf(" as %q", m.ContainerPath)
	}
	if m.RW {
		return line + " (read/write)"
	}
	return line + " (read-only)"
}

// findConfigPaths returns the configuration file of each mount once, in the order of mounts.
func findConfigPaths(mounts []mount.Mount) []string {
	var paths []string
	for _, m := range mounts {
		if !slices.Contains(paths, m.ConfigPath) {
			paths = append(paths, m.ConfigPath)
		}
	}
	return paths
}

func formatQuestion(mountCount int) string {
	if mountCount == 1 {
		return "Approve?"
	}
	return fmt.Sprintf("Approve all %d mounts?", mountCount)
}

// askApproval asks question and reports whether the user agrees.
// The answer y or yes in any letter case agrees. An input without a line break does not.
// The cursor is at the start of a line afterwards.
func (a *app) askApproval(question string) bool {
	fmt.Fprint(a.stderr, question+" [y/N] ")
	answer, err := bufio.NewReader(a.stdin).ReadString('\n')
	if err != nil {
		fmt.Fprintln(a.stderr)
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func storeApprovals(store approval.Store, workspaceDir string, mounts []mount.Mount) error {
	for _, m := range mounts {
		if err := store.Add(approval.ForMount(workspaceDir, m)); err != nil {
			return fmt.Errorf("cannot store the approval: %w", err)
		}
	}
	return nil
}

// notApprovedError returns the error after the answer no. It names each file with mounts once.
func notApprovedError(mounts []mount.Mount) error {
	lines := []string{"not approved"}
	for _, configPath := range findConfigPaths(mounts) {
		lines = append(lines, fmt.Sprintf("to start without the mounts, edit %q", configPath))
	}
	return errors.New(strings.Join(lines, "\n"))
}
