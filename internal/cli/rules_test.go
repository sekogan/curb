package cli

import (
	"bufio"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/sekogan/curb"

var allowedModules = []string{"go.yaml.in/yaml/v3"}

var moduleRootDir = filepath.Join("..", "..")

func TestImportsFollowArchitecture(t *testing.T) {
	t.Parallel()
	allowed := readImportTable(t, filepath.Join(moduleRootDir, "docs", "architecture.md"))
	imports := readModuleImports(t, moduleRootDir)
	if len(imports) == 0 {
		t.Fatal("found no packages")
	}
	for pkg, paths := range imports {
		targets, known := allowed[pkg]
		if !known {
			t.Errorf("package %s is missing in the import table", pkg)
			continue
		}
		for _, imp := range paths {
			target, internal := modulePackageName(imp)
			switch {
			case internal && !slices.Contains(targets, target):
				t.Errorf("package %s imports %s: the import table has no such edge", pkg, target)
			case !internal && !isStandardLibrary(imp) && !slices.Contains(allowedModules, imp):
				t.Errorf("package %s imports third-party %s", pkg, imp)
			case !internal && !isStandardLibrary(imp) && !slices.Contains(targets, imp):
				t.Errorf("package %s imports %s: the import table has no such edge", pkg, imp)
			}
		}
	}
}

func readImportTable(t *testing.T, docPath string) map[string][]string {
	t.Helper()
	f, err := os.Open(docPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	table := map[string][]string{}
	inSection, inBlock := false, false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "## "):
			inSection = line == "## Imports"
		case inSection && strings.HasPrefix(line, "```"):
			if inBlock {
				return table
			}
			inBlock = true
		case inSection && inBlock && line != "":
			addTableLine(t, table, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("%s has no import table", docPath)
	return nil
}

func addTableLine(t *testing.T, table map[string][]string, line string) {
	t.Helper()
	from, to, ok := strings.Cut(line, " -> ")
	if !ok {
		t.Fatalf("bad import table line %q", line)
	}
	var targets []string
	if to != "standard library only" {
		targets = splitList(to)
	}
	for _, pkg := range splitList(from) {
		table[pkg] = append(table[pkg], targets...)
	}
}

func splitList(s string) []string {
	var items []string
	for item := range strings.SplitSeq(s, ",") {
		items = append(items, strings.TrimSpace(item))
	}
	return items
}

func readModuleImports(t *testing.T, rootDir string) map[string][]string {
	t.Helper()
	imports := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != rootDir && isSkippedDir(p, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		relDir, err := filepath.Rel(rootDir, filepath.Dir(p))
		if err != nil {
			return err
		}
		pkg := packageName(relDir)
		paths := imports[pkg]
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			paths = append(paths, imp)
		}
		imports[pkg] = paths
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return imports
}

func isSkippedDir(p, name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" {
		return true
	}
	_, err := os.Stat(filepath.Join(p, "go.mod"))
	return err == nil
}

func packageName(dir string) string {
	return strings.TrimPrefix(filepath.ToSlash(dir), "internal/")
}

func modulePackageName(imp string) (string, bool) {
	rest, ok := strings.CutPrefix(imp, modulePath+"/")
	if !ok {
		return "", false
	}
	return strings.TrimPrefix(rest, "internal/"), true
}

func isStandardLibrary(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}
