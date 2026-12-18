// Write the exact Go module archive for a committed or staged Git tree.
package main

import (
	"log"
	"os"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

func main() {
	dir, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	m := module.Version{Path: os.Args[1], Version: os.Args[2]}
	subdir := os.Args[4]
	if subdir == "." {
		subdir = ""
	}
	if err := modzip.CreateFromVCS(os.Stdout, m, dir, os.Args[3], subdir); err != nil {
		log.Fatal(err)
	}
}
