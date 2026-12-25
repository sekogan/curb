package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type fakePodman struct{ dir string }

// newFakePodman returns a podman without images.
// Each build runs the shell commands buildScript.
// The run command fails.
func newFakePodman(t *testing.T, buildScript string) fakePodman {
	t.Helper()
	p := fakePodman{dir: t.TempDir()}
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + p.logPath() + "'\n" +
		"case \"$1 $2\" in\n" +
		"'image exists') exit 1 ;;\n" +
		"'image inspect') echo 0123abcd ;;\n" +
		"'image prune') ;;\n" +
		"'build '*) " + buildScript + " ;;\n" +
		"*) echo \"unexpected podman $*\" >&2; exit 99 ;;\n" +
		"esac\n"
	writeTestScript(t, p.binPath(), script)
	return p
}

func (p fakePodman) binPath() string { return filepath.Join(p.dir, "podman") }

func (p fakePodman) logPath() string { return filepath.Join(p.dir, "log") }

func (p fakePodman) calls(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(p.logPath())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// writeTestScript writes an executable file.
// No child process can inherit the open file. An inherited file would make its start fail.
func writeTestScript(t *testing.T, p, script string) {
	t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// failedBuildCode is the exit code of a start that passed all checks and got to the image build.
const failedBuildCode = 7

// missingVersionURL answers nothing. The tool demo then has no known latest version.
const missingVersionURL = "http://127.0.0.1:1/"

type startResult struct {
	code          int
	stderr, calls string
}

// startApp starts the tool demo. Its image build fails. So the start ends before the container.
func startApp(t *testing.T, a *app, args ...string) startResult {
	t.Helper()
	podman := newFakePodman(t, fmt.Sprintf("exit %d", failedBuildCode))
	a.podmanCommand = podman.binPath()
	a.registry = demoRegistry(t, missingVersionURL)
	code := a.run(append([]string{"demo"}, args...))
	return startResult{code, a.stderr.(*syncBuffer).String(), podman.calls(t)}
}

func (r startResult) checkGotToBuild(t *testing.T) {
	t.Helper()
	if r.code != failedBuildCode || r.calls == "" {
		t.Errorf("start = %+v, want a start that gets to the build", r)
	}
}

// checkStopped checks that the start failed before any image work with exactly the lines of wantStderr.
func (r startResult) checkStopped(t *testing.T, wantStderr string) {
	t.Helper()
	if r.code != 1 || r.calls != "" {
		t.Errorf("start = %+v, want exit 1 without a call of podman", r)
	}
	if r.stderr != wantStderr {
		t.Errorf("stderr =\n%s\nwant\n%s", r.stderr, wantStderr)
	}
}
