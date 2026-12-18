package cli

import (
	"bufio"
	"errors"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sekogan/curb/internal/tool"
	"github.com/sekogan/curb/internal/tool/claude"
	"github.com/sekogan/curb/internal/tool/copilot"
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
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if p != rootDir && isSkippedDir(p, d.Name()) {
			return filepath.SkipDir
		}
		pkg, err := build.ImportDir(p, 0)
		if _, ok := errors.AsType[*build.NoGoError](err); ok {
			return nil
		}
		if err != nil {
			return err
		}
		relDir, err := filepath.Rel(rootDir, p)
		if err != nil {
			return err
		}
		imports[packageName(relDir)] = pkg.Imports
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

func newTestRegistry(t *testing.T) *tool.Registry {
	t.Helper()
	registry, err := tool.NewRegistry(claude.Spec(), copilot.Spec())
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestToolDockerfilesFollowTheContract(t *testing.T) {
	t.Parallel()
	for _, tl := range newTestRegistry(t).All() {
		lines := strings.Split(tl.Dockerfile(), "\n")
		for _, want := range []string{
			"ARG COMMON_IMAGE=curb-common:latest",
			"FROM ${COMMON_IMAGE}",
			"ARG USER_NAME=user",
			"ARG TOOL_VERSION",
		} {
			if !slices.Contains(lines, want) {
				t.Errorf("%s Dockerfile has no line %q", tl.Name(), want)
			}
		}
	}
}

func TestToolNamesStayInToolPackages(t *testing.T) {
	t.Parallel()
	var names, toolDirs []string
	for _, tl := range newTestRegistry(t).All() {
		names = append(names, strings.ToLower(tl.Name()))
		toolDirs = append(toolDirs, filepath.Join(moduleRootDir, "internal", "tool", tl.Name()))
	}
	cliDir := filepath.Join(moduleRootDir, "internal", "cli")
	internalDir := filepath.Join(moduleRootDir, "internal") + string(filepath.Separator)
	scanned := 0
	err := filepath.WalkDir(moduleRootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != moduleRootDir && (isSkippedDir(p, d.Name()) || slices.Contains(toolDirs, p)) {
				return filepath.SkipDir
			}
			return nil
		}
		var texts []sourceText
		switch {
		case strings.HasSuffix(p, "_test.go"):
			return nil
		case strings.HasSuffix(p, ".go"):
			texts, err = goSourceTexts(p, filepath.Dir(p) == cliDir, names)
		case strings.HasPrefix(p, internalDir):
			texts, err = fileLines(p)
		default:
			return nil
		}
		if err != nil {
			return err
		}
		scanned++
		for _, text := range texts {
			lower := strings.ToLower(text.text)
			for _, name := range names {
				if strings.Contains(lower, name) {
					t.Errorf("%s: %s %q names tool %s", text.pos, text.kind, text.text, name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("found no files")
	}
}

type sourceText struct {
	pos, kind, text string
}

func goSourceTexts(path string, isCLI bool, names []string) ([]sourceText, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var texts []sourceText
	add := func(pos token.Pos, kind, text string) {
		texts = append(texts, sourceText{fset.Position(pos).String(), kind, text})
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			add(c.Pos(), "comment", c.Text)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return !isCLI
		case *ast.SelectorExpr:
			if isCLI && isSpecCall(n, names) {
				return false
			}
		case *ast.Ident:
			add(n.Pos(), "identifier", n.Name)
		case *ast.BasicLit:
			if n.Kind == token.STRING || n.Kind == token.CHAR {
				add(n.Pos(), "literal", n.Value)
			}
		}
		return true
	})
	return texts, nil
}

func isSpecCall(sel *ast.SelectorExpr, names []string) bool {
	pkg, ok := sel.X.(*ast.Ident)
	return ok && sel.Sel.Name == "Spec" && slices.Contains(names, pkg.Name)
}

func fileLines(path string) ([]sourceText, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var texts []sourceText
	for i, line := range strings.Split(string(data), "\n") {
		texts = append(texts, sourceText{path + ":" + strconv.Itoa(i+1), "line", line})
	}
	return texts, nil
}
