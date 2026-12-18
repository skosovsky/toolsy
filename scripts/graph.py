"""Build dependency-first file-proxy artifacts, then compile an external consumer."""
from graphlib import TopologicalSorter
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from zipfile import ZipFile


def go(directory, *args):
    result = subprocess.run(["go", *args], cwd=directory, stdout=subprocess.PIPE, text=True)
    if result.returncode:
        sys.stderr.write(result.stdout)
        result.check_returncode()
    return result.stdout


GIT = ["git", "-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false", "-c", "push.gpgSign=false"]


def archive(base, path, version, proxy, writer, revision):
    escaped = "".join("!" + c.lower() if c.isupper() else c for c in path)
    dest = proxy / escaped / "@v"
    dest.mkdir(parents=True)
    (dest / "list").write_text(version + "\n")
    (dest / (version + ".info")).write_text(json.dumps(
        {"Version": version, "Time": "2026-01-01T00:00:00Z"}))
    (dest / (version + ".mod")).write_bytes((base / "go.mod").read_bytes())
    with (dest / (version + ".zip")).open("wb") as out:
        subprocess.run([writer, path, version, revision, base], stdout=out, check=True)


def verify_export(revision):
    """Guard the worktree-based proxy against Git export filters and substitutions."""
    git = [*GIT, "-c", "core.autocrlf=input", "-c", "core.eol=lf"]
    tracked = subprocess.check_output([*git, "ls-tree", "-r", "-z", "--name-only", revision])
    files = {os.fsdecode(name) for name in tracked.split(b"\0") if name}
    data = subprocess.check_output([*git, "archive", "--format=zip", revision])
    with ZipFile(io.BytesIO(data)) as exported:
        names = {entry.filename for entry in exported.infolist() if not entry.is_dir()}
        if files != names:
            sys.exit("Git export changes the tracked file set")
        for name in files:
            path = Path(name)
            if path.is_symlink():
                if path.name in ("LICENSE", "go.mod", "go.sum"):
                    sys.exit(f"invalid module file: {name}")
                continue
            if exported.read(name) != path.read_bytes():
                sys.exit(f"Git export changes {name}")


def check(state, version, mode, temp):
    if mode in ("preflight", "verify"):
        revision = (state / ("source" if mode == "preflight" else "candidate")).read_text().strip()
        verify_export(revision)
        if mode == "preflight":
            return
    writer = temp / "archive"
    tools = Path(__file__).resolve().parent
    go(tools.parent, "build", "-mod=readonly", "-o", str(writer), "./scripts/testdata/archive.go")
    proxy = temp / "proxy"
    dirs = [Path(d) for d in (state / "modules").read_text().splitlines()]
    paths = (state / "module-paths").read_text().splitlines()
    if (not dirs or dirs[0] != Path(".") or not paths or not paths[0]
            or len(set(dirs)) != len(dirs) or len(set(paths)) != len(paths)
            or paths != [paths[0], *(paths[0] + "/" + str(d) for d in dirs[1:])]):
        sys.exit("invalid module path inventory")
    modules = dict(zip(paths, dirs, strict=True))
    os.environ.update(GOENV="off", GOWORK="off", GOFLAGS="-modcacherw", GONOPROXY="none",
                      GOPATH=str(temp / "go"), GOCACHE=str(temp / "build"),
                      GOMODCACHE=str(temp / "modules"), GOSUMDB="sum.golang.org",
                      GONOSUMDB=paths[0], GOPROXY=proxy.as_uri() + ",https://proxy.golang.org")
    graph = {}
    for path, base in modules.items():
        manifest = json.loads(go(base, "mod", "edit", "-json"))
        if mode == "prepare":
            edits = ["-require=" + r["Path"] + "@" + version
                     for r in manifest.get("Require") or [] if r["Path"] in modules]
            for rule in manifest.get("Replace") or []:
                old = rule["Old"]
                if old["Path"] in modules:
                    suffix = "@" + old["Version"] if old.get("Version") else ""
                    edits.append("-dropreplace=" + old["Path"] + suffix)
            if edits:
                go(base, "mod", "edit", *edits)
                manifest = json.loads(go(base, "mod", "edit", "-json"))
        if manifest["Module"]["Path"] != path or manifest.get("Replace"):
            sys.exit(f"invalid module or replacement: {base}")
        deps = set()
        for req in manifest.get("Require") or []:
            name = req["Path"]
            if name == paths[0] or name.startswith(paths[0] + "/"):
                if name not in modules or req["Version"] != version:
                    sys.exit(f"unexpected internal requirement in {path}: {name}")
                deps.add(name)
        graph[path] = deps
    for path in TopologicalSorter(graph).static_order():
        base = modules[path]
        if mode == "prepare" and graph[path]:
            go(base, "mod", "download", *sorted(graph[path]))
        if mode == "prepare":
            # Include final dependency sums before any dependent downloads this module.
            for name in ("go.mod", "go.sum"):
                if (base / name).is_file():
                    subprocess.run([*GIT, "add", "--", base / name], check=True)
            revision = subprocess.check_output([*GIT, "write-tree"], text=True).strip()
        archive(base, path, version, proxy, writer, revision)
    if mode == "prepare":
        return
    consumer = temp / "consumer"
    consumer.mkdir()
    go(consumer, "mod", "init", "example.invalid/consumer")
    go(consumer, "mod", "edit", *["-require=" + p + "@" + version for p in paths])
    go(consumer, "test", "-mod=mod", "-run=^$", *[p + "/..." for p in paths])
    imports = go(consumer, "list", "-mod=mod", "-f",
                 '{{if and (ne .Name "main") (or .GoFiles .CgoFiles)}}{{.ImportPath}}{{end}}',
                 *[p + "/..." for p in paths])
    public = {p for p in imports.split() if "internal" not in p.split("/")}
    if not public:
        sys.exit("no importable library packages")
    code = "package consumer\nimport (\n" + "".join("_ " + json.dumps(p) + "\n" for p in sorted(public))
    code += '\n"testing"\n)\nfunc TestImports(t *testing.T) {}\n'
    (consumer / "consumer_test.go").write_text(code)
    go(consumer, "test", "-mod=mod", "-count=1", ".")
    for path in paths:
        actual = go(consumer, "list", "-mod=mod", "-m", path).strip()
        if actual != path + " " + version:
            sys.exit(f"wrong consumer resolution: {actual}")
        print("verified", actual)
    for key in ("MAKEFLAGS", "MFLAGS", "MAKEOVERRIDES", "MODULES", "MAKEFILES", "GOWORKFILE"):
        os.environ.pop(key, None)
    os.environ["RELEASE_MODULES"] = " ".join(map(str, dirs))
    os.environ["COVER_PROFILE"] = str(temp / "coverage.out")
    for target in "modules lint test test-integration test-e2e test-live vuln cover fuzz bench".split():
        print("candidate gate", target, flush=True)
        subprocess.run(["make", target], check=True)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as work:
        check(Path(sys.argv[1]), sys.argv[2], sys.argv[3], Path(work).resolve())
