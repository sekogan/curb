package podman

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fakeScript = `#!/bin/sh
d="$(dirname "$0")"
printf '%s\n' "$@" > "$d/args"
. "$d/body"
`

var fakeScriptPath string

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	if os.Getenv("CURB_TEST_EXEC_RUN") != "" {
		return m.Run()
	}
	scriptDir, err := os.MkdirTemp("", "curb-fake-podman-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(scriptDir)
	fakeScriptPath = filepath.Join(scriptDir, "podman")
	if err := os.WriteFile(fakeScriptPath, []byte(fakeScript), 0o755); err != nil {
		panic(err)
	}
	return m.Run()
}

func fakePodman(t *testing.T, body string) (CLI, string) {
	t.Helper()
	fakeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeDir, "body"), []byte(body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(fakeDir, "podman")
	if err := os.Symlink(fakeScriptPath, binPath); err != nil {
		t.Fatal(err)
	}
	return CLI{BinPath: binPath}, fakeDir
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// checkArgs checks that the fake podman in fakeDir got the arguments want.
func checkArgs(t *testing.T, fakeDir string, want []string) {
	t.Helper()
	if got := readLines(t, filepath.Join(fakeDir, "args")); !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
}

func TestArgs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{"exists", existsArgs("curb2-claude:x"), []string{"image", "exists", "curb2-claude:x"}},
		{"label", labelArgs("img", "curb2.version"),
			[]string{"image", "inspect", "--format", `{{index .Labels "curb2.version"}}`, "img"}},
		{"id", idArgs("img"), []string{"image", "inspect", "--format", "{{.ID}}", "img"}},
		{"prune", pruneArgs("curb2.managed=true"),
			[]string{"image", "prune", "-f", "--filter", "label=curb2.managed=true"}},
		{"build plain", buildArgs(BuildOptions{Tag: "t:1"}, "/ctx"),
			[]string{"build", "-f", "/ctx/Dockerfile", "-t", "t:1", "/ctx"}},
		{"build full", buildArgs(BuildOptions{Tag: "t:1", Args: []string{"A=1", "B=2"}, Labels: []string{"L=3"}, NoCache: true, Pull: true}, "/ctx"),
			[]string{"build", "--no-cache", "--pull=always", "--build-arg", "A=1", "--build-arg", "B=2", "--label", "L=3",
				"-f", "/ctx/Dockerfile", "-t", "t:1", "/ctx"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !slices.Equal(tt.got, tt.want) {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestImageExists(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		body    string
		want    bool
		wantErr string
	}{
		{"found", "exit 0", true, ""},
		{"missing", "exit 1", false, ""},
		{"failure", "echo 'Error: boom' >&2; exit 125", false, "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cli, fakeDir := fakePodman(t, tt.body)
			got, err := cli.ImageExists(context.Background(), "img")
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" {
				_, isExit := errors.AsType[*exec.ExitError](err)
				if !isExit || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want an exit error with %q", err, tt.wantErr)
				}
			}
			checkArgs(t, fakeDir, existsArgs("img"))
		})
	}
}

func TestReadImageLabel(t *testing.T) {
	t.Parallel()
	cli, fakeDir := fakePodman(t, "echo 1.2.3")
	got, err := cli.ReadImageLabel(context.Background(), "img", "curb2.version")
	if err != nil {
		t.Fatal(err)
	}
	if got != "1.2.3" {
		t.Errorf("got %q", got)
	}
	checkArgs(t, fakeDir, labelArgs("img", "curb2.version"))
}

func TestReadImageLabelFailure(t *testing.T) {
	t.Parallel()
	cli, _ := fakePodman(t, "exit 125")
	_, err := cli.ReadImageLabel(context.Background(), "img", "curb2.version")
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 125 {
		t.Fatalf("got %v", err)
	}
}

func TestReadImageID(t *testing.T) {
	t.Parallel()
	cli, fakeDir := fakePodman(t, "echo 0123abcd")
	got, err := cli.ReadImageID(context.Background(), "img")
	if err != nil || got != "0123abcd" {
		t.Fatalf("ReadImageID = %q, %v, want 0123abcd, nil", got, err)
	}
	checkArgs(t, fakeDir, idArgs("img"))
}

func TestReadImageIDFailure(t *testing.T) {
	t.Parallel()
	cli, _ := fakePodman(t, "exit 125")
	_, err := cli.ReadImageID(context.Background(), "img")
	if exitErr, ok := errors.AsType[*exec.ExitError](err); !ok || exitErr.ExitCode() != 125 {
		t.Fatalf("got %v", err)
	}
}

func TestPruneImages(t *testing.T) {
	t.Parallel()
	cli, fakeDir := fakePodman(t, "exit 0")
	if err := cli.PruneImages(context.Background(), "curb2.managed=true"); err != nil {
		t.Fatal(err)
	}
	checkArgs(t, fakeDir, pruneArgs("curb2.managed=true"))
}

func TestPruneImagesFailure(t *testing.T) {
	t.Parallel()
	cli, _ := fakePodman(t, "exit 2")
	err := cli.PruneImages(context.Background(), "x=y")
	if _, isExit := errors.AsType[*exec.ExitError](err); !isExit {
		t.Fatalf("got %v", err)
	}
}

func TestBuildImage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
	}{
		{"success", 0},
		{"failure", 3},
	}
	for _, tt := range tests {
		status := tt.status
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := `for last; do :; done
echo "$last" > "$(dirname "$0")/ctx"
ls -A "$last" > "$(dirname "$0")/ls"
cat "$last/Dockerfile" > "$(dirname "$0")/dockerfile"
exit ` + strconv.Itoa(status)
			cli, fakeDir := fakePodman(t, body)
			b := BuildOptions{Tag: "t:1", Dockerfile: "FROM scratch\nLABEL a=b\n", Args: []string{"A=1"}, NoCache: true}
			err := cli.BuildImage(context.Background(), b)
			exitErr, isExit := errors.AsType[*exec.ExitError](err)
			if status == 0 && err != nil {
				t.Fatal(err)
			}
			if status != 0 && (!isExit || exitErr.ExitCode() != status) {
				t.Fatalf("got %v", err)
			}
			contextDir := readLines(t, filepath.Join(fakeDir, "ctx"))[0]
			checkArgs(t, fakeDir, buildArgs(b, contextDir))
			if ls := readLines(t, filepath.Join(fakeDir, "ls")); !slices.Equal(ls, []string{"Dockerfile"}) {
				t.Errorf("context holds %q", ls)
			}
			if data, _ := os.ReadFile(filepath.Join(fakeDir, "dockerfile")); string(data) != b.Dockerfile {
				t.Errorf("Dockerfile %q", data)
			}
			if _, err := os.Stat(contextDir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("context %s not removed: %v", contextDir, err)
			}
		})
	}
}

func TestCancelSendsSIGINT(t *testing.T) {
	t.Parallel()
	body := `d="$(dirname "$0")"
trap 'echo INT > "$d/signal"; exit 130' INT
touch "$d/ready"
while :; do sleep 0.05; done`
	cli, fakeDir := fakePodman(t, body)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := cli.ImageExists(ctx, "img")
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(fakeDir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fake podman did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	err := <-done
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 130 {
		t.Fatalf("got %v, want exit status 130", err)
	}
	if got := readLines(t, filepath.Join(fakeDir, "signal")); !slices.Equal(got, []string{"INT"}) {
		t.Errorf("signal file %q", got)
	}
}
