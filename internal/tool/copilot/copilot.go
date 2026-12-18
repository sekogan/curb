// Package copilot states all that curb knows about copilot.
package copilot

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/sekogan/curb/internal/tool"
)

//go:embed Dockerfile
var dockerfile string

const latestVersionURL = "https://registry.npmjs.org/-/package/@github/copilot/dist-tags"

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.+-]+)?$`)

// Spec returns what curb knows about copilot.
// The version parser accepts 1.2.3 with an optional suffix. The suffix
// starts with - and holds letters, digits and . + -.
func Spec() tool.Spec {
	return tool.Spec{
		Name:               "copilot",
		Dockerfile:         dockerfile,
		RequiredDirs:       []string{".copilot"},
		LatestVersionURL:   latestVersionURL,
		ParseLatestVersion: parseLatestVersion,
	}
}

func parseLatestVersion(body []byte) (string, error) {
	var tags struct {
		Latest string `json:"latest"`
	}
	if err := json.Unmarshal(body, &tags); err != nil {
		return "", fmt.Errorf("invalid copilot dist-tags: %w", err)
	}
	if !versionPattern.MatchString(tags.Latest) {
		return "", fmt.Errorf("invalid copilot version %q", tags.Latest)
	}
	return tags.Latest, nil
}
