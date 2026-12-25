package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostTree is a directory that stands in for the root of a host. The home is home/me.
type hostTree struct{ rootDir string }

// newHostTree returns a tree with entries. An entry is one of these, relative to the root:
//
//	DIR/
//	FILE
//	FILE = CONTENT
//	LINK -> TARGET
//
// {root} in a content or a target stands for the root.
func newHostTree(t *testing.T, entries ...string) hostTree {
	t.Helper()
	h := hostTree{physicalPath(t, t.TempDir())}
	makeDirs(t, h.rootDir, "tmp")
	for _, entry := range entries {
		h.add(t, entry)
	}
	return h
}

func (h hostTree) add(t *testing.T, entry string) {
	t.Helper()
	if linkPath, target, ok := strings.Cut(entry, " -> "); ok {
		linkTestPath(t, h.expand(target), h.path(linkPath))
		return
	}
	if strings.HasSuffix(entry, "/") {
		makeDirs(t, h.rootDir, entry)
		return
	}
	filePath, content, _ := strings.Cut(entry, " = ")
	writeTestFile(t, h.path(filePath), h.expand(content))
}

// swap replaces the file or directory at relPath with a link to target.
func (h hostTree) swap(t *testing.T, relPath, target string) {
	t.Helper()
	replaceTestPath(t, h.expand(target), h.path(relPath))
}

func (h hostTree) path(relPath string) string { return filepath.Join(h.rootDir, relPath) }

func (h hostTree) expand(s string) string { return strings.ReplaceAll(s, "{root}", h.rootDir) }

// app returns an app that starts in the directory workDir of the tree.
func (h hostTree) app(t *testing.T, workDir string) *app {
	t.Helper()
	return newTestApp(t, h.path(workDir), map[string]string{"HOME": h.path("home/me")})
}

func (h hostTree) start(t *testing.T, args ...string) startResult {
	t.Helper()
	expanded := make([]string, 0, len(args))
	for _, arg := range args {
		expanded = append(expanded, h.expand(arg))
	}
	return startApp(t, h.app(t, "tmp"), expanded...)
}

// logged returns text with {root} expanded as curb prints it.
func (h hostTree) logged(text string) string {
	return "curb: " + strings.ReplaceAll(h.expand(text), "\n", "\ncurb: ") + "\n"
}

func replaceTestPath(t *testing.T, target, p string) {
	t.Helper()
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	linkTestPath(t, target, p)
}
