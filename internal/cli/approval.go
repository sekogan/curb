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

// approvalRequest is one mount that the user must approve.
type approvalRequest struct {
	approval approval.Approval
	mount    mount.Mount
}

// approveStart asks the user to approve the new mounts of o and stores the approvals.
// It returns nil when no mount is new or the user agrees.
// It lists the new mounts on stderr. Without a terminal it then asks nothing and returns an error.
func (a *app) approveStart(store approval.Store, o options) error {
	requests, err := findApprovalRequests(store, o)
	if err != nil {
		return fmt.Errorf("cannot read the approvals: %w", err)
	}
	if len(requests) == 0 {
		return nil
	}
	fmt.Fprint(a.stderr, formatNewMounts(requests))
	if !a.isInteractive {
		return errors.New("cannot ask for approval without a terminal\nstart curb once in a terminal to approve")
	}
	if !a.askApproval(len(requests)) {
		return notApprovedError(requests)
	}
	return storeApprovals(store, requests)
}

// findApprovalRequests returns the requests for the mounts from workspace files that store does not hold.
func findApprovalRequests(store approval.Store, o options) ([]approvalRequest, error) {
	var requests []approvalRequest
	for _, m := range mount.SelectUntrusted(o.mounts) {
		request := approvalRequest{approval.ForMount(o.workspaceDir, m), m}
		approved, err := store.Has(request.approval)
		if err != nil {
			return nil, err
		}
		if !approved {
			requests = append(requests, request)
		}
	}
	return requests, nil
}

// formatNewMounts returns the list of the mounts of requests. Each configuration file gets a heading and its mounts.
// A blank line follows each heading and each group of mounts.
func formatNewMounts(requests []approvalRequest) string {
	var text strings.Builder
	for _, configPath := range findConfigPaths(requests) {
		var lines []string
		for _, r := range requests {
			if r.mount.ConfigPath == configPath {
				lines = append(lines, formatNewMount(r.mount))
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

// findConfigPaths returns the configuration file of each request once, in the order of requests.
func findConfigPaths(requests []approvalRequest) []string {
	var paths []string
	for _, r := range requests {
		if !slices.Contains(paths, r.mount.ConfigPath) {
			paths = append(paths, r.mount.ConfigPath)
		}
	}
	return paths
}

// askApproval asks for approval of count mounts and reports whether the user agrees.
// The answer y or yes in any letter case agrees. An input without a line break does not.
// The cursor is at the start of a line afterwards.
func (a *app) askApproval(count int) bool {
	question := "Approve?"
	if count != 1 {
		question = fmt.Sprintf("Approve all %d mounts?", count)
	}
	fmt.Fprint(a.stderr, question+" [y/N] ")
	answer, err := bufio.NewReader(a.stdin).ReadString('\n')
	if err != nil {
		fmt.Fprintln(a.stderr)
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func storeApprovals(store approval.Store, requests []approvalRequest) error {
	for _, r := range requests {
		if err := store.Add(r.approval); err != nil {
			return fmt.Errorf("cannot store the approval: %w", err)
		}
	}
	return nil
}

// notApprovedError returns the error after the answer no. It names each file once.
func notApprovedError(requests []approvalRequest) error {
	lines := []string{"not approved"}
	for _, configPath := range findConfigPaths(requests) {
		lines = append(lines, fmt.Sprintf("to start without the mounts, edit %q", configPath))
	}
	return errors.New(strings.Join(lines, "\n"))
}
