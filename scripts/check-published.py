"""Run the same local fixtures with published Toolsy and exact peer versions."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
TOOLSY = "github.com/skosovsky/toolsy"
API = "google.golang.org/genproto/googleapis/api"
MINIMUM = {
    "contracts/grpc": {API: "v0.0.0-20261214173527-5f09e1c32006"},
    "examples/host_dispatch_integration": {
        "github.com/skosovsky/flowy": "v0.15.1",
        "github.com/skosovsky/guardy": "v0.15.0",
        "github.com/skosovsky/prompty": "v0.18.0",
    },
    "examples/resiliency": {"github.com/skosovsky/routery": "v0.7.3"},
}


def check(module, profile, directory):
    def go(*args):
        return subprocess.check_output(["go", *args], cwd=directory, text=True)

    for source in (ROOT / module).iterdir():
        if source.suffix in {".go", ".mod", ".sum"}:
            shutil.copyfile(source, directory / source.name)
    manifest = json.loads(go("mod", "edit", "-json"))
    expected = MINIMUM[module].copy()
    for req in manifest["Require"]:
        path = req["Path"]
        if path == TOOLSY or path.startswith(TOOLSY + "/"):
            expected[path] = "v0.22.2"
        elif profile == "current" and path in expected:
            expected[path] = req["Version"]
    for replace in manifest.get("Replace") or []:
        go("mod", "edit", "-dropreplace=" + replace["Old"]["Path"])
    for path, version in expected.items():
        go("mod", "edit", f"-require={path}@{version}")
    go("mod", "tidy")
    graph = go("list", "-m", "all")
    if "=>" in graph:
        raise SystemExit("unexpected replacement")
    for path, version in expected.items():
        if f"{path} {version}" not in graph.splitlines():
            raise SystemExit(f"{module}: expected {path}@{version}\n{graph}")
        print(profile, path, version, flush=True)
    tags = ["-tags=integration", "-run=^TestIntegration"] if "host_dispatch" in module else []
    subprocess.run(["go", "test", "-race", "-count=1", *tags, "./..."], cwd=directory, check=True)
    if module == "examples/resiliency":
        subprocess.run(["go", "run", "."], cwd=directory, check=True)


if __name__ == "__main__":
    os.environ["GOWORK"] = "off"
    for name in MINIMUM:
        for variant in ("minimum", "current"):
            with tempfile.TemporaryDirectory() as tmp:
                check(name, variant, Path(tmp))
