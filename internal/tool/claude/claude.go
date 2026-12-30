// Package claude states all that curb knows about claude.
package claude

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/sekogan/curb/internal/tool"
)

//go:embed Dockerfile
var dockerfile string

const latestVersionURL = "https://downloads.claude.ai/claude-code-releases/latest"

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.+-]+)?$`)

// Spec returns what curb knows about claude.
// The version parser accepts 1.2.3 with an optional suffix. The suffix
// starts with - and holds letters, digits and . + -.
func Spec() tool.Spec {
	return tool.Spec{
		Name:               "claude",
		Dockerfile:         dockerfile,
		RequiredFiles:      []tool.RequiredFile{{Path: ".claude.json", InitialContent: "{}"}},
		RequiredDirs:       []string{".claude"},
		ImagePaths:         []string{".local/bin/claude", ".local/share/claude", ".local/state/claude"},
		LatestVersionURL:   latestVersionURL,
		ParseLatestVersion: parseLatestVersion,
	}
}

func parseLatestVersion(body []byte) (string, error) {
	version := strings.TrimSpace(string(body))
	if !versionPattern.MatchString(version) {
		return "", fmt.Errorf("invalid claude version %q", version)
	}
	return version, nil
}
