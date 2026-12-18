"""Discover and verify Go test selection without discarding the tool exit status."""
import json
import os
import re
import subprocess
import sys


def discover(tags):
    result = subprocess.run(["go", "test", "-race", *tags, "-list=.", "./..."],
                            capture_output=True, text=True)
    if not tags and result.returncode and result.stderr.strip().endswith("no packages to test"):
        return set()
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
    for key in ("MAKEFLAGS", "MAKEOVERRIDES", "MFLAGS", "MODULES", "MAKEFILES"):
        os.environ.pop(key, None)
    prefix = {"integration": "TestIntegration", "e2e": "TestE2E", "live": "TestLive"}.get(profile)
    tags = ["-tags=" + profile] if prefix else []
    tests = discover(tags)
    selected = {key for key in tests if key[1].startswith(prefix or ("Test", "Example", "Fuzz"))}
    missed = (tests - discover([]) - selected) if prefix else set()
    for package, name in sorted(tests):
        print(profile, package, name, "selected" if (package, name) in selected else "excluded")
    if missed:
        sys.exit(f"unselected tagged suite: {sorted(missed)}")
    args = ["-run=^" + prefix, "-timeout=30m"] if prefix else []
    seen = set()
    skipped = set()
    with subprocess.Popen(["go", "test", "-json", "-race", "-count=1", *tags, *args, "./..."],
                          stdout=subprocess.PIPE, text=True) as proc:
        for line in proc.stdout:
            print(line, end="")
            event = json.loads(line)
            if "Test" in event and event["Action"] in ("pass", "fail", "skip"):
                key = event["Package"], event["Test"]
                seen.add(key)
                if event["Action"] == "skip":
                    skipped.add(key)
        status = proc.wait()
    print(f"{profile} exit={status} executed={len((selected & seen) - skipped)} "
          f"skipped={len(skipped)} excluded={len(tests - selected)} missing={sorted(selected - seen)}")
    if status or selected - seen:
        sys.exit(status or 1)


if __name__ == "__main__":
    run(sys.argv[1])
