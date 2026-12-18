package copilot

import (
	"slices"
	"strings"
	"testing"
)

func TestParseLatestVersion(t *testing.T) {
	t.Parallel()
	valid := []struct{ body, want string }{
		{`{"latest":"0.0.339"}`, "0.0.339"},
		{`{"latest": "1.2.3", "prerelease": "1.2.4-0"}` + "\n", "1.2.3"},
		{`{"prerelease":"x","latest":"1.2.3-beta.1+b2"}`, "1.2.3-beta.1+b2"},
	}
	for _, tc := range valid {
		got, err := parseLatestVersion([]byte(tc.body))
		if err != nil || got != tc.want {
			t.Errorf("parseLatestVersion(%q) = %q, %v, want %q", tc.body, got, err, tc.want)
		}
	}
	invalid := []string{
		"",
		"1.2.3",
		`{"latest":"1.2.3"`,
		`{}`,
		`{"prerelease":"1.2.3"}`,
		`{"latest":""}`,
		`{"latest":123}`,
		`{"latest":"1.2"}`,
		`{"latest":"1.2.3.4"}`,
		`{"latest":"v1.2.3"}`,
		`{"latest":"1.2.3-"}`,
		`{"latest":" 1.2.3"}`,
		`["1.2.3"]`,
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
		`ENTRYPOINT ["copilot", "--yolo"]`,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("Dockerfile has no line %q", want)
		}
	}
}
