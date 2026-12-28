//go:build e2e

package release_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseAnswer() string {
	if answer, ok := os.LookupEnv("TOOLSY_RELEASE_FIXTURE_ANSWER"); ok {
		return answer
	}
	return "y\n"
}

func TestE2EReleaseCancelPreservesCaller(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	write(t, filepath.Join(f.repo, "private.txt"), []byte("private\n"))
	before := command(t, f.repo, nil, "git", "status", "--porcelain")
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "n\n")
	// Act.
	out, err := f.invoke(t, "patch", f.source)
	// Assert.
	if err == nil || !strings.Contains(out, "candidate retained") {
		t.Fatalf("%v %s", err, out)
	}
	if got := command(t, f.repo, nil, "git", "status", "--porcelain"); got != before {
		t.Fatal("source files changed")
	}
	if got := command(t, f.repo, nil, "git", "rev-parse", "HEAD"); got != f.source {
		t.Fatal("source HEAD changed")
	}
	if got := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote); got != f.initialRefs {
		t.Fatal("cancel published refs")
	}
	candidate := string(read(t, filepath.Join(f.repo, ".git/library-releases/active/candidate")))
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "y\n")
	if out, err = f.invoke(t, "resume"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := string(read(t, filepath.Join(f.repo, ".git/library-releases/active/candidate"))); got != candidate {
		t.Fatal("resume replaced candidate")
	}
}

func TestE2EReleaseRejectsWrongModulePath(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	write(t, filepath.Join(f.repo, "packages/test/go.mod"), []byte("module example.invalid/wrong\n\ngo 1.27.5\n"))
	command(t, f.repo, nil, "git", "add", ".")
	command(t, f.repo, nil, "git", "commit", "--no-gpg-sign", "-m", "invalid module")
	source := command(t, f.repo, nil, "git", "rev-parse", "HEAD")
	// Act.
	out, err := f.invoke(t, "patch", source)
	// Assert.
	if err == nil || !strings.Contains(out, "unexpected module path") {
		t.Fatalf("%v %s", err, out)
	}
	if got := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote); got != f.initialRefs {
		t.Fatal("invalid module published")
	}
}

func snapshotCaller(t *testing.T, repo string) string {
	t.Helper()
	var snapshot strings.Builder
	snapshot.WriteString(command(t, repo, nil, "git", "status", "--porcelain"))
	snapshot.WriteString(command(t, repo, nil, "git", "rev-parse", "HEAD"))
	snapshot.WriteString(command(t, repo, nil, "git", "rev-parse", "--symbolic-full-name", "HEAD"))
	snapshot.WriteString(command(t, repo, nil, "git", "show-ref"))
	index := sha256.Sum256(read(t, filepath.Join(repo, ".git/index")))
	snapshot.WriteString(hex.EncodeToString(index[:]))
	err := filepath.WalkDir(repo, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		relative, relErr := filepath.Rel(repo, path)
		if relErr != nil {
			return relErr
		}
		info, statErr := entry.Info()
		if statErr != nil {
			return statErr
		}
		sum := sha256.Sum256(read(t, path))
		snapshot.WriteString(relative + " " + info.Mode().String() + " " + hex.EncodeToString(sum[:]))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.String()
}

func TestE2EReleaseUnsignedBreak(t *testing.T) {
	// Arrange: enable signing and reserve the last published minor on a disposable bare remote.
	f := newReleaseFixture(t)
	command(t, f.repo, nil, "git", "--git-dir="+f.remote, "update-ref", "refs/tags/v0.20.9", "main")
	command(t, f.repo, nil, "git", "--git-dir="+f.remote, "update-ref", "refs/tags/packages/refs/tags/v0.88.8", "main")
	write(t, filepath.Join(f.repo, "docs/releases/v0.21.0/NOTICE.md"), []byte("v0.21.0"))
	command(t, f.repo, nil, "git", "add", "docs")
	command(t, f.repo, nil, "git", "commit", "--no-gpg-sign", "-m", "notice")
	for _, key := range []string{"commit.gpgSign", "push.gpgSign", "tag.gpgSign"} {
		command(t, f.repo, nil, "git", "config", key, "true")
	}
	command(t, f.repo, nil, "git", "config", "gpg.program", "/nonexistent/fixture")
	source := command(t, f.repo, nil, "git", "rev-parse", "HEAD")
	before := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote)
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "n\n")
	// Act.
	out, err := f.invoke(t, "break", source)
	// Assert.
	if err == nil || !strings.Contains(out, "candidate retained") ||
		command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote) != before {
		t.Fatalf("refusal: %v %s", err, out)
	}
	record := filepath.Join(f.repo, ".git/library-releases/active")
	candidate := strings.TrimSpace(string(read(t, filepath.Join(record, "candidate"))))
	if candidate == source {
		t.Fatal("missing manifest commit")
	}
	checkout := filepath.Join(record, "checkout")
	other := filepath.Join(t.TempDir(), "other repo.git")
	command(t, f.repo, nil, "git", "init", "--bare", other)
	for _, dir := range []string{f.repo, checkout} {
		t.Run("remote-name-"+filepath.Base(dir), func(t *testing.T) {
			// Arrange: an explicit Git destination can also be a configured remote name.
			section := "remote." + f.remote
			command(t, dir, nil, "git", "config", section+".url", f.remote)
			command(t, dir, nil, "git", "config", section+".pushurl", other)
			defer command(t, dir, nil, "git", "config", "--remove-section", section)
			// Act.
			reply, failure := f.invoke(t, "resume")
			// Assert.
			if failure == nil || !strings.Contains(reply, "URL shadows a remote name") ||
				command(t, f.repo, nil, "git", "ls-remote", "--refs", other) != "" {
				t.Fatalf("ambiguous remote: %v %s", failure, reply)
			}
		})
	}
	rule := "url." + other + ".pushInsteadOf"
	command(t, checkout, nil, "git", "config", rule, f.remote)
	if out, err = f.invoke(t, "resume"); err == nil || !strings.Contains(out, "rewrite") {
		t.Fatalf("redirect accepted: %v %s", err, out)
	}
	command(t, checkout, nil, "git", "config", "--unset", rule)
	command(t, checkout, nil, "git", "config", "push.followTags", "true")
	command(t, checkout, nil, "git", "tag", "-a", "extra", "-m", "unconfirmed")
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "y\n")
	if out, err = f.invoke(t, "resume"); err != nil {
		t.Fatal(out)
	}
	for _, ref := range []string{"refs/tags/v0.21.0", "refs/tags/packages/test/v0.21.0"} {
		if command(t, f.repo, nil, "git", "--git-dir="+f.remote, "rev-parse", ref) != candidate {
			t.Fatalf("wrong ref %s", ref)
		}
	}
	if strings.Contains(command(t, f.repo, nil, "git", "--git-dir="+f.remote, "cat-file", "-p", candidate), "gpgsig") {
		t.Fatal("signed candidate")
	}
	if strings.Contains(command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote), "refs/tags/extra") {
		t.Fatal("unconfirmed tag published")
	}
	write(t, filepath.Join(record, "verified"), []byte("mismatch"))
	if out, err = f.invoke(t, "resume"); err == nil || !strings.Contains(out, "unverified") {
		t.Fatalf("unverified complete: %v %s", err, out)
	}
}

func TestE2EReleasePreflight(t *testing.T) {
	for _, mode := range []string{"missing-notice", "insteadOf", "pushInsteadOf"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			f := newReleaseFixture(t)
			op := "break"
			if mode != "missing-notice" {
				op = "patch"
				command(t, f.repo, nil, "git", "config", "url.ssh://fixture.invalid/."+mode, f.remote)
			}
			// Act.
			out, err := f.invoke(t, op, f.source)
			// Assert.
			if err == nil || (!strings.Contains(out, "NOTICE") && !strings.Contains(out, "rewrite")) {
				t.Fatalf("preflight: %v %s", err, out)
			}
			if _, err := os.Stat(filepath.Join(f.repo, ".git/library-releases/active")); !os.IsNotExist(err) {
				t.Fatal("preflight activated a transaction")
			}
			if got := command(
				t,
				filepath.Dir(f.remote),
				nil,
				"git",
				"ls-remote",
				"--refs",
				f.remote,
			); got != f.initialRefs {
				t.Fatal("unexpected publication")
			}
		})
	}
}

func TestE2EReleaseAbandonFailedGraph(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	adapter := filepath.Join(f.repo, "packages/test/adapter.go")
	original := read(t, adapter)
	write(t, adapter, []byte("package adapter\nvar _ = missingSymbol\n"))
	command(t, f.repo, nil, "git", "commit", "--no-gpg-sign", "-am", "broken consumer")
	// Act.
	out, err := f.invoke(t, "patch")
	// Assert.
	if err == nil || !strings.Contains(out, "missingSymbol") {
		t.Fatalf("consumer: %v %s", err, out)
	}
	if out, err = f.invoke(t, "resume"); err == nil || !strings.Contains(out, "missingSymbol") {
		t.Fatalf("resume skipped incomplete gate: %v %s", err, out)
	}
	if got := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote); got != f.initialRefs {
		t.Fatal("failed consumer was published")
	}
	command(t, f.repo, nil, "git", "--git-dir="+f.remote, "update-ref", "refs/tags/retired/v0.0.1", "main")
	t.Run("unknown remote tag", func(t *testing.T) {
		rejectLookup(t, "awk", " r=refs/tags/")
		output, failure := f.invoke(t, "abandon")
		if failure == nil || !strings.Contains(output, "cannot verify remote refs") {
			t.Fatalf("unproven absence: %v %s", failure, output)
		}
	})
	if out, err = f.invoke(t, "abandon"); err != nil {
		t.Fatal(out)
	}
	write(t, adapter, original)
	command(t, f.repo, nil, "git", "commit", "--no-gpg-sign", "-am", "repair")
	if out, err = f.invoke(t, "patch"); err != nil {
		t.Fatal(out)
	}
}

func TestE2EReleaseResumeRechecksVersionAndReceipt(t *testing.T) {
	for _, mode := range []string{"new-root-tag", "receipt", "untracked"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			f := newReleaseFixture(t)
			t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "n\n")
			if out, err := f.invoke(t, "patch"); err == nil || !strings.Contains(out, "candidate retained") {
				t.Fatalf("prepare: %v %s", err, out)
			}
			record := filepath.Join(f.repo, ".git/library-releases/active")
			switch mode {
			case "new-root-tag":
				command(t, f.repo, nil, "git", "--git-dir="+f.remote, "update-ref", "refs/tags/v0.2.0", "main")
			case "receipt":
				write(t, filepath.Join(record, "verified"), []byte("different candidate\n"))
			case "untracked":
				command(t, filepath.Join(record, "checkout"), nil, "git", "config", "status.showUntrackedFiles", "no")
				write(t, filepath.Join(record, "checkout/extra.go"), []byte("package fixture\n"))
			}
			before := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote)
			t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "y\n")
			// Act.
			out, err := f.invoke(t, "resume")
			// Assert.
			if err == nil || command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote) != before {
				t.Fatalf("unsafe resume: %s", out)
			}
		})
	}
}

func TestE2EReleaseRejectsIncompleteInventory(t *testing.T) {
	// Arrange: the source has already arrived, but none of the proposed tags have.
	f := newReleaseFixture(t)
	command(t, f.repo, nil, "git", "push", "--no-signed", "origin", "main")
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "n\n")
	if out, err := f.invoke(t, "patch"); err == nil || !strings.Contains(out, "candidate retained") {
		t.Fatal(out)
	}
	record := filepath.Join(f.repo, ".git/library-releases/active")
	paths := filepath.Join(record, "module-paths")
	saved := read(t, paths)
	write(t, paths, []byte("example.invalid/fixture\nexample.invalid/fixture\n"))
	if out, err := f.invoke(t, "inspect"); err == nil || !strings.Contains(out, "source module paths changed") {
		t.Fatalf("duplicate module path accepted: %s", out)
	}
	write(t, paths, saved)
	refs := filepath.Join(record, "refs")
	original := read(t, refs)
	write(t, refs, nil)
	// Act.
	inspect, inspectErr := f.invoke(t, "inspect")
	write(t, refs, original)
	command(t, f.repo, nil, "git", "--git-dir="+f.remote, "update-ref", "refs/tags/packages/test/v0.0.1", "main")
	version := filepath.Join(record, "version")
	write(t, version, []byte("v0.0.2\n"))
	if out, err := f.invoke(t, "abandon"); err == nil {
		t.Fatalf("mismatched version archived: %s", out)
	}
	write(t, version, []byte("v0.0.1\n"))
	write(t, filepath.Join(record, "modules"), []byte(".\n"))
	abandon, abandonErr := f.invoke(t, "abandon")
	// Assert.
	if inspectErr == nil || strings.Contains(inspect, "status: complete") || abandonErr == nil {
		t.Fatalf("incomplete records accepted: %s %s", inspect, abandon)
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatal(err)
	}
}

func TestE2EReleasePreflightFiles(t *testing.T) {
	for mode, reason := range map[string]string{
		"symlink":       "invalid checksum file",
		"export-ignore": "Git export changes the tracked file set",
		"license":       "invalid module file: LICENSE",
	} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			f := newReleaseFixture(t)
			prepareInvalidExport(t, f.repo, mode)
			command(t, f.repo, nil, "git", "add", ".")
			command(t, f.repo, nil, "git", "commit", "--no-gpg-sign", "-m", mode)
			// Act.
			out, err := f.invoke(t, "patch")
			// Assert.
			if err == nil || !strings.Contains(out, reason) ||
				command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote) != f.initialRefs {
				t.Fatalf("preflight: %v %s", err, out)
			}
			entries, err := os.ReadDir(filepath.Join(f.repo, ".git/library-releases"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("preflight left release state: %v %v", entries, err)
			}
		})
	}
}

func prepareInvalidExport(t *testing.T, repo, mode string) {
	t.Helper()
	if mode == "symlink" || mode == "license" {
		name := "go.sum"
		if mode == "license" {
			name = "LICENSE"
		} else if err := os.Remove(filepath.Join(repo, name)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("go.mod", filepath.Join(repo, name)); err != nil {
			t.Fatal(err)
		}
	} else {
		write(t, filepath.Join(repo, ".gitattributes"), []byte("/fixture.go export-ignore\n"))
	}
}

func TestE2EReleaseBindsDockerProfile(t *testing.T) {
	// Arrange. Retain a verified local candidate without publishing it.
	f := newReleaseFixture(t)
	t.Setenv("TOOLSY_DEV_NO_CGROUPS", "1")
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "n\n")
	if out, err := f.invoke(t, "patch", f.source); err == nil || !strings.Contains(out, "candidate retained") {
		t.Fatalf("%v %s", err, out)
	}
	// Act. Strict verification must not reuse the development receipt.
	t.Setenv("TOOLSY_DEV_NO_CGROUPS", "0")
	t.Setenv("TOOLSY_RELEASE_FIXTURE_ANSWER", "y\n")
	out, err := f.invoke(t, "resume")
	// Assert.
	if err == nil || !strings.Contains(out, "gate receipt mismatch") {
		t.Fatalf("%v %s", err, out)
	}
	if got := command(t, f.repo, nil, "git", "ls-remote", "--refs", f.remote); got != f.initialRefs {
		t.Fatal("changed profile published refs")
	}
}
