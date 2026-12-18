// Build the source inventory independently of TestMain and go test -list.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

func files(tag string) map[string]string {
	args := []string{"list", "-tags=" + tag, "-json=Dir,ImportPath,TestGoFiles,XTestGoFiles"}
	if os.Args[2] == "race" {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, "./...")...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		panic(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	out := make(map[string]string)
	for {
		var pkg struct {
			Dir, ImportPath           string
			TestGoFiles, XTestGoFiles []string
		}
		err := dec.Decode(&pkg)
		if err == io.EOF {
			return out
		}
		if err != nil {
			panic(err)
		}
		for _, name := range append(pkg.TestGoFiles, pkg.XTestGoFiles...) {
			out[filepath.Join(pkg.Dir, name)] = pkg.ImportPath
		}
	}
}

func isTest(name string) bool {
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz"} {
		if suffix, ok := strings.CutPrefix(name, prefix); ok {
			r, _ := utf8.DecodeRuneInString(suffix)
			return !unicode.IsLower(r)
		}
	}
	return false
}

func declarations(file string) []string {
	var names []string
	src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
	if err != nil {
		panic(err)
	}
	for _, decl := range src.Decls {
		f, ok := decl.(*ast.FuncDecl)
		if !ok || f.Recv != nil || !isTest(f.Name.Name) {
			continue
		}
		if f.Name.Name == "TestMain" && len(f.Type.Params.List) == 1 {
			if ptr, ok := f.Type.Params.List[0].Type.(*ast.StarExpr); ok {
				if id, ok := ptr.X.(*ast.SelectorExpr); ok && id.Sel.Name == "M" {
					continue
				}
				if id, ok := ptr.X.(*ast.Ident); ok && id.Name == "M" {
					continue
				}
			}
		}
		names = append(names, f.Name.Name)
	}
	for _, ex := range doc.Examples(src) {
		if ex.Output != "" || ex.EmptyOutput {
			names = append(names, "Example"+ex.Name)
		}
	}
	return names
}

// Keep platform constraints fixed. Include every project-defined tag in
// the file, including provider-specific tags outside the standard profiles.
func platformTags() map[string]bool {
	data, err := exec.Command("go", "tool", "dist", "list").Output()
	if err != nil {
		panic(err)
	}
	fixed := map[string]bool{"unix": true, "cgo": true, "gc": true, "gccgo": true}
	for _, pair := range strings.Fields(string(data)) {
		system, arch, _ := strings.Cut(pair, "/")
		fixed[system], fixed[arch] = true, true
	}
	return fixed
}

func reservedProfile(name string) string {
	for prefix, tag := range map[string]string{"TestLive": "live", "TestIntegration": "integration", "TestE2E": "e2e"} {
		if strings.HasPrefix(name, prefix) {
			return tag
		}
	}
	return ""
}

func target(name string) string {
	if p := reservedProfile(name); p != "" {
		return p
	}
	switch {
	case strings.HasPrefix(name, "Benchmark"):
		return "bench"
	case strings.HasPrefix(name, "Fuzz"):
		return "fuzz"
	default:
		return "test"
	}
}

// A reserved test must be unreachable without its tag and discoverable
// with that tag alone. Other tests must not disappear behind extra tags.
func missed(file, profile string, fixed map[string]bool, expected, selected bool) bool {
	src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		panic(err)
	}
	unique := map[string]bool{}
	for _, group := range src.Comments {
		for _, comment := range group.List {
			if !constraint.IsGoBuild(comment.Text) && !constraint.IsPlusBuild(comment.Text) {
				continue
			}
			expr, err := constraint.Parse(comment.Text)
			if err != nil {
				panic(err)
			}
			expr.Eval(func(tag string) bool {
				if !fixed[tag] && !strings.HasPrefix(tag, "go1.") {
					unique[tag] = true
				}
				return true
			})
		}
	}
	if !expected && !unique[profile] {
		return false
	}
	delete(unique, profile)
	var tags []string
	for name := range unique {
		tags = append(tags, name)
	}
	if len(tags) > 12 {
		panic("too many independent build constraints to prove selection: " + file)
	}
	ctx := build.Default
	dir, name := filepath.Split(file)
	for mask := 0; mask < 1<<len(tags); mask++ {
		ctx.BuildTags = nil
		for i, tag := range tags {
			if mask&(1<<i) != 0 {
				ctx.BuildTags = append(ctx.BuildTags, tag)
			}
		}
		without, err := ctx.MatchFile(dir, name)
		if err != nil {
			panic(err)
		}
		if without {
			if expected {
				return true
			}
			continue
		}
		ctx.BuildTags = append(ctx.BuildTags, profile)
		with, err := ctx.MatchFile(dir, name)
		if err != nil {
			panic(err)
		}
		if with && !selected {
			return true
		}
	}
	return false
}

func checkHidden(active map[string]string, profile string) {
	root, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	fixed := platformTags()
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if file == root {
				return nil
			}
			if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(file, "go.mod")); err == nil {
				return filepath.SkipDir
			} else if !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if !strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		_, selected := active[file]
		names := declarations(file)
		expected, exclusive := false, false
		for _, name := range names {
			if target(name) == profile {
				expected = true
				exclusive = reservedProfile(name) != ""
				break
			}
		}
		if len(names) > 0 && (!selected || exclusive) && missed(file, profile, fixed, expected, selected) {
			return fmt.Errorf("unselected tagged suite in %s: %v", file, names)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	tag := os.Args[1]
	active := files(tag)
	ordinary := active
	if tag != "" {
		ordinary = files("")
	}
	checkHidden(active, os.Args[3])
	for file, pkg := range active {
		_, common := ordinary[file]
		for _, name := range declarations(file) {
			if profile := reservedProfile(name); profile != "" && profile != tag {
				fmt.Fprintf(os.Stderr, "unselected tagged suite: %s requires %s in %s\n", name, profile, file)
				os.Exit(1)
			}
			fmt.Println(pkg, name, common)
		}
	}
}
