"""Pinned act installation and local runner configuration. Python 3.10+."""
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
from urllib.parse import urlsplit

VERSION = "0.2.97"
RUNNER = "catthehacker/ubuntu:act-latest"
ROOT = Path(__file__).resolve().parents[1]
ACT = ROOT / ".tools/bin/act"
SUMS = {
    "Darwin_arm64": "6dbb1ef34a7e34bb1ee0db188d1682ea35b82d9d9012626497f6c659e55a7cb5",
    "Darwin_x86_64": "cba9cf071f69c47b2fef60a4c735002b6cbd416533920406f72eac0cf7ffec3a",
    "Linux_arm64": "44d48e3d4a6409053fdec6fc6518322467d79a2d5be8f72c021b0421e2ac113d",
    "Linux_x86_64": "67b4976a56f33ea7870b798912e738ec44eef38e7578ae7b532f2def1c73a5ad",
}


def architecture(machine):
    if machine in ("x86_64", "amd64"):
        return "amd64"
    if machine in ("aarch64", "arm64"):
        return "arm64"
    raise ValueError(f"Unsupported architecture: {machine}")


def archive(system, machine):
    cpu = "x86_64" if architecture(machine) == "amd64" else "arm64"
    name = f"{system}_{cpu}"
    if name not in SUMS:
        raise ValueError(f"Unsupported act platform: {name}")
    base = f"https://github.com/nektos/act/releases/download/v{VERSION}"
    return f"{base}/act_{name}.tar.gz", SUMS[name]


def output(*args):
    return subprocess.check_output(args, text=True).strip()


def installed():
    try:
        return ACT.is_file() and output(ACT, "--version") == f"act version {VERSION}"
    except (OSError, subprocess.CalledProcessError):
        return False


def install():
    if installed():
        return
    url, digest = archive(platform.system(), platform.machine())
    ACT.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ACT.parent) as tmp:
        path = Path(tmp) / "act.tar.gz"
        subprocess.run(["curl", "-fsSL", "--retry", "3", url, "-o", path], check=True)
        if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            raise ValueError("act archive checksum mismatch")
        binary = Path(tmp) / "act"
        with tarfile.open(path, "r:gz") as src, binary.open("wb") as dst:
            shutil.copyfileobj(src.extractfile("act"), dst)
        binary.chmod(0o755)
        binary.replace(ACT)
    if not installed():
        raise ValueError("Unexpected act version")


def socket():
    host = os.getenv("DOCKER_HOST")
    if not host or os.getenv("DOCKER_CONTEXT"):
        host = output("docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
    if not host.startswith("unix:///"):
        raise ValueError("Toolsy requires a local Docker Unix socket")
    return host


def environment(home, host):
    env = {"PATH": os.environ["PATH"], "HOME": home, "DOCKER_HOST": host}
    for key in ("HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"):
        value = os.getenv(key)
        if not value:
            continue
        if key.lower() != "no_proxy":
            url = urlsplit(value)
            if (url.scheme not in ("http", "https") or not url.hostname or url.username is not None
                    or url.query or url.fragment or url.path not in ("", "/")):
                raise ValueError(f"{key} must be a credential-free HTTP(S) proxy origin")
        env[key] = value
    return env


def daemon():
    os_type, cpu, driver = output("docker", "info", "--format",
                                  "{{.OSType}} {{.Architecture}} {{.CgroupDriver}}").split()
    if os_type != "linux":
        raise ValueError("Use Docker in Linux containers mode")
    return architecture(cpu), driver


def runner(arch, pull):
    inspect = ["docker", "image", "inspect", "--format", "{{.Architecture}} {{.Id}}", RUNNER]
    current = subprocess.run(inspect, capture_output=True, text=True)
    if current.returncode or not current.stdout.startswith(arch + " "):
        if not pull:
            raise ValueError("Missing native act image. Run bash scripts/install.sh")
        subprocess.run(["docker", "pull", "--platform", "linux/" + arch, RUNNER], check=True)
    print("act runner", output(*inspect), flush=True)


def cache(arch):
    # Bind cloud caches under the checkout so they can survive a machine snapshot.
    # Desktop uses a Linux volume to avoid sharing the macOS build cache.
    if os.getenv("CODEX_PROXY_CERT"):
        path = ROOT / ".cache" / f"act-linux-{arch}"
        path.mkdir(parents=True, exist_ok=True)
        return str(path)
    key = hashlib.sha256(os.fsencode(ROOT)).hexdigest()[:16]
    return f"toolsy-act-{key}-{arch}"


def fingerprint():
    digest = hashlib.sha256()
    paths = [Path(p) for p in ("Makefile", ".github/workflows/ci.yml", "scripts/warm.yml",
                                  "scripts/act_env.py", "scripts/install.sh", "scripts/env.sh",
                                  "scripts/bootstrap-linux.sh", "scripts/check-local.sh", "scripts/check-local.yml",
                                  "scripts/setup.sh", "scripts/docker-images.sh",
                                  "scripts/local-ci.sh", "scripts/warm-go.sh")]
    for module in output("make", "--no-print-directory", "-s", "modules").splitlines():
        paths.extend([Path(module) / "go.mod", Path(module) / "go.sum"])
    for path in paths:
        digest.update(str(path).encode())
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    digest.update(output("go", "env", "GOOS", "GOARCH", "GOCACHE", "GOMODCACHE").encode())
    return digest.hexdigest()


def run(home, integration, *args):
    if not installed():
        raise ValueError("Run bash scripts/install.sh to install pinned act")
    host = socket()
    env = environment(home, host)
    arch, driver = daemon()
    dev = os.getenv("TOOLSY_DEV_NO_CGROUPS", "0")
    if dev not in ("0", "1"):
        raise ValueError("TOOLSY_DEV_NO_CGROUPS must be 0 or 1")
    if driver == "none" and dev != "1" and "scripts/warm.yml" not in args:
        raise ValueError("Docker lacks cgroups. For trusted development fixtures only, "
                         "run TOOLSY_DEV_NO_CGROUPS=1 make ci-local")
    runner(arch, False)
    # Linux Go caches belong to this checkout and daemon, never to the macOS toolchain.
    volume = cache(arch)
    if any(ch.isspace() for ch in integration + volume):
        raise ValueError("act requires a mount path without spaces. Set TMPDIR=/tmp and check the cache path")
    mounts = f"--init -v {integration}:{integration} -v {volume}:/var/tmp/toolsy-cache"
    guest = {k: v for k, v in env.items() if k.lower().endswith("_proxy")}
    guest.update(TOOLSY_ACT_TMP=integration, TOOLSY_DEV_NO_CGROUPS=dev,
                 GOCACHE="/var/tmp/toolsy-cache/build", GOMODCACHE="/var/tmp/toolsy-cache/modules",
                 GOLANGCI_LINT_CACHE="/var/tmp/toolsy-cache/lint")
    if os.getenv("CODEX_PROXY_CERT"):
        bundle = "/etc/ssl/certs/ca-certificates.crt"
        if not Path(bundle).is_file():
            raise ValueError("Cloud CA bundle missing")
        mounts += f" -v {bundle}:{bundle}:ro"
        guest["NODE_EXTRA_CA_CERTS"] = bundle
    # On Docker Desktop the host CLI socket and the socket inside the VM differ.
    daemon_socket = "unix:///var/run/docker.sock" if platform.system() == "Darwin" else host
    command = [ACT, *args, "--action-cache-path", str(ROOT / ".cache/act-actions"), "-P", "ubuntu-latest=" + RUNNER,
               "--container-architecture", "linux/" + arch,
               "--container-daemon-socket", daemon_socket,
               "--container-options", mounts, "--pull=false",
               "--env-file", "/dev/null", "--secret-file", "/dev/null", "--var-file", "/dev/null"]
    for key, value in guest.items():
        command.extend(["--env", f"{key}={value}"])
    os.execve(ACT, command, env)


if __name__ == "__main__":
    try:
        match sys.argv[1:]:
            case ["fingerprint"]:
                print(fingerprint())
            case ["install"]:
                install()
            case ["runner"] | ["check"]:
                if not installed():
                    raise ValueError("Pinned act missing. Run bash scripts/install.sh")
                socket()
                arch, driver = daemon()
                runner(arch, sys.argv[1] == "runner")
                if sys.argv[1] == "check":
                    volume = cache(arch)
                    if os.path.isabs(volume):
                        if not (Path(volume) / "build" / ".toolsy-warm").exists():
                            raise ValueError("act Go cache missing. Run bash scripts/install.sh")
                    else:
                        output("docker", "volume", "inspect", "--format", "{{.Name}}", volume)
                print(f"Docker linux/{arch}, cgroup driver {driver}")
            case ["run", *args]:
                run(*args)
            case _:
                sys.exit("usage: act_env.py install|runner|check|run HOME INTEGRATION ...")
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        sys.exit(str(exc))
