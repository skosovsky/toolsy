// Report test declarations in files added by a build profile, even when a
// mutually exclusive default file declares a test with the same name.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func files(tag string) map[string]string {
	args := []string{"list", "-tags=" + tag, "-json=Dir,ImportPath,TestGoFiles,XTestGoFiles"}
	if os.Args[1] != "fuzz" {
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

func main() {
	ordinary := files("")
	for file, pkg := range files(os.Args[1]) {
		if _, exists := ordinary[file]; exists {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			panic(err)
		}
		for _, decl := range src.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil {
				fmt.Println(pkg, f.Name.Name)
			}
		}
	}
}
