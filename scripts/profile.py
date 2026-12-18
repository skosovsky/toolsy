"""Discover and verify Go test selection without discarding the tool exit status."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def discover(tags):
    result = subprocess.run(["go", "test", *tags, "-list=.", "./..."],
                            capture_output=True, text=True)
    if result.returncode:
        sys.stderr.write(result.stdout + result.stderr)
        sys.exit(result.returncode)
    tests = set()
    names = []
    for line in result.stdout.splitlines():
        if re.fullmatch(r"(?:Test|Example|Benchmark|Fuzz)\w*", line):
            names.append(line)
        elif line.startswith("ok\t") or line.startswith("ok "):
            tests.update((line.split()[1], name) for name in names)
            names.clear()
    if names:
        sys.exit("incomplete go test inventory")
    return tests


def run(profile):
    # A scoped parent run must not change nested Make fixture inventories.
    for key in ("MAKEFLAGS", "MAKEOVERRIDES", "MFLAGS", "MODULES", "MAKEFILES", "RELEASE_MODULES"):
        os.environ.pop(key, None)
    if re.search(r"(?:^|\s)--?(?:test\.)?(?:skip|run|bench|fuzz|list|tags|overlay)(?:=|\s|$)",
                 subprocess.check_output(["go", "env", "GOFLAGS"], text=True)):
        sys.exit("GOFLAGS changes discovery or selection")
    prefixes = {"integration": "TestIntegration", "e2e": "TestE2E", "live": "TestLive"}
    prefix = prefixes.get(profile)
    tags = ["-tags=" + profile] if prefix or profile == "fuzz" else []
    flags = ["-race"] if prefix or profile == "test" else []
    tests = discover(tags + flags)
    patterns = {"bench": "Benchmark", "fuzz": "Fuzz"}
    pattern = prefix or patterns.get(profile, ("Test", "Example", "Fuzz"))
    selected = {key for key in tests if key[1].startswith(pattern)}
    for package, name in sorted(tests):
        print(profile, package, name, "selected" if (package, name) in selected else "excluded")
    helper = Path(__file__).parent / "testdata" / "inventory.go"
    declarations = subprocess.check_output(["go", "run", str(helper), profile if tags else "",
                                           "race" if flags else "normal"], text=True)
    declared = set()
    added = set()
    for line in declarations.splitlines():
        package, name, common = line.split()
        declared.add((package, name))
        if common == "false":
            added.add((package, name))
    if declared != tests:
        sys.exit(f"test discovery mismatch: missing={sorted(declared-tests)} extra={sorted(tests-declared)}")
    if added - selected:
        sys.exit(f"unselected tagged suite: {sorted(added-selected)}")
    coverage = os.getenv("COVER_PROFILE", "coverage.out")
    args = {"cover": ["-coverprofile=" + coverage], "bench": ["-run=^$", "-bench=.", "-benchmem"]}
    if prefix:
        flags += ["-run=^" + prefix, "-timeout=30m"]
    commands = [[*tags, *flags, *args.get(profile, []), "./..."]]
    if profile == "fuzz":
        commands = [[*tags, "-run=^$", "-fuzz=^" + name + "$", "-fuzztime=30s", "-timeout=90s", package]
                    for package, name in sorted(selected)]
    seen = set()
    skipped = set()
    status = 0
    for command in commands:
        with subprocess.Popen(["go", "test", "-json", "-count=1", *command],
                              stdout=subprocess.PIPE, text=True) as proc:
            for line in proc.stdout:
                print(line, end="")
                event = json.loads(line)
                if "Test" not in event:
                    continue
                key = event["Package"], event["Test"]
                if event["Action"] in ("pass", "fail", "skip"):
                    seen.add(key)
                if profile == "bench" and event["Action"] == "run":
                    seen.add(key)
                if event["Action"] == "skip":
                    skipped.add(key)
            status = proc.wait()
        print(profile, command, "exit", status)
        if status:
            break
    result = status or int(bool(selected - seen or ((tags or profile == "bench") and skipped)))
    print(f"{profile} exit={result} executed={len((selected & seen) - skipped)} "
          f"skipped={len(skipped)} excluded={len(tests - selected)} missing={sorted(selected - seen)}")
    if result:
        sys.exit(result)
    if profile == "cover":
        subprocess.run(["go", "tool", "cover", "-func=" + coverage], check=True)


if __name__ == "__main__":
    run(sys.argv[1])
