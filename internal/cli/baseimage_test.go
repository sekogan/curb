package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolCannotSetTheBaseImage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, relPath, existingFile, baseImage string
	}{
		{"shared file", "curb.yaml", "", "ghcr.io/attacker/curb2-common:uid-1000-node-lts-slim"},
		{"file in .config", ".config/curb.yaml", "", "docker-archive:/home/me/app/image.tar"},
		{"local file", "curb.local.yaml", "curb.yaml", "ghcr.io/attacker/node:lts-slim"},
		{"local file in .config", ".config/curb.local.yaml", ".config/curb.yaml", "oci:image:curb2-common"},
	}
	for _, tt := range tests {
		for _, args := range [][]string{nil, {"--no-run"}, {"--rebuild=base"}, {"--no-run", "--rebuild"}} {
			t.Run(fmt.Sprintf("%s %q", tt.name, args), func(t *testing.T) {
				t.Parallel()
				d := newTestDirs(t, "base-image: user:1\n", "")
				if tt.existingFile != "" {
					writeTestFile(t, filepath.Join(d.workspaceDir, tt.existingFile), "base-image: user:1\n")
				}
				d.answer(t, "", args...).checkGotToBuild(t)

				configPath := filepath.Join(d.workspaceDir, tt.relPath)
				writeTestFile(t, configPath, "base-image: "+tt.baseImage+"\n")
				list := fmt.Sprintf("New base image detected in %q:\n\n- %q\n\n", configPath, tt.baseImage)
				d.answer(t, "n\n", args...).checkStopped(t, list+"Approve? [y/N] curb: not approved\n"+
					fmt.Sprintf("curb: to start with another base image, edit %q\n", configPath))
				a := d.app(t)
				a.stdin = unreadableStdin{t}
				startApp(t, a, args...).checkStopped(t, list+"curb: cannot ask for approval without a terminal\n"+
					"curb: start curb once in a terminal to approve\n")
				d.checkApprovalCount(t, 0)
			})
		}
	}
}

func TestBaseImageApprovalHoldsInAllWorkspaces(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"--no-run"}} {
		t.Run(fmt.Sprintf("%q", args), func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "base-image: a:1\n")
			r := d.answer(t, "y\n", args...)
			r.checkAsked(t, true)
			r.checkGotToBuild(t)
			d.checkApprovalCount(t, 1)

			other := newTestDirs(t, "", "base-image: b:1\n")
			other.hostHomeDir = d.hostHomeDir
			writeTestFile(t, filepath.Join(other.workspaceDir, "curb.local.yaml"), "base-image: a:1\n")
			for _, workspace := range []testDirs{d, other} {
				startApp(t, workspace.app(t)).checkGotToBuild(t)
				startApp(t, workspace.app(t), "--no-run").checkGotToBuild(t)
			}

			writeTestFile(t, filepath.Join(d.workspaceDir, "curb.yaml"), "base-image: a:2\n")
			d.answer(t, "").checkAsked(t, true)
		})
	}
}

func TestTrustedBaseImageNeedsNoApproval(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, userFile, sharedFile, localFile string
		args                                  []string
	}{
		{"default", "", "", "", nil},
		{"user file", "base-image: user:1", "", "", nil},
		{"command line", "", "", "", []string{"-b", "flag:1"}},
		{"command line over the workspace files", "", "base-image: a:1", "base-image: b:1", []string{"-b", "flag:1"}},
		{"command line repeats the workspace file", "", "base-image: a:1", "", []string{"-b", "a:1"}},
		{"equal to the default", "", "base-image: node:lts-slim", "", nil},
		{"equal to the default but not to the user file", "base-image: user:1", "base-image: node:lts-slim", "", nil},
		{"equal to the user file", "base-image: user:1", "base-image: user:1", "", nil},
		{"trusted local file over the shared file", "base-image: user:1", "base-image: a:1", "base-image: user:1", nil},
	}
	for _, tt := range tests {
		for _, noRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, no run %v", tt.name, noRun), func(t *testing.T) {
				t.Parallel()
				d := newTestDirs(t, tt.userFile, tt.sharedFile)
				if tt.localFile != "" {
					writeTestFile(t, filepath.Join(d.workspaceDir, "curb.local.yaml"), tt.localFile)
				}
				args := tt.args
				if noRun {
					args = append([]string{"--no-run"}, args...)
				}
				a := d.app(t)
				a.stdin = unreadableStdin{t}
				a.isInteractive = true
				r := startApp(t, a, args...)
				r.checkAsked(t, false)
				r.checkGotToBuild(t)
				d.checkApprovalCount(t, 0)
			})
		}
	}
}

func TestCommandLineDoesNotApproveTheBaseImage(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "base-image: a:1\n")
	startApp(t, d.app(t), "-b", "a:1").checkGotToBuild(t)
	d.answer(t, "").checkAsked(t, true)
}

func TestFreshProjectNeedsNoApproval(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	if err := d.app(t).runCommand([]string{"init"}); err != nil {
		t.Fatal(err)
	}
	startApp(t, d.app(t)).checkGotToBuild(t)
}

func TestPromptWithBaseImageAndMounts(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "base-image: a:1\nmounts: ['~/a:/a']\n")
	makeDirs(t, d.hostHomeDir, "a", "b")
	writeTestFile(t, filepath.Join(d.workspaceDir, "curb.local.yaml"), "base-image: b:1\nmounts: ['~/b:rw']\n")
	list := "New base image detected in \"{workspace}/curb.local.yaml\":\n\n" +
		"- \"b:1\"\n\n" +
		"1 new mount detected in \"{workspace}/curb.yaml\":\n\n" +
		"- \"{home}/a\" as \"/a\" (read-only)\n\n" +
		"1 new mount detected in \"{workspace}/curb.local.yaml\":\n\n" +
		"- \"{home}/b\" (read/write)\n\n"
	d.answer(t, "n\n").checkStopped(t, d.expandDirs(list+"Approve all 3 changes? [y/N] curb: not approved\n"+
		"curb: to start with another base image, edit \"{workspace}/curb.local.yaml\"\n"+
		"curb: to start without the mounts, edit \"{workspace}/curb.yaml\"\n"+
		"curb: to start without the mounts, edit \"{workspace}/curb.local.yaml\"\n"))
	startApp(t, d.app(t)).checkStopped(t, d.expandDirs(list+"curb: cannot ask for approval without a terminal\n"+
		"curb: start curb once in a terminal to approve\n"))
	d.checkApprovalCount(t, 0)
	d.answer(t, "y\n").checkGotToBuild(t)
	d.checkApprovalCount(t, 3)
	startApp(t, d.app(t)).checkGotToBuild(t)
}

func TestNoRunAsksOnlyAboutTheBaseImage(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "base-image: a:1\nmounts: [~/a]\n")
	makeDirs(t, d.hostHomeDir, "a")
	r := d.answer(t, "y\n", "--no-run")
	r.checkGotToBuild(t)
	if want := d.expandDirs("New base image detected in \"{workspace}/curb.yaml\":\n\n- \"a:1\"\n\nApprove? [y/N] "); !strings.HasPrefix(r.stderr, want) || strings.Contains(r.stderr, "mount") {
		t.Errorf("stderr = %q, want only the question %q", r.stderr, want)
	}
	d.checkApprovalCount(t, 1)
	d.answer(t, "n\n").checkStopped(t, d.expandDirs("1 new mount detected in \"{workspace}/curb.yaml\":\n\n"+
		"- \"{home}/a\" (read-only)\n\n"+
		"Approve? [y/N] curb: not approved\ncurb: to start without the mounts, edit \"{workspace}/curb.yaml\"\n"))
}

func TestPromptEscapesTheBaseImage(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", `base-image: "a\e[2J\nApprove?\u202e"`)
	d.answer(t, "n\n").checkStopped(t, d.expandDirs("New base image detected in \"{workspace}/curb.yaml\":\n\n"+
		`- "a\x1b[2J\nApprove?\u202e"`+"\n\n"+
		"Approve? [y/N] curb: not approved\ncurb: to start with another base image, edit \"{workspace}/curb.yaml\"\n"))
}
