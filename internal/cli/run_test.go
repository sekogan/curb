package cli

import (
	"flag"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const childWorkDirEnv = "CURB_TEST_CHILD_DIR"

// TestStartInChildProcess is no test of its own. startToRun runs it in a child process.
// curb replaces this process with podman.
func TestStartInChildProcess(t *testing.T) {
	t.Parallel()
	workDir := os.Getenv(childWorkDirEnv)
	if workDir == "" {
		t.Skip("only for a child process")
	}
	a := newTestApp(t, workDir, map[string]string{"HOME": os.Getenv("HOME")})
	a.registry = demoRegistry(t, missingVersionURL)
	a.podmanCommand = "podman"
	t.Fatalf("curb came back: %v", a.runCommand(flag.Args()))
}

// startToRun starts the tool demo with args in workDir in a child process with podman.
// It returns the arguments that podman run gets. No argument may contain white space.
func (h hostTree) startToRun(t *testing.T, workDir string, podman fakePodman, args ...string) []string {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestStartInChildProcess$", "demo"}, args...)...)
	cmd.Env = append(os.Environ(), childWorkDirEnv+"="+h.path(workDir), "HOME="+h.path("home/me"), "PATH="+podman.dir+":"+os.Getenv("PATH"))
	output, _ := cmd.CombinedOutput()
	_, runCall, found := strings.Cut(podman.calls(t), "\nrun ")
	if !found {
		t.Fatalf("podman got no run command:\n%s", output)
	}
	return strings.Fields(runCall)
}

func optionValues(args []string, option string) []string {
	var values []string
	for i, arg := range args {
		if arg == option {
			values = append(values, args[i+1])
		}
	}
	return values
}

func TestPodmanGetsPhysicalPaths(t *testing.T) {
	t.Parallel()
	h := newHostTree(t,
		"home -> var/home", "var/home/me/dotfiles/gitconfig", "var/home/me/.gitconfig -> dotfiles/gitconfig",
		"mnt/demo/", "var/home/me/.demo -> {root}/mnt/demo", "mnt/src/app/", "var/home/me/src -> {root}/mnt/src",
		"mnt/data/", "var/home/me/data -> {root}/mnt/data", "home/me/.config/curb.yaml = mounts: ['~/data:/data']")
	got := optionValues(h.startToRun(t, "home/me/src/app", newFakePodman(t, "")), "-v")
	for _, want := range []string{
		"{root}/mnt/src/app:{root}/mnt/src/app:z",
		"{root}/mnt/data:/data:ro,z",
		"{root}/mnt/demo:/home/dev/.demo:z",
		"{root}/var/home/me/dotfiles/gitconfig:/home/dev/.gitconfig:ro,z",
	} {
		if !slices.Contains(got, h.expand(want)) {
			t.Errorf("podman run got the mounts %q, want %q in them", got, h.expand(want))
		}
	}
}

func TestPodmanGetsVariablesOfTheCommandLine(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/")
	args := h.startToRun(t, "home/me/app", newFakePodman(t, ""), "-e", "A=1", "--env", "B", "-e", "TERM=x=y", "--", "-e", "C=1")
	want := []string{"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "A=1", "B", "TERM=x=y"}
	if got := optionValues(args, "--env"); !slices.Equal(got, want) {
		t.Errorf("podman run got the variables %q, want %q", got, want)
	}
	if got, want := args[len(args)-2:], []string{"-e", "C=1"}; !slices.Equal(got, want) {
		t.Errorf("podman run ends with %q, want the tool arguments %q", got, want)
	}
}

func TestPodmanStartsTheToolWithoutExtraFlags(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/")
	args := h.startToRun(t, "home/me/app", newFakePodman(t, ""))
	if got, want := optionValues(args, "--entrypoint"), []string{"demo"}; !slices.Equal(got, want) {
		t.Errorf("podman run got the entrypoints %q, want %q", got, want)
	}
}

func TestPodmanGetsNoDisabledParts(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/", "home/me/.gitconfig", "home/me/.config/git/", "home/me/agent.gitconfig")
	args := h.startToRun(t, "home/me/app", newFakePodman(t, ""),
		"-o", "no-git-config,no-sudo", "-m", h.path("home/me/agent.gitconfig")+":/home/dev/.gitconfig")
	wantMounts := []string{
		h.expand("{root}/home/me/app:{root}/home/me/app:z"),
		h.expand("{root}/home/me/agent.gitconfig:/home/dev/.gitconfig:ro,z"),
		h.expand("{root}/home/me/.demo:/home/dev/.demo:z"),
	}
	if got := optionValues(args, "-v"); !slices.Equal(got, wantMounts) {
		t.Errorf("podman run got the mounts %q, want %q", got, wantMounts)
	}
	if got, want := optionValues(args, "--security-opt"), []string{"no-new-privileges"}; !slices.Equal(got, want) {
		t.Errorf("podman run got the security options %q, want %q", got, want)
	}
}

func TestMountOverGitConfigNeedsTheOption(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/agent.gitconfig")
	mountArgs := []string{"-m", "{root}/home/me/agent.gitconfig:/home/dev/.gitconfig"}
	h.start(t, mountArgs...).checkStopped(t, h.logged(`cannot mount "{root}/home/me/agent.gitconfig" at "/home/dev/.gitconfig": "/home/dev/.gitconfig" is a protected path`))
	h.start(t, append(mountArgs, "-o", "no-git-config")...).checkGotToBuild(t)
}

func TestLinkThatChangesDuringTheBuildHasNoEffect(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/", "home/me/a/", "home/me/b/", "home/me/data -> a", "home/me/.demo -> a",
		"home/me/.config/curb.yaml = mounts: ['~/data:/data']")
	changeLinks := "ln -sfn b '" + h.path("home/me/data") + "'; ln -sfn b '" + h.path("home/me/.demo") + "'"
	got := optionValues(h.startToRun(t, "home/me/app", newFakePodman(t, changeLinks)), "-v")
	for _, want := range []string{"{root}/home/me/a:/data:ro,z", "{root}/home/me/a:/home/dev/.demo:z"} {
		if !slices.Contains(got, h.expand(want)) {
			t.Errorf("podman run got the mounts %q, want %q in them", got, h.expand(want))
		}
	}
}

func TestStartAnnouncesEachSlowStep(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/")
	a := h.app(t, "home/me/app")
	podman := newFakePodman(t, "case \"$*\" in *curb2-demo:*) rm \"$0\" ;; esac")
	a.registry = demoRegistry(t, missingVersionURL)
	a.podmanCommand = podman.binPath()
	a.run([]string{"demo"})
	var got []string
	for line := range strings.Lines(a.stderr.(*syncBuffer).String()) {
		if strings.HasSuffix(line, "...\n") {
			got = append(got, strings.TrimSpace(line))
		}
	}
	want := []string{
		"curb: checking the latest demo version...",
		"curb: building common image ",
		"curb: building demo image ",
		"curb: removing the old images...",
		"curb: starting demo...",
	}
	if !slices.EqualFunc(got, want, strings.HasPrefix) {
		t.Errorf("messages = %q, want lines that start with %q", got, want)
	}
}
