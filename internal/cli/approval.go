package cli

import (
	"bufio"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sekogan/curb/internal/approval"
	"github.com/sekogan/curb/internal/config"
	"github.com/sekogan/curb/internal/mount"
)

// approvalSubject is the kind of thing that the user approves.
type approvalSubject string

const (
	baseImageSubject approvalSubject = "base image"
	mountSubject     approvalSubject = "mount"
)

// approvalRequest is one thing that the user must approve.
// configPath is the configuration file that asks for it. line describes it in the list for the user.
type approvalRequest struct {
	approval   approval.Approval
	subject    approvalSubject
	configPath string
	line       string
}

// approveStart asks the user to approve the new base image and the new mounts of o and stores the approvals.
// It returns nil when nothing is new or the user agrees.
// It lists what is new on stderr. Without a terminal it then asks nothing and returns an error.
// With o.noRun it leaves out the mounts.
func (a *app) approveStart(store approval.Store, o options) error {
	requests, err := selectNewRequests(store, findApprovalRequests(o))
	if err != nil {
		return fmt.Errorf("cannot read the approvals: %w", err)
	}
	if len(requests) == 0 {
		return nil
	}
	fmt.Fprint(a.stderr, formatNewBaseImages(requests)+formatNewMounts(requests))
	if !a.isInteractive {
		return errors.New("cannot ask for approval without a terminal\nstart curb once in a terminal to approve")
	}
	if !a.askApproval(formatQuestion(requests)) {
		return notApprovedError(requests)
	}
	return storeApprovals(store, requests)
}

// findApprovalRequests returns the requests for what workspace files give to o. The base image comes first.
// With o.noRun it leaves out the mounts.
func findApprovalRequests(o options) []approvalRequest {
	var requests []approvalRequest
	if !o.baseImage.Trusted {
		requests = append(requests, newBaseImageRequest(o.baseImage))
	}
	if o.noRun {
		return requests
	}
	for _, m := range mount.SelectUntrusted(o.mounts) {
		requests = append(requests, newMountRequest(o.workspaceDir, m))
	}
	return requests
}

func newBaseImageRequest(b config.BaseImage) approvalRequest {
	return approvalRequest{approval.ForBaseImage(b.Name), baseImageSubject, b.ConfigPath, fmt.Sprintf("- %q", b.Name)}
}

func newMountRequest(workspaceDir string, m mount.Mount) approvalRequest {
	return approvalRequest{approval.ForMount(workspaceDir, m), mountSubject, m.ConfigPath, formatNewMount(m)}
}

// selectNewRequests returns the requests that store does not hold.
func selectNewRequests(store approval.Store, requests []approvalRequest) ([]approvalRequest, error) {
	var newRequests []approvalRequest
	for _, r := range requests {
		approved, err := store.Has(r.approval)
		if err != nil {
			return nil, err
		}
		if !approved {
			newRequests = append(newRequests, r)
		}
	}
	return newRequests, nil
}

// selectSubject returns the requests with subject.
func selectSubject(requests []approvalRequest, subject approvalSubject) []approvalRequest {
	var selected []approvalRequest
	for _, r := range requests {
		if r.subject == subject {
			selected = append(selected, r)
		}
	}
	return selected
}

// formatNewBaseImages returns the list of the base images of requests. Each one gets a heading.
// A blank line follows each heading and each base image.
func formatNewBaseImages(requests []approvalRequest) string {
	var text strings.Builder
	for _, r := range selectSubject(requests, baseImageSubject) {
		fmt.Fprintf(&text, "New base image detected in %q:\n\n%s\n\n", r.configPath, r.line)
	}
	return text.String()
}

// formatNewMounts returns the list of the mounts of requests. Each configuration file gets a heading and its mounts.
// A blank line follows each heading and each group of mounts.
func formatNewMounts(requests []approvalRequest) string {
	mounts := selectSubject(requests, mountSubject)
	var text strings.Builder
	for _, configPath := range findConfigPaths(mounts) {
		var lines []string
		for _, r := range mounts {
			if r.configPath == configPath {
				lines = append(lines, r.line)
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
		if !slices.Contains(paths, r.configPath) {
			paths = append(paths, r.configPath)
		}
	}
	return paths
}

// formatQuestion returns the question that covers all requests.
func formatQuestion(requests []approvalRequest) string {
	switch {
	case len(requests) == 1:
		return "Approve?"
	case len(selectSubject(requests, baseImageSubject)) == 0:
		return fmt.Sprintf("Approve all %d mounts?", len(requests))
	}
	return fmt.Sprintf("Approve all %d changes?", len(requests))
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

func storeApprovals(store approval.Store, requests []approvalRequest) error {
	for _, r := range requests {
		if err := store.Add(r.approval); err != nil {
			return fmt.Errorf("cannot store the approval: %w", err)
		}
	}
	return nil
}

// notApprovedError returns the error after the answer no.
// It names the file of each base image and each file with mounts once.
func notApprovedError(requests []approvalRequest) error {
	lines := []string{"not approved"}
	for _, configPath := range findConfigPaths(selectSubject(requests, baseImageSubject)) {
		lines = append(lines, fmt.Sprintf("to start with another base image, edit %q", configPath))
	}
	for _, configPath := range findConfigPaths(selectSubject(requests, mountSubject)) {
		lines = append(lines, fmt.Sprintf("to start without the mounts, edit %q", configPath))
	}
	return errors.New(strings.Join(lines, "\n"))
}
