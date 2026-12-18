// Build the source inventory independently of TestMain and go test -list.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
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

func main() {
	tag := os.Args[1]
	active := files(tag)
	ordinary := active
	if tag != "" {
		ordinary = files("")
	}
	for file, pkg := range active {
		_, common := ordinary[file]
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
			fmt.Println(pkg, f.Name.Name, common)
		}
		for _, ex := range doc.Examples(src) {
			if ex.Output != "" || ex.EmptyOutput {
				fmt.Println(pkg, "Example"+ex.Name, common)
			}
		}
	}
}
