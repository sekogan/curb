package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (d testDirs) approvalDir() string {
	return filepath.Join(d.hostHomeDir, ".local", "state", "curb2", "approvals")
}

func (d testDirs) checkApprovalCount(t *testing.T, want int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(d.approvalDir(), "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != want {
		t.Errorf("stored %d approvals, want %d", len(files), want)
	}
}

// answer starts the tool demo in a terminal with input on stdin.
func (d testDirs) answer(t *testing.T, input string, args ...string) startResult {
	t.Helper()
	return answerApp(t, d.app(t), input, args...)
}

// answerApp starts the tool demo with a in a terminal with input on stdin.
func answerApp(t *testing.T, a *app, input string, args ...string) startResult {
	t.Helper()
	a.stdin = strings.NewReader(input)
	a.isInteractive = true
	return startApp(t, a, args...)
}

func (r startResult) checkAsked(t *testing.T, want bool) {
	t.Helper()
	if asked := strings.Contains(r.stderr, " [y/N] "); asked != want {
		t.Errorf("asked = %v, want %v, stderr:\n%s", asked, want, r.stderr)
	}
}

func TestNewMountsInWorkspaceFilesNeedApproval(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, relPath, existingFile string
	}{
		{"shared file", "curb.yaml", ""},
		{"file in .config", ".config/curb.yaml", ""},
		{"local file", "curb.local.yaml", "curb.yaml"},
		{"local file in .config", ".config/curb.local.yaml", ".config/curb.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "")
			dataDir := filepath.Join(d.hostHomeDir, "data")
			makeDirs(t, dataDir, ".")
			if tt.existingFile != "" {
				writeTestFile(t, filepath.Join(d.workspaceDir, tt.existingFile), "")
			}
			d.answer(t, "").checkGotToBuild(t)

			configPath := filepath.Join(d.workspaceDir, tt.relPath)
			writeTestFile(t, configPath, "mounts: ['~/data:/data:rw']\n")
			d.answer(t, "\n").checkStopped(t,
				fmt.Sprintf("1 new mount detected in %q:\n\n- %q as \"/data\" (read/write)\n\nApprove? [y/N] ", configPath, dataDir)+
					fmt.Sprintf("curb: not approved\ncurb: to start without the mounts, edit %q\n", configPath))
			d.checkApprovalCount(t, 0)
		})
	}
}

func TestApprovalCoversTheTargetOfALink(t *testing.T) {
	t.Parallel()
	for _, linkPath := range []string{"home/me/data", "home/me/app/data", "srv/data"} {
		t.Run(linkPath, func(t *testing.T) {
			t.Parallel()
			h := newHostTree(t, "home/me/a/", "home/me/b/", linkPath+" -> {root}/home/me/a",
				"home/me/app/curb.yaml = mounts: ['{root}/"+linkPath+":/data']")
			answer := func(input string) startResult {
				return answerApp(t, h.app(t, "home/me/app"), input)
			}
			question := func(target string) string {
				return h.expand("1 new mount detected in \"{root}/home/me/app/curb.yaml\":\n\n" +
					"- \"{root}/" + target + "\" as \"/data\" (read-only)\n\nApprove? [y/N] ")
			}
			notApproved := h.expand("curb: not approved\ncurb: to start without the mounts, edit \"{root}/home/me/app/curb.yaml\"\n")

			answer("n\n").checkStopped(t, question("home/me/a")+notApproved)
			answer("y\n").checkGotToBuild(t)
			r := answer("")
			r.checkAsked(t, false)
			r.checkGotToBuild(t)

			h.swap(t, linkPath, "{root}/home/me/b")
			answer("n\n").checkStopped(t, question("home/me/b")+notApproved)
			answer("y\n").checkGotToBuild(t)
		})
	}
}

func TestApprovalHoldsForTheNextStarts(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "mounts: [data]\n")
	makeDirs(t, d.workspaceDir, "data")
	configPath := filepath.Join(d.workspaceDir, "curb.yaml")
	r := d.answer(t, "y\n")
	r.checkAsked(t, true)
	r.checkGotToBuild(t)
	r = d.answer(t, "")
	r.checkAsked(t, false)
	r.checkGotToBuild(t)
	startApp(t, d.app(t)).checkGotToBuild(t)

	writeTestFile(t, configPath, "auto-update: false\nmounts: [data]\n")
	r = d.answer(t, "")
	r.checkAsked(t, false)
	r.checkGotToBuild(t)

	writeTestFile(t, configPath, "mounts: ['data:rw']\n")
	d.answer(t, "").checkAsked(t, true)
}

func TestMountsOfTheUserNeedNoApproval(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "mounts: [~/a, 'rel:/rel']\n", "")
	makeDirs(t, d.hostHomeDir, "a", "b")
	makeDirs(t, d.workspaceDir, "rel")
	linkTestPath(t, "b", filepath.Join(d.hostHomeDir, "link"))
	startApp(t, d.app(t), "-m", "rel", "-m", filepath.Join(d.hostHomeDir, "link")).checkGotToBuild(t)
	d.checkApprovalCount(t, 0)
}

func TestRepeatedMountNeedsNoApproval(t *testing.T) {
	t.Parallel()
	const repeated = "mounts: ['data:/data']\n"
	tests := []struct {
		name, userFile, workspaceFile string
		args                          []string
		asked                         bool
	}{
		{"of the user file", repeated, repeated, nil, false},
		{"of the command line", "", repeated, []string{"-m", "data:/data"}, false},
		{"of the user file at another path", "mounts: ['data:/other']\n", repeated, nil, true},
		{"of another workspace file only", "", repeated, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, tt.userFile, tt.workspaceFile)
			makeDirs(t, d.workspaceDir, "data")
			writeTestFile(t, filepath.Join(d.workspaceDir, "curb.local.yaml"), repeated)
			r := d.answer(t, "", tt.args...)
			r.checkAsked(t, tt.asked)
			if !tt.asked {
				r.checkGotToBuild(t)
			}
			d.checkApprovalCount(t, 0)
		})
	}
}

func TestApprovalAnswers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		approved bool
	}{
		{"y\n", true}, {"Y\n", true}, {"yes\n", true}, {"YES\n", true}, {"yEs\n", true}, {" y \n", true}, {"\tyes\r\n", true},
		{"", false}, {"\n", false}, {"n\n", false}, {"no\n", false}, {"ye\n", false}, {"yy\n", false}, {"y es\n", false},
		{"y", false}, {"yes", false}, {"\ny\n", false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.input), func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "mounts: [a, 'b:/b']\n")
			makeDirs(t, d.workspaceDir, "a", "b")
			r := d.answer(t, tt.input)
			r.checkAsked(t, true)
			if tt.approved {
				r.checkGotToBuild(t)
				d.checkApprovalCount(t, 2)
				return
			}
			if r.code != 1 || r.calls != "" {
				t.Errorf("start = %+v, want exit 1 without a call of podman", r)
			}
			d.checkApprovalCount(t, 0)
		})
	}
}

func TestApprovalPrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, sharedFile, localFile, want string
	}{
		{"one mount", "mounts: ['~/a:/a']", "",
			"1 new mount detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" as \"/a\" (read-only)\n\n" +
				"Approve? [y/N] "},
		{"equal source and DEST", "mounts: ['~/a:rw']", "",
			"1 new mount detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" (read/write)\n\n" +
				"Approve? [y/N] "},
		{"link as the source", "mounts: [~/link]", "",
			"1 new mount detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" (read-only)\n\n" +
				"Approve? [y/N] "},
		{"base image and mount", "base-image: a:1\nmounts: [~/a]", "",
			"1 new mount detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" (read-only)\n\n" +
				"Approve? [y/N] "},
		{"several mounts", "mounts: ['~/a:/a', ~/b, '~/b:/b:rw']", "",
			"3 new mounts detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" as \"/a\" (read-only)\n" +
				"- \"{home}/b\" (read-only)\n" +
				"- \"{home}/b\" as \"/b\" (read/write)\n\n" +
				"Approve all 3 mounts? [y/N] "},
		{"two files with an equal mount", "mounts: ['~/a:/a', ~/b]", "mounts: ['~/a:/a']",
			"2 new mounts detected in \"{workspace}/curb.yaml\":\n\n" +
				"- \"{home}/a\" as \"/a\" (read-only)\n" +
				"- \"{home}/b\" (read-only)\n\n" +
				"1 new mount detected in \"{workspace}/curb.local.yaml\":\n\n" +
				"- \"{home}/a\" as \"/a\" (read-only)\n\n" +
				"Approve all 3 mounts? [y/N] "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", tt.sharedFile)
			makeDirs(t, d.hostHomeDir, "a", "b")
			linkTestPath(t, "a", filepath.Join(d.hostHomeDir, "link"))
			declined := "curb: not approved\ncurb: to start without the mounts, edit \"{workspace}/curb.yaml\"\n"
			if tt.localFile != "" {
				writeTestFile(t, filepath.Join(d.workspaceDir, "curb.local.yaml"), tt.localFile)
				declined += "curb: to start without the mounts, edit \"{workspace}/curb.local.yaml\"\n"
			}
			d.answer(t, "n\n").checkStopped(t, d.expandDirs(tt.want+declined))
			d.answer(t, "").checkStopped(t, d.expandDirs(tt.want+"\n"+declined))
			d.answer(t, "y").checkStopped(t, d.expandDirs(tt.want+"\n"+declined))
		})
	}
}

func TestPromptListsOnlyNewMounts(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "mounts: [~/a]")
	makeDirs(t, d.hostHomeDir, "a", "b")
	d.answer(t, "y\n").checkGotToBuild(t)
	writeTestFile(t, filepath.Join(d.workspaceDir, "curb.yaml"), "mounts: [~/a, ~/b]")
	d.answer(t, "n\n").checkStopped(t, d.expandDirs("1 new mount detected in \"{workspace}/curb.yaml\":\n\n"+
		"- \"{home}/b\" (read-only)\n\n"+
		"Approve? [y/N] curb: not approved\ncurb: to start without the mounts, edit \"{workspace}/curb.yaml\"\n"))
}

type unreadableStdin struct{ t *testing.T }

func (u unreadableStdin) Read([]byte) (int, error) {
	u.t.Error("curb read stdin")
	return 0, io.EOF
}

func TestApprovalWithoutTerminal(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "mounts: ['data:/data:rw', 'x:/x']\n")
	makeDirs(t, d.workspaceDir, "data", "x")
	a := d.app(t)
	a.stdin = unreadableStdin{t}
	startApp(t, a).checkStopped(t, d.expandDirs("2 new mounts detected in \"{workspace}/curb.yaml\":\n\n"+
		"- \"{workspace}/data\" as \"/data\" (read/write)\n"+
		"- \"{workspace}/x\" as \"/x\" (read-only)\n\n"+
		"curb: cannot ask for approval without a terminal\n"+
		"curb: start curb once in a terminal to approve\n"))
	d.checkApprovalCount(t, 0)
}

func TestNoRunAsksNothing(t *testing.T) {
	t.Parallel()
	for _, isInteractive := range []bool{false, true} {
		t.Run(fmt.Sprintf("terminal %v", isInteractive), func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "", "base-image: a:1\nmounts: [data]\n")
			makeDirs(t, d.workspaceDir, "data")
			a := d.app(t)
			a.stdin = unreadableStdin{t}
			a.isInteractive = isInteractive
			r := startApp(t, a, "--no-run")
			r.checkAsked(t, false)
			r.checkGotToBuild(t)
			d.checkApprovalCount(t, 0)
		})
	}
}

func TestBaseImageNeedsNoApproval(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, sharedFile, localFile string }{
		{"shared file", "base-image: a:1\n", ""},
		{"local file", "base-image: b:1\n", "base-image: a:1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := newTestDirs(t, "base-image: user:1\n", tt.sharedFile)
			writeTestFile(t, filepath.Join(d.workspaceDir, "curb.local.yaml"), tt.localFile)
			a := d.app(t)
			a.stdin = unreadableStdin{t}
			r := startApp(t, a)
			r.checkGotToBuild(t)
			if !strings.Contains(r.calls, "BASE_IMAGE=a:1 ") {
				t.Errorf("podman calls = %q, want a build on a:1", r.calls)
			}
			d.checkApprovalCount(t, 0)
		})
	}
}

func TestPromptEscapesPaths(t *testing.T) {
	t.Parallel()
	const unusualName = "a\x1b[2J\nApprove?\u202e"
	const escapedName = `a\x1b[2J\nApprove?\u202e`
	h := newHostTree(t, "home/me/"+unusualName+"/",
		"home/me/"+unusualName+"2/curb.yaml = mounts: [\"../"+escapedName+":/x\\e[8m\"]")
	a := h.app(t, "home/me/"+unusualName+"2")
	configPath := h.rootDir + "/home/me/" + escapedName + "2/curb.yaml"
	answerApp(t, a, "n\n").checkStopped(t, "1 new mount detected in \""+configPath+"\":\n\n"+
		"- \""+h.rootDir+"/home/me/"+escapedName+"\" as \"/x\\x1b[8m\" (read-only)\n\n"+
		"Approve? [y/N] curb: not approved\n"+
		"curb: to start without the mounts, edit \""+configPath+"\"\n")
}

func TestToolCommandRefusesToExposeApprovals(t *testing.T) {
	t.Parallel()
	d := newTestDirs(t, "", "")
	inWorkspace := newTestApp(t, d.workspaceDir, map[string]string{"HOME": d.hostHomeDir, "XDG_STATE_HOME": filepath.Join(d.workspaceDir, "state")})
	checkRunError(t, inWorkspace, fmt.Sprintf("cannot use %q as the workspace: the tool could change %q",
		d.workspaceDir, filepath.Join(d.workspaceDir, "state", "curb2", "approvals")), "claude")

	stateDir := filepath.Join(d.hostHomeDir, ".local", "state")
	makeDirs(t, stateDir, ".")
	checkRunError(t, d.app(t), fmt.Sprintf("cannot mount %q as rw: the tool could change %q", stateDir, d.approvalDir()),
		"claude", "-m", stateDir+":/state:rw")

	linked := newTestDirs(t, "", "")
	linkTestPath(t, linked.workspaceDir, filepath.Join(linked.hostHomeDir, ".local"))
	checkRunError(t, linked.app(t), fmt.Sprintf("cannot use %q as the workspace: the tool could change %q",
		linked.workspaceDir, linked.approvalDir()), "claude")
}

func TestFailedStoreStopsTheStart(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	d := newTestDirs(t, "", "mounts: [data]\n")
	makeDirs(t, d.workspaceDir, "data")
	stateDir := filepath.Dir(d.approvalDir())
	makeDirs(t, stateDir, ".")
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	r := d.answer(t, "y\n")
	if r.code != 1 || r.calls != "" || !strings.Contains(r.stderr, "curb: cannot store the approval: ") {
		t.Errorf("start = %+v, want the failed store", r)
	}
}
