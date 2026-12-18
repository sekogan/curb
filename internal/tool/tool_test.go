package tool

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func testSpec(name string) Spec {
	return Spec{
		Name:               name,
		Dockerfile:         "FROM scratch\n",
		RequiredFiles:      []RequiredFile{{Path: ".a.json", InitialContent: "{}"}, {Path: "sub/b.txt", InitialContent: "b"}},
		RequiredDirs:       []string{".a", "x/y"},
		ImagePaths:         []string{".local"},
		LatestVersionURL:   "http://127.0.0.1/",
		ParseLatestVersion: func(body []byte) (string, error) { return string(body), nil },
	}
}

func TestNewRegistryRejectsDuplicateName(t *testing.T) {
	t.Parallel()
	if _, err := NewRegistry(testSpec("one"), testSpec("two"), testSpec("one")); err == nil {
		t.Fatal("NewRegistry accepted a duplicate name")
	}
}

func TestNewRegistryRejectsSpecWithoutVersionSource(t *testing.T) {
	t.Parallel()
	noURL := testSpec("one")
	noURL.LatestVersionURL = ""
	noParser := testSpec("one")
	noParser.ParseLatestVersion = nil
	for _, s := range []Spec{noURL, noParser} {
		if _, err := NewRegistry(s); err == nil {
			t.Errorf("NewRegistry accepted %+v", s)
		}
	}
}

func TestRegistryFindAndAll(t *testing.T) {
	t.Parallel()
	r, err := NewRegistry(testSpec("one"), testSpec("two"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range r.All() {
		names = append(names, tl.Name())
	}
	if !slices.Equal(names, []string{"one", "two"}) {
		t.Errorf("All names = %v", names)
	}
	tl, ok := r.Find("two")
	if !ok {
		t.Fatal("Find(two) found nothing")
	}
	if tl.Name() != "two" || tl.Dockerfile() != "FROM scratch\n" {
		t.Errorf("Find(two) = %q %q", tl.Name(), tl.Dockerfile())
	}
	if _, ok := r.Find("three"); ok {
		t.Error("Find(three) found a tool")
	}
	r.All()[0] = Tool{}
	if r.All()[0].Name() != "one" {
		t.Error("All returned the internal slice")
	}
}

func TestRegistryNames(t *testing.T) {
	t.Parallel()
	r, err := NewRegistry(testSpec("one"), testSpec("two"))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Names(); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("Names = %v, want [one two]", got)
	}
	r.Names()[0] = "other"
	if got := r.Names()[0]; got != "one" {
		t.Errorf("Names()[0] = %q after a change of an earlier result, want one", got)
	}
}

func TestNewRegistryCopiesSpecSlices(t *testing.T) {
	t.Parallel()
	s := testSpec("one")
	r, err := NewRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	s.RequiredFiles[0].Path = "changed"
	s.RequiredDirs[0] = "changed"
	s.ImagePaths[0] = "changed"
	tl, _ := r.Find("one")
	want := []string{".a.json", "sub/b.txt", ".a", "x/y", ".local"}
	if got := tl.ProtectedPaths(); !slices.Equal(got, want) {
		t.Errorf("ProtectedPaths = %v, want %v", got, want)
	}
}

func TestPathsAreNewSlices(t *testing.T) {
	t.Parallel()
	r, err := NewRegistry(testSpec("one"))
	if err != nil {
		t.Fatal(err)
	}
	tl, _ := r.Find("one")
	requiredPaths := tl.RequiredPaths()
	if want := []string{".a.json", "sub/b.txt", ".a", "x/y"}; !slices.Equal(requiredPaths, want) {
		t.Fatalf("RequiredPaths = %v, want %v", requiredPaths, want)
	}
	requiredPaths[0] = "changed"
	protectedPaths := tl.ProtectedPaths()
	protectedPaths[0] = "changed"
	if want := []string{".a.json", "sub/b.txt", ".a", "x/y", ".local"}; !slices.Equal(tl.ProtectedPaths(), want) {
		t.Errorf("ProtectedPaths = %v, want %v", tl.ProtectedPaths(), want)
	}
	if want := []string{".a.json", "sub/b.txt", ".a", "x/y"}; !slices.Equal(tl.RequiredPaths(), want) {
		t.Errorf("RequiredPaths = %v, want %v", tl.RequiredPaths(), want)
	}
}

func TestCreateRequiredPaths(t *testing.T) {
	t.Parallel()
	hostHomeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostHomeDir, ".a.json"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(hostHomeDir, ".a"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(testSpec("one"))
	if err != nil {
		t.Fatal(err)
	}
	tl, _ := r.Find("one")
	for range 2 {
		if err := tl.CreateRequiredPaths(hostHomeDir); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{".a.json": "keep", "sub/b.txt": "b"} {
		got, err := os.ReadFile(filepath.Join(hostHomeDir, path))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	for _, relDir := range []string{".a", "x/y"} {
		info, err := os.Stat(filepath.Join(hostHomeDir, relDir))
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			t.Errorf("%s is not a directory", relDir)
		}
	}
}

func TestCreateRequiredPathsFails(t *testing.T) {
	t.Parallel()
	hostHomeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostHomeDir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(testSpec("one"))
	if err != nil {
		t.Fatal(err)
	}
	tl, _ := r.Find("one")
	if err := tl.CreateRequiredPaths(hostHomeDir); err == nil {
		t.Error("CreateRequiredPaths made a dir under a file")
	}
}
