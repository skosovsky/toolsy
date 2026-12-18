//go:build !integration && !e2e

package release_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, path := range []string{"Makefile", "scripts/profile.py", "scripts/testdata/inventory.go"} {
		write(t, filepath.Join(root, path), read(t, filepath.Join(repoRoot(t), path)))
	}
	write(t, filepath.Join(root, "go.mod"), []byte("module example.invalid/root\n"))
	return root
}

func TestMakeDiscoversModules(t *testing.T) {
	// Arrange: new modules need no registry or Git staging; hidden/vendor trees are excluded.
	root := makeFixture(t)
	for _, dir := range []string{"adapters/new", "examples/new", ".cache/ignored", "vendor/ignored", "adapters/new/vendor/ignored"} {
		write(t, filepath.Join(root, dir, "go.mod"), []byte("module example.invalid/fixture\n"))
	}
	// Act.
	actual := command(t, root, nil, "make", "--no-print-directory", "-s", "modules")
	// Assert.
	if actual != ".\nadapters/new\nexamples/new" {
		t.Fatalf("discovered modules: %q", actual)
	}
}

func TestMakePropagatesToolFailures(t *testing.T) {
	for _, target := range []string{"test", "lint"} {
		t.Run(target, func(t *testing.T) {
			// Arrange: use the actual Make recipes with a failing tool.
			root := makeFixture(t)
			cmd := exec.CommandContext(t.Context(), "make", target)
			cmd.Dir = root
			cmd.Env = makeToolPath(t, root, "#!/bin/sh\nexit 1\n")
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert.
			if err == nil {
				t.Fatalf("%s swallowed failure: %s", target, out)
			}
		})
	}
}

func TestMakeLintRejectsFormattingDiff(t *testing.T) {
	// Arrange: the pinned formatter returns a nonzero status when formatting differs.
	root := makeFixture(t)
	tool := filepath.Join(root, "golangci-lint")
	write(t, tool, []byte("#!/bin/sh\nif [ \"$1\" = fmt ]; then echo 'formatting differs'; exit 1; fi\n"))
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "make", "lint")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Act.
	out, err := cmd.CombinedOutput()
	// Assert.
	if err == nil || !strings.Contains(string(out), "formatting differs") {
		t.Fatalf("format gate: %v %s", err, out)
	}
}

func TestFuzzSelectsIndividualGoTargets(t *testing.T) {
	// Arrange: Go list output includes two fuzz targets, Unicode and tool diagnostics.
	root := makeFixture(t)
	tool := filepath.Join(root, "go")
	log := filepath.Join(root, "calls")
	write(t, tool, []byte(`#!/bin/sh
case "$1" in
list) echo example.invalid/fuzz ;;
run) printf 'example.invalid/fuzz FuzzOne true\nexample.invalid/fuzz FuzzТекст true\n' ;;
test) case " $* " in
*' -list='*) printf 'FuzzOne\nFuzzТекст\nok example.invalid/fuzz\n' ;;
*) printf '%s\n' "$*" >> "$CALLS"
   case "$*" in *FuzzOne*) name=FuzzOne;; *) name=FuzzТекст;; esac
   printf '{"Action":"run","Package":"example.invalid/fuzz","Test":"%s"}\n' "$name"
   printf '{"Action":"pass","Package":"example.invalid/fuzz","Test":"%s"}\n' "$name" ;;
esac ;;
esac
`))
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	// Act: discover targets using the normal Go executable lookup.
	command(
		t,
		root,
		[]string{"PATH=" + root + string(os.PathListSeparator) + os.Getenv("PATH"), "CALLS=" + log},
		"make",
		"fuzz",
	)
	// Assert: one anchored target per invocation, no broad pattern or diagnostic line.
	calls := string(read(t, log))
	if strings.Count(calls, "-fuzz=") != 2 || !strings.Contains(calls, "-fuzz=^FuzzOne$") ||
		!strings.Contains(calls, "-fuzz=^FuzzТекст$") || strings.Count(calls, "-fuzztime=30s") != 2 {
		t.Fatalf("incorrect fuzz selection: %s", calls)
	}
}

func TestFuzzStopsAfterCampaignFailure(t *testing.T) {
	// Arrange: listing succeeds; the first campaign fails before a second target.
	root := makeFixture(t)
	log := filepath.Join(root, "calls")
	cmd := exec.CommandContext(t.Context(), "make", "fuzz")
	cmd.Dir = root
	cmd.Env = append(makeToolPath(t, root, `#!/bin/sh
case "$1" in
list) echo example.invalid/fuzz ;;
run) printf 'example.invalid/fuzz FuzzOne true\nexample.invalid/fuzz FuzzTwo true\n' ;;
test) case " $* " in
*' -list='*) printf 'FuzzOne\nFuzzTwo\nok example.invalid/fuzz\n' ;;
*) printf '%s\n' "$*" >> "$CALLS"; exit 7 ;;
esac ;;
esac
`), "CALLS="+log)
	// Act.
	out, err := cmd.CombinedOutput()
	// Assert: the pipeline propagates failure and does not start another campaign.
	if err == nil {
		t.Fatalf("campaign failure swallowed: %s", out)
	}
	calls := string(read(t, log))
	if strings.Count(calls, "-fuzz=") != 1 || !strings.Contains(calls, "-fuzz=^FuzzOne$") {
		t.Fatalf("unexpected campaigns: %s", calls)
	}
}

func TestMakeTaggedProfilesExcludeOrdinaryTests(t *testing.T) {
	// Arrange: an ordinary test fails if either tagged profile executes it.
	root := makeFixture(t)
	write(
		t,
		filepath.Join(root, "ordinary_test.go"),
		[]byte(
			"package fixture\nimport \"testing\"\nfunc TestOrdinary(t *testing.T) { t.Fatal(\"ordinary test executed\") }\n",
		),
	)
	for _, profile := range []struct{ tag, prefix string }{{"integration", "TestIntegration"}, {"e2e", "TestE2E"}} {
		code := "//go:build " + profile.tag + "\n\npackage fixture\nimport (\"os\"; \"testing\")\nfunc " + profile.prefix + "Marker(t *testing.T) { if err := os.WriteFile(os.Getenv(\"MARKER\"), []byte(\"executed\"),0600); err != nil { t.Fatal(err) } }\n"
		write(t, filepath.Join(root, profile.tag+"_test.go"), []byte(code))
		marker := filepath.Join(root, profile.tag+".marker")
		// Act.
		command(t, root, []string{"MARKER=" + marker}, "make", "test-"+profile.tag)
		// Assert: tagged tests actually executed, without the ordinary failing test.
		if string(read(t, marker)) != "executed" {
			t.Fatal("tagged test did not execute")
		}
	}
}

func TestMakePublicationUsesAllModules(t *testing.T) {
	// Arrange: every discovered module belongs to the same inventory.
	root := makeFixture(t)
	for _, dir := range []string{"packages/new", "examples/demo", "tooling", "vendor/ignored", ".cache/ignored"} {
		write(t, filepath.Join(root, dir, "go.mod"), []byte("module example.invalid/fixture\n"))
	}
	// Act.
	actual := command(t, root, nil, "make", "--no-print-directory", "-s", "modules")
	// Assert: a new library module requires no manually maintained list.
	if actual != ".\nexamples/demo\npackages/new\ntooling" {
		t.Fatalf("publication modules: %q", actual)
	}
}

func TestMakeStopsOnAnEarlierModuleFailure(t *testing.T) {
	for _, target := range []string{"test", "test-integration", "test-e2e", "lint", "bench", "cover", "fix", "test-live", "fuzz"} {
		t.Run(target, func(t *testing.T) {
			// Arrange: the first module fails, but a later module would succeed.
			root := makeFixture(t)
			write(t, filepath.Join(root, "packages/last/go.mod"), []byte("module example.invalid/last\n"))
			cmd := exec.CommandContext(t.Context(), "make", target)
			cmd.Dir = root
			cmd.Env = makeToolPath(
				t,
				root,
				"#!/bin/sh\nif [ \"$1\" = config ]; then exit 0; fi\ncase \"$PWD\" in */last) exit 0;; *) exit 1;; esac\n",
			)
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert: successful later modules cannot hide an earlier failure.
			if err == nil {
				t.Fatalf("earlier module failure swallowed: %s", out)
			}
		})
	}
}

func makeToolPath(t *testing.T, root, script string) []string {
	t.Helper()
	bin := filepath.Join(root, "bin")
	for _, name := range []string{"go", "golangci-lint"} {
		path := filepath.Join(bin, name)
		write(t, path, []byte(script))
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestMakeIgnoresAmbientWorkspace(t *testing.T) {
	// Arrange: pass a bad workspace; the actual Make recipe must export off.
	root := makeFixture(t)
	env := append(
		makeToolPath(t, root, "#!/bin/sh\n[ \"$GOWORK\" = off ] || exit 9\n"),
		"GOWORK=/missing/ambient.go.work",
	)
	cmd := exec.CommandContext(t.Context(), "make", "test")
	cmd.Dir = root
	cmd.Env = env
	// Act.
	out, err := cmd.CombinedOutput()
	// Assert.
	if err != nil {
		t.Fatalf("ambient workspace changed Make: %v %s", err, out)
	}
}

func TestMakeRejectsUnselectedTaggedGroup(t *testing.T) {
	// Arrange.
	root := makeFixture(t)
	write(t, filepath.Join(root, "missed_test.go"), []byte(`//go:build integration

package example
import "testing"
func TestForgotten(t *testing.T) {}
`))
	cmd := exec.CommandContext(t.Context(), "make", "test-integration")
	cmd.Dir = root
	// Act.
	out, err := cmd.CombinedOutput()
	// Assert.
	if err == nil || !strings.Contains(string(out), "unselected tagged suite") {
		t.Fatalf("missing group: %v %s", err, out)
	}
}

func TestMakeVulnerableModuleStopsRelease(t *testing.T) {
	// Arrange: offline scanner fixture reports a reachable vulnerability in a nested module.
	root := makeFixture(t)
	write(t, filepath.Join(root, "unsafe/go.mod"), []byte("module example.invalid/unsafe\n"))
	tool := filepath.Join(root, "govulncheck")
	write(t, tool, []byte(`#!/bin/sh
if [ "$3" = -version ]; then
  echo 'Scanner: govulncheck@v1.11.0'
  echo 'DB updated: 2026-12-18'
  exit 0
fi
case "$PWD" in */unsafe) echo 'GO-fixture reachable'; exit 3;; esac
`))
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "make", "vuln")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Act.
	out, err := cmd.CombinedOutput()
	// Assert.
	if err == nil || !strings.Contains(string(out), "GO-fixture reachable") {
		t.Fatalf("vulnerable module accepted: %v %s", err, out)
	}
}

func TestMakeBreakEntry(t *testing.T) {
	// Arrange.
	root := makeFixture(t)
	source := strings.Repeat("a", 40)
	// Act.
	out := command(t, root, nil, "make", "--no-print-directory", "-n", "release", "RELEASE_SOURCE="+source)
	// Assert.
	if out != "./scripts/release.sh break '"+source+"'" {
		t.Fatal(out)
	}
}

func TestMakeScannerOffline(t *testing.T) {
	// Arrange: the synthetic local advisory describes a reachable standard-library symbol.
	root := makeFixture(t)
	db := filepath.Join(root, "db")
	write(t, filepath.Join(db, "GO-2099-0001.json"), []byte(`{
		"id":"GO-2099-0001", "modified":"2026-01-01T00:00:00Z", "summary":"Synthetic fixture only",
		"database_specific":{"url":"https://example.invalid/synthetic"},
		"affected":[{"package":{"ecosystem":"Go","name":"stdlib"},
		"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"99.0.0"}]}],
		"ecosystem_specific":{"imports":[{"path":"fmt","symbols":["Println"]}]}}]
	}`))
	file := filepath.Join(root, "main.go")
	write(t, file, []byte("package main\nimport \"fmt\"\nfunc main(){fmt.Println(1)}\n"))
	env := []string{"GOPROXY=off"}
	args := []string{"make", "vuln", "VULN_DB=file://" + db}
	cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	// Act.
	out, err := cmd.CombinedOutput()
	write(t, file, []byte("package main\nfunc main(){}\n"))
	fixed := command(t, root, env, args...)
	// Assert.
	if err == nil || !strings.Contains(string(out), "calls fmt.Println") ||
		!strings.Contains(string(out), "GO-2099-0001") || strings.Contains(fixed, "GO-2099-0001") {
		t.Fatalf("scanner: %v %s %s", err, out, fixed)
	}
}

func TestMakeBlocksMissingEvidence(t *testing.T) {
	for _, mode := range []string{"same-name", "skip", "bench", "early-exit", "live && !race", "live && integration", "live && provider"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			root := makeFixture(t)
			target := "test-live"
			name := "TestExternal"
			tags := []string{"live", "!live"}
			if mode == "skip" {
				name = "TestLivePaid"
				tags = tags[:1]
			}
			cmd := exec.CommandContext(t.Context(), "make", target)
			switch mode {
			case "live && !race", "live && integration", "live && provider":
				write(t, filepath.Join(root, "main.go"), []byte("package fixture\n"))
				write(
					t,
					filepath.Join(root, "combined_test.go"),
					[]byte(
						"//go:build "+mode+"\n\npackage fixture\nimport \"testing\"\nfunc TestLiveRequired(t *testing.T){t.Fatal()}\n",
					),
				)
			case "early-exit":
				write(t, filepath.Join(root, "early_test.go"), []byte(`//go:build live

package fixture
import "testing"
func TestMain(m *testing.M) {}
func TestLiveRequired(t *testing.T) { t.Fatal("required") }
`))
			case "bench":
				write(
					t,
					filepath.Join(root, "bench_test.go"),
					[]byte("package fixture\nimport \"testing\"\nfunc BenchmarkPresent(b *testing.B){b.Fatal()}"),
				)
				cmd = exec.CommandContext(t.Context(), "make", "bench")
				cmd.Env = append(os.Environ(), "GOFLAGS=-skip=BenchmarkPresent")
			default:
				for _, tag := range tags {
					code := "//go:build " + tag + "\n\npackage fixture\nimport \"testing\"\nfunc " + name + "(t *testing.T){t.Skip(\"no credentials\")}\n"
					write(t, filepath.Join(root, strings.ReplaceAll(tag, "!", "not_")+"_test.go"), []byte(code))
				}
			}
			cmd.Dir = root
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert.
			reason := "unselected tagged suite"
			switch mode {
			case "early-exit":
				reason = "test discovery mismatch"
			case "skip":
				reason = "skipped=1"
			case "bench":
				reason = "GOFLAGS changes discovery"
			}
			if err == nil || !strings.Contains(string(out), reason) {
				t.Fatalf("missing evidence: %v %s", err, out)
			}
		})
	}
}

func TestMakeRejectsPartialDiscovery(t *testing.T) {
	// Arrange.
	root := makeFixture(t)
	tool := filepath.Join(root, "find")
	write(t, tool, []byte("#!/bin/sh\necho ./go.mod\nexit 42\n"))
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"modules", "test", "test-live", "bench"} {
		cmd := exec.CommandContext(t.Context(), "make", target)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"))
		// Act.
		out, err := cmd.CombinedOutput()
		// Assert.
		if err == nil || !strings.Contains(string(out), "module discovery failed") {
			t.Fatalf("%s accepted incomplete discovery: %v %s", target, err, out)
		}
	}
}

func TestMakeCountsDuplicateTestNames(t *testing.T) {
	// Arrange: Go reports the same import path for the internal and external tests.
	root := makeFixture(t)
	write(
		t,
		filepath.Join(root, "main_test.go"),
		[]byte("package fixture\nimport \"testing\"\nfunc TestTrial(t *testing.T) {}\n"),
	)
	write(
		t,
		filepath.Join(root, "external_test.go"),
		[]byte("package fixture_test\nimport \"testing\"\nfunc TestTrial(t *testing.T) { t.Skip(\"external\") }\n"),
	)
	// Act.
	out := command(t, root, nil, "make", "test")
	// Assert.
	if !strings.Contains(out, "executed=1 skipped=1") || !strings.Contains(out, "external") {
		t.Fatal(out)
	}
}

func TestMakeIsolatesProfileTests(t *testing.T) {
	for _, tc := range []struct{ target, constraint, name string }{
		{"test-live", "provider", "TestLiveRequired"},
		{"test-live", "!live", "TestLiveRequired"},
		{"test", "", "TestLiveRequired"},
		{"cover", "live || !race", "TestLiveRequired"},
		{"test-integration", "integration || provider", "TestIntegrationRequired"},
		{"test-e2e", "custom", "TestE2ERequired"},
	} {
		t.Run(tc.target+"-"+tc.constraint, func(t *testing.T) {
			// Arrange.
			root := makeFixture(t)
			write(t, filepath.Join(root, "main.go"), []byte("package fixture\n"))
			head := ""
			if tc.constraint != "" {
				head = "//go:build " + tc.constraint + "\n\n"
			}
			code := head + "package fixture_test\nimport \"testing\"\nfunc " + tc.name + "(t *testing.T){t.Fatal(\"unexpected invocation\")}\n"
			write(t, filepath.Join(root, "outside_test.go"), []byte(code))
			cmd := exec.CommandContext(t.Context(), "make", tc.target)
			cmd.Dir = root
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert.
			if err == nil || !strings.Contains(string(out), "unselected tagged suite") ||
				strings.Contains(string(out), "unexpected invocation") {
				t.Fatalf("profile isolation: %v %s", err, out)
			}
		})
	}
}

func TestMakeChecksHiddenFunctionsByKind(t *testing.T) {
	for _, tc := range []struct{ target, tag, fn string }{
		{"bench", "race", "BenchmarkRequired(b *testing.B)"},
		{"bench", "bench", "BenchmarkRequired(b *testing.B)"},
		{"fuzz", "provider", "FuzzRequired(f *testing.F)"},
		{"test", "provider", "TestRequired(t *testing.T)"},
	} {
		t.Run(tc.target+"-"+tc.tag, func(t *testing.T) {
			// Arrange.
			root := makeFixture(t)
			write(t, filepath.Join(root, "main.go"), []byte("package fixture\n"))
			code := "//go:build " + tc.tag + "\n\npackage fixture\nimport \"testing\"\nfunc " + tc.fn + " {}\n"
			write(t, filepath.Join(root, "hidden_test.go"), []byte(code))
			cmd := exec.CommandContext(t.Context(), "make", tc.target)
			cmd.Dir = root
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert.
			if err == nil || !strings.Contains(string(out), "unselected tagged suite") {
				t.Fatalf("lost test declaration: %v %s", err, out)
			}
		})
	}
}

func TestMakeRejectsInconsistentEvents(t *testing.T) {
	for _, tc := range []struct{ mode, body, main, flags, reason string }{
		{"hidden failure", `t.Fatal("required")`, "m.Run(); os.Exit(0)", "", "failed=1"},
		{"hidden subtest failure", `t.Run("sub",func(t *testing.T){t.Fatal("required")})`, "m.Run(); os.Exit(0)", "", "failed=2"},
		{"repeat", `t.Log("marker")`, `if flag.Lookup("test.list").Value.String()=="" {m.Run()}; os.Exit(m.Run())`, "", "unexpected=["},
		{"cpu", `t.Log("marker")`, "os.Exit(m.Run())", "-cpu=1,2", "GOFLAGS changes discovery"},
		{"quoted cpu", `t.Log("marker")`, "os.Exit(m.Run())", "'-cpu=1,2'", "GOFLAGS changes discovery"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			// Arrange.
			root := makeFixture(t)
			code := `//go:build live

package fixture
import ("flag"; "os"; "testing")
func TestLiveRequired(t *testing.T){` + tc.body + `}
func TestMain(m *testing.M){flag.Parse(); ` + tc.main + `}
`
			write(t, filepath.Join(root, "live_test.go"), []byte(code))
			cmd := exec.CommandContext(t.Context(), "make", "test-live")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOFLAGS="+tc.flags)
			// Act.
			out, err := cmd.CombinedOutput()
			// Assert.
			if err == nil || !strings.Contains(string(out), tc.reason) ||
				(tc.flags != "" && strings.Contains(string(out), "marker")) {
				t.Fatalf("false success: %v %s", err, out)
			}
		})
	}
}
