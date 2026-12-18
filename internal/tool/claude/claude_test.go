package claude

import (
	"slices"
	"strings"
	"testing"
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
