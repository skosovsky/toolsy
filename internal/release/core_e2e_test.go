//go:build e2e

package release_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func consumeCore(t *testing.T, version string, warm []string) {
	// Arrange: use only the verified module cache. No development replacements.
	const core = "github.com/skosovsky/toolsy"
	dir := t.TempDir()
	env := append([]string{"GOWORK=off"}, warm...)
	env = append(env, "GOPROXY=off")
	command(t, dir, env, "go", "mod", "init", "example.invalid/coreconsumer")
	command(t, dir, env, "go", "mod", "edit", "-require="+core+"@"+version)
	gen := filepath.Join(dir, "toolsy-gen")
	command(t, dir, env, "go", "build", "-mod=mod", "-o", gen, core+"/cmd/toolsy-gen")
	write(
		t,
		filepath.Join(dir, "presence.json"),
		read(t, filepath.Join(repoRoot(t), "examples/generated_presence/presence.json")),
	)
	write(t, filepath.Join(dir, "main.go"), []byte(`package main
import (
	"context"
	"github.com/skosovsky/toolsy"
)
type handler struct{}
func (handler) Execute(context.Context, PresenceInput) (string, error) { return "ok", nil }
func main() {
	tool, err := NewPresenceTool(handler{})
	if err != nil { panic(err) }
	reg, err := toolsy.NewRegistry(tool)
	if err != nil { panic(err) }
	if names := reg.ToolNames(); len(names) != 1 || names[0] != "presence" { panic("wrong registry") }
}
`))

	// Act.
	command(t, dir, env, gen, "presence.json")
	path := filepath.Join(dir, "presence_gen.go")
	first := read(t, path)
	command(t, dir, env, gen, "presence.json")
	command(t, dir, env, "go", "mod", "tidy")
	command(t, dir, env, "go", "run", "-mod=readonly", ".")

	// Assert.
	if !bytes.Equal(first, read(t, path)) {
		t.Fatal("generator output changed on the second pass")
	}
	checkResolvedModules(t, dir, env, []string{core}, version)
	want := map[string]bool{
		"example.invalid/coreconsumer": true, core: true,
		"github.com/google/jsonschema-go": true, "github.com/santhosh-tekuri/jsonschema/v6": true,
		"golang.org/x/text": true,
	}
	deps := command(t, dir, env, "go", "list", "-deps", "-f", "{{with .Module}}{{.Path}}{{end}}", ".")
	seen := make(map[string]bool)
	for dep := range strings.FieldsSeq(deps) {
		if !want[dep] {
			t.Fatalf("unexpected core dependency %s", dep)
		}
		seen[dep] = true
	}
	if len(seen) != len(want) {
		t.Fatalf("incomplete core graph: %v", seen)
	}
}
