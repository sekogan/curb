package cli

import (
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
	t.Fatalf("curb came back: %v", a.runCommand([]string{"demo"}))
}

// startToRun starts the tool demo in workDir in a child process.
// It returns the values of -v that podman run gets.
func (h hostTree) startToRun(t *testing.T, workDir string) []string {
	t.Helper()
	podman := newFakePodman(t, "")
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartInChildProcess$")
	cmd.Env = append(os.Environ(), childWorkDirEnv+"="+h.path(workDir), "HOME="+h.path("home/me"), "PATH="+podman.dir+":"+os.Getenv("PATH"))
	output, _ := cmd.CombinedOutput()
	_, runCall, found := strings.Cut(podman.calls(t), "\nrun ")
	if !found {
		t.Fatalf("podman got no run command:\n%s", output)
	}
	var volumes []string
	fields := strings.Fields(runCall)
	for i, field := range fields {
		if field == "-v" {
			volumes = append(volumes, fields[i+1])
		}
	}
	return volumes
}

func TestPodmanGetsPhysicalPaths(t *testing.T) {
	t.Parallel()
	h := newHostTree(t,
		"home -> var/home", "var/home/me/dotfiles/gitconfig", "var/home/me/.gitconfig -> dotfiles/gitconfig",
		"mnt/demo/", "var/home/me/.demo -> {root}/mnt/demo", "mnt/src/app/", "var/home/me/src -> {root}/mnt/src",
		"mnt/data/", "var/home/me/data -> {root}/mnt/data", "home/me/.config/curb.yaml = mounts: ['~/data:/data']")
	got := h.startToRun(t, "home/me/src/app")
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
