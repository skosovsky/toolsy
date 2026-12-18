// Build the source inventory independently of TestMain and go test -list.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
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

// A conjunction such as live && !race must not disappear from both lists.
// Hold OS and architecture fixed and vary the verification profile tags.
func requiresProfile(file, profile string) bool {
	ctx := build.Default
	dir, name := filepath.Split(file)
	tags := []string{"race", "integration", "e2e", "live", "fuzz"}
	for mask := 0; mask < 1<<len(tags); mask++ {
		ctx.BuildTags = nil
		for i, tag := range tags {
			if mask&(1<<i) != 0 && tag != profile {
				ctx.BuildTags = append(ctx.BuildTags, tag)
			}
		}
		without, err := ctx.MatchFile(dir, name)
		if err != nil {
			panic(err)
		}
		if without {
			continue
		}
		ctx.BuildTags = append(ctx.BuildTags, profile)
		with, err := ctx.MatchFile(dir, name)
		if err != nil {
			panic(err)
		}
		if with {
			return true
		}
	}
	return false
}

func checkHidden(active map[string]string, tag string) {
	root, err := os.Getwd()
	if err != nil {
		panic(err)
	}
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
		if _, ok := active[file]; ok || !strings.HasSuffix(name, "_test.go") {
			return nil
		}
		if requiresProfile(file, tag) {
			if names := declarations(file); len(names) > 0 {
				return fmt.Errorf("unselected tagged suite in %s: %v", file, names)
			}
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
		checkHidden(active, tag)
	}
	for file, pkg := range active {
		_, common := ordinary[file]
		for _, name := range declarations(file) {
			fmt.Println(pkg, name, common)
		}
	}
}
