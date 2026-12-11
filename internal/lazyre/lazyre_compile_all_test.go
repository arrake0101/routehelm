package lazyre

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type extractedPattern struct {
	File    string
	Line    int
	Pattern string
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate go.mod above %s", thisFile)
		}
		dir = parent
	}
}

func evalStringConstExpr(expr ast.Expr, consts map[string]string) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.ParenExpr:
		return evalStringConstExpr(e.X, consts)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, okL := evalStringConstExpr(e.X, consts)
		right, okR := evalStringConstExpr(e.Y, consts)
		if !okL || !okR {
			return "", false
		}
		return left + right, true
	case *ast.Ident:
		if v, ok := consts[e.Name]; ok {
			return v, true
		}
		return "", false
	default:
		return "", false
	}
}

func collectPackageStringConsts(files []*ast.File) map[string]string {
	consts := make(map[string]string)
	// Multi-pass resolution to handle chained string const references in the same package.
	for pass := 0; pass < 4; pass++ {
		changed := false
		for _, f := range files {
			for _, decl := range f.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok || len(vs.Values) != len(vs.Names) {
						continue
					}
					for i, name := range vs.Names {
						if _, exists := consts[name.Name]; exists {
							continue
						}
						if val, ok := evalStringConstExpr(vs.Values[i], consts); ok {
							consts[name.Name] = val
							changed = true
						}
					}
				}
			}
		}
		if !changed {
			break
		}
	}
	return consts
}

func resolveLazyreAlias(f *ast.File) (alias string, imported bool) {
	for _, imp := range f.Imports {
		pathVal, err := strconv.Unquote(imp.Path.Value)
		if err != nil || pathVal != "routehelm/internal/lazyre" {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name, true
		}
		return "lazyre", true
	}
	return "", false
}

func extractLazyrePatternsFromFile(fset *token.FileSet, f *ast.File, relPath string, consts map[string]string) ([]extractedPattern, []string) {
	alias, imported := resolveLazyreAlias(f)
	samePkg := f.Name != nil && f.Name.Name == "lazyre"
	if !imported && !samePkg {
		return nil, nil
	}

	isLazyreRegexpType := func(expr ast.Expr) bool {
		switch t := expr.(type) {
		case *ast.SelectorExpr:
			id, ok := t.X.(*ast.Ident)
			return ok && imported && id.Name == alias && t.Sel.Name == "Regexp"
		case *ast.Ident:
			return samePkg && t.Name == "Regexp"
		default:
			return false
		}
	}

	isLazyreNewCall := func(expr ast.Expr) bool {
		switch fn := expr.(type) {
		case *ast.SelectorExpr:
			id, ok := fn.X.(*ast.Ident)
			return ok && imported && id.Name == alias && fn.Sel.Name == "New"
		case *ast.Ident:
			return samePkg && fn.Name == "New"
		default:
			return false
		}
	}

	var found []extractedPattern
	var errs []string

	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CompositeLit:
			if !isLazyreRegexpType(node.Type) {
				return true
			}
			pos := fset.Position(node.Pos())
			var patExpr ast.Expr
			for i, elt := range node.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Pattern" {
						patExpr = kv.Value
						break
					}
				} else if i == 0 {
					patExpr = elt
					break
				}
			}
			if patExpr == nil {
				errs = append(errs, fmt.Sprintf("%s:%d: lazyre.Regexp literal missing Pattern", relPath, pos.Line))
				return true
			}
			pat, ok := evalStringConstExpr(patExpr, consts)
			if !ok {
				errs = append(errs, fmt.Sprintf("%s:%d: lazyre.Regexp Pattern is not a static string constant", relPath, pos.Line))
				return true
			}
			found = append(found, extractedPattern{File: relPath, Line: pos.Line, Pattern: pat})

		case *ast.CallExpr:
			if !isLazyreNewCall(node.Fun) || len(node.Args) == 0 {
				return true
			}
			pos := fset.Position(node.Pos())
			pat, ok := evalStringConstExpr(node.Args[0], consts)
			if !ok {
				errs = append(errs, fmt.Sprintf("%s:%d: lazyre.New argument is not a static string constant", relPath, pos.Line))
				return true
			}
			found = append(found, extractedPattern{File: relPath, Line: pos.Line, Pattern: pat})
		}
		return true
	})

	return found, errs
}

func TestCompileAllRepoLazyRegexps(t *testing.T) {
	root := findRepoRoot(t)
	skipDirs := map[string]bool{
		".git":         true,
		"frontend":     true,
		"node_modules": true,
		"vendor":       true,
		"bin":          true,
		"build":        true,
		"dist":         true,
		".spec":        true,
		".specflow":    true,
		".visual-audit": true,
	}

	dirFiles := make(map[string][]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dir := filepath.Dir(path)
		dirFiles[dir] = append(dirFiles[dir], path)
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir %s: %v", root, err)
	}

	var allPatterns []extractedPattern
	var extractErrors []string

	for _, paths := range dirFiles {
		fset := token.NewFileSet()
		parsed := make([]*ast.File, 0, len(paths))
		relPaths := make([]string, 0, len(paths))
		for _, p := range paths {
			af, perr := parser.ParseFile(fset, p, nil, 0)
			if perr != nil {
				t.Fatalf("parse %s: %v", p, perr)
			}
			rel, _ := filepath.Rel(root, p)
			parsed = append(parsed, af)
			relPaths = append(relPaths, filepath.ToSlash(rel))
		}
		consts := collectPackageStringConsts(parsed)
		for i, af := range parsed {
			pats, errs := extractLazyrePatternsFromFile(fset, af, relPaths[i], consts)
			allPatterns = append(allPatterns, pats...)
			extractErrors = append(extractErrors, errs...)
		}
	}

	for _, msg := range extractErrors {
		t.Error(msg)
	}

	const minExpectedPatterns = 150
	if len(allPatterns) < minExpectedPatterns {
		t.Fatalf("AST scanner found only %d lazyre patterns (expected >= %d); check AST extraction logic", len(allPatterns), minExpectedPatterns)
	}

	for _, item := range allPatterns {
		if item.Pattern == "" {
			t.Errorf("%s:%d: empty lazyre pattern", item.File, item.Line)
			continue
		}
		if _, err := regexp.Compile(item.Pattern); err != nil {
			t.Errorf("%s:%d: invalid lazyre pattern %q: %v", item.File, item.Line, item.Pattern, err)
		}
	}

	t.Logf("Compiled and verified %d lazyre patterns across repository", len(allPatterns))
}

func TestExtractLazyrePatternsDetectsInvalidAndConcat(t *testing.T) {
	src := `package sample
import "routehelm/internal/lazyre"
const prefix = "^foo"
var (
	a = lazyre.Regexp{Pattern: prefix + ` + "`-([0-9]+)$`" + `}
	b = lazyre.Regexp{Pattern: "[unclosed"}
)
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "sample.go", src, 0)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	consts := collectPackageStringConsts([]*ast.File{af})
	pats, errs := extractLazyrePatternsFromFile(fset, af, "sample.go", consts)
	if len(errs) != 0 {
		t.Fatalf("unexpected extraction errors: %v", errs)
	}
	if len(pats) != 2 {
		t.Fatalf("expected 2 patterns, got %d", len(pats))
	}
	if pats[0].Pattern != `^foo-([0-9]+)$` {
		t.Fatalf("unexpected const+concat pattern: %q", pats[0].Pattern)
	}
	if _, err := regexp.Compile(pats[0].Pattern); err != nil {
		t.Fatalf("expected valid pattern 0: %v", err)
	}
	if _, err := regexp.Compile(pats[1].Pattern); err == nil {
		t.Fatalf("expected invalid pattern 1 to fail regexp.Compile")
	}
}
