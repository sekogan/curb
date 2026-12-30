package claude

import (
	"slices"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/mount"
)

func TestParseLatestVersion(t *testing.T) {
	t.Parallel()
	valid := []struct{ body, want string }{
		{"2.0.14", "2.0.14"},
		{"2.0.14\n", "2.0.14"},
		{" 10.20.30 \r\n", "10.20.30"},
		{"1.2.3-beta.1+b2", "1.2.3-beta.1+b2"},
		{"1.2.3-rc-1", "1.2.3-rc-1"},
	}
	for _, tc := range valid {
		got, err := parseLatestVersion([]byte(tc.body))
		if err != nil || got != tc.want {
			t.Errorf("parseLatestVersion(%q) = %q, %v, want %q", tc.body, got, err, tc.want)
		}
	}
	invalid := []string{
		"", "\n", "1.2", "1.2.3.4", "v1.2.3", "1.2.3-", "1..2.3", "1.2.3+b1",
		"1.2.3 4", "1.2.3\n1.2.4", "1.2.3-a/b", "<html>1.2.3</html>",
	}
	for _, body := range invalid {
		if got, err := parseLatestVersion([]byte(body)); err == nil {
			t.Errorf("parseLatestVersion(%q) = %q, want an error", body, got)
		}
	}
}

func TestDockerfile(t *testing.T) {
	t.Parallel()
	lines := strings.Split(dockerfile, "\n")
	for _, want := range []string{
		`ENV PATH="/home/${USER_NAME}/.local/bin:${PATH}"`,
		`ENTRYPOINT ["claude", "--dangerously-skip-permissions"]`,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("Dockerfile has no line %q", want)
		}
	}
}

func TestImagePathsProtectOnlyClaude(t *testing.T) {
	t.Parallel()
	var protectedPaths []string
	for _, path := range Spec().ImagePaths {
		protectedPaths = append(protectedPaths, "/home/dev/"+path)
	}
	tests := []struct {
		containerPath string
		wantErr       bool
	}{
		{"/home/dev/.local", true},
		{"/home/dev/.local/bin", true},
		{"/home/dev/.local/bin/claude", true},
		{"/home/dev/.local/share", true},
		{"/home/dev/.local/share/claude/versions", true},
		{"/home/dev/.local/state", true},
		{"/home/dev/.local/state/claude/locks", true},
		{"/home/dev/.local/bin/other", false},
		{"/home/dev/.local/share/other", false},
		{"/home/dev/.local/share/claude-other", false},
		{"/home/dev/.local/state/other", false},
	}
	for _, tt := range tests {
		m := mount.Mount{HostPath: "/data", ContainerPath: tt.containerPath, Relabel: true}
		err := mount.CheckMounts([]mount.Mount{m}, "/work", protectedPaths)
		if (err != nil) != tt.wantErr {
			t.Errorf("CheckMounts(%q) error = %v, want an error: %t", tt.containerPath, err, tt.wantErr)
		}
	}
}
