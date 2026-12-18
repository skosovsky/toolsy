package release_test

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

func TestModulePathsMatchRepositoryDirectories(t *testing.T) {
	// Arrange.
	root := repoRoot(t)
	modules := strings.Fields(command(t, root, nil, "make", "--no-print-directory", "-s", "modules"))
	rootPath := ""
	// Act / Assert: every automatically discovered module has its directory-based path.
	for _, dir := range modules {
		path := filepath.Join(root, dir, "go.mod")
		manifest, err := modfile.Parse(path, read(t, path), nil)
		if err != nil {
			t.Fatal(err)
		}
		if manifest.Module == nil {
			t.Fatalf("%s has no module directive", dir)
		}
		if dir == "." {
			rootPath = manifest.Module.Mod.Path
			continue
		}
		if rootPath == "" || manifest.Module.Mod.Path != rootPath+"/"+dir {
			t.Fatalf("%s: unexpected module path %s", dir, manifest.Module.Mod.Path)
		}
	}
}

func TestFixtureIgnoresInheritedGitRewrites(t *testing.T) {
	// Arrange: both destinations are local. Do not contact either.
	dir := t.TempDir()
	remote := filepath.Join(dir, "remote.git")
	other := filepath.Join(dir, "other.git")
	config := filepath.Join(dir, "global")
	write(t, config, []byte("[url \""+other+"\"]\n\tinsteadOf = "+remote+"\n"))
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+other+".pushInsteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", remote)

	// Act.
	command(t, dir, nil, "git", "init", "--quiet", "-b", "main")
	command(t, dir, nil, "git", "remote", "add", "origin", remote)
	fetch := command(t, dir, nil, "git", "remote", "get-url", "--all", "origin")
	push := command(t, dir, nil, "git", "remote", "get-url", "--push", "--all", "origin")

	// Assert.
	if fetch != remote || push != remote {
		t.Fatalf("fixture inherited rewrite: fetch=%q push=%q", fetch, push)
	}
}
