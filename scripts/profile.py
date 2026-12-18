"""Discover and verify Go test selection without discarding the tool exit status."""
from collections import Counter
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys


def discover(tags):
    result = subprocess.run(["go", "test", *tags, "-list=.", "./..."],
                            capture_output=True, text=True)
    if result.returncode:
        sys.stderr.write(result.stdout + result.stderr)
        sys.exit(result.returncode)
    tests = Counter()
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
    goflags = subprocess.check_output(["go", "env", "GOFLAGS"], text=True)
    blocked = {"skip", "run", "bench", "fuzz", "list", "tags", "overlay", "cpu",
               "count", "exec", "failfast", "short", "race", "modfile"}
    for flag in shlex.split(goflags):
        if flag.partition("=")[0].lstrip("-").removeprefix("test.") in blocked:
            sys.exit("GOFLAGS changes discovery or selection")
    prefixes = {"integration": "TestIntegration", "e2e": "TestE2E", "live": "TestLive"}
    prefix = prefixes.get(profile)
    tags = ["-tags=" + profile] if prefix or profile == "fuzz" else []
    flags = ["-race"] if prefix or profile == "test" else []
    helper = Path(__file__).parent / "testdata" / "inventory.go"
    declarations = subprocess.check_output(["go", "run", str(helper), profile if tags else "",
                                           "race" if flags else "normal", profile], text=True)
    tests = discover(tags + flags)
    patterns = {"bench": "Benchmark", "fuzz": "Fuzz"}
    pattern = prefix or patterns.get(profile, ("Test", "Example", "Fuzz"))
    selected = Counter({key: count for key, count in tests.items() if key[1].startswith(pattern)})
    for package, name in sorted(tests.elements()):
        print(profile, package, name, "selected" if (package, name) in selected else "excluded")
    declared = Counter()
    added = set()
    for line in declarations.splitlines():
        package, name, common = line.split()
        declared[package, name] += 1
        if common == "false":
            added.add((package, name))
    if declared != tests:
        sys.exit(f"test discovery mismatch: missing={sorted(declared-tests)} extra={sorted(tests-declared)}")
    if added - selected.keys():
        sys.exit(f"unselected tagged suite: {sorted(added-selected.keys())}")
    coverage = os.getenv("COVER_PROFILE", "coverage.out")
    args = {"cover": ["-coverprofile=" + coverage], "bench": ["-run=^$", "-bench=.", "-benchmem"]}
    if prefix:
        flags += ["-run=^" + prefix, "-timeout=30m"]
    commands = [[*tags, *flags, *args.get(profile, []), "./..."]]
    if profile == "fuzz":
        commands = [[*tags, "-run=^$", "-fuzz=^" + name + "$", "-fuzztime=30s", "-timeout=90s", package]
                    for package, name in sorted(selected)]
    started = Counter()
    finished = Counter()
    skipped = Counter()
    failed = Counter()
    status = 0
    for command in commands:
        with subprocess.Popen(["go", "test", "-json", "-count=1", *command],
                              stdout=subprocess.PIPE, text=True) as proc:
            for line in proc.stdout:
                print(line, end="")
                event = json.loads(line)
                action = event["Action"]
                name = event.get("Test", "")
                key = event.get("Package", ""), name
                if action in ("fail", "build-fail"):
                    failed[key] += 1
                if not name:
                    continue
                if action == "skip":
                    skipped[key] += 1
                if "/" in name:
                    continue
                if action == "run":
                    started[key] += 1
                elif action in ("pass", "fail", "skip"):
                    finished[key] += 1
            status = proc.wait()
        print(profile, command, "exit", status)
        if status or failed or (skipped and (tags or profile == "bench")):
            break
    # Successful benchmarks emit run without a terminal pass in go test -json.
    completed = started if profile == "bench" else finished
    missing = (selected - started) | (selected - completed)
    unexpected = (started - selected) | (finished - selected)
    result = status or int(bool(failed or missing or unexpected or ((tags or profile == "bench") and skipped)))
    print(f"{profile} exit={result} executed={((started & completed) - skipped).total()} "
          f"skipped={skipped.total()} excluded={(tests - selected).total()} failed={failed.total()} "
          f"missing={sorted(missing.elements())} unexpected={sorted(unexpected.elements())}")
    if result:
        sys.exit(result)
    if profile == "cover":
        subprocess.run(["go", "tool", "cover", "-func=" + coverage], check=True)


if __name__ == "__main__":
    run(sys.argv[1])
