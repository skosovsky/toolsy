"""Offline checks for the installer and the act environment."""
import os
import subprocess
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import act_env


class TestInstall(unittest.TestCase):
    def test_matrix(self):
        for system in ("Darwin", "Linux"):
            for machine, arch in [("x86_64", "amd64"), ("arm64", "arm64")]:
                url, digest = act_env.archive(system, machine)
                self.assertIn(system, url)
                self.assertEqual(act_env.architecture(machine), arch)
                self.assertRegex(digest, "^[a-f0-9]{64}$")
                self.assertIn(f"{system}-{machine}", (ROOT / "scripts/setup.sh").read_text())
        self.assertEqual(act_env.architecture("aarch64"), "arm64")
        with self.assertRaises(ValueError):
            act_env.architecture("riscv64")

    def test_socket(self):
        with patch.dict(os.environ, {}, clear=True), patch.object(
            act_env, "output", return_value="unix:///Users/dev/.docker/run/docker.sock"
        ):
            self.assertEqual(act_env.socket(), "unix:///Users/dev/.docker/run/docker.sock")
            os.environ["DOCKER_HOST"] = "tcp://example.invalid:2375"
            with self.assertRaises(ValueError):
                act_env.socket()

    def test_clean_env(self):
        with patch.dict(os.environ, {"PATH": "/bin", "GITHUB_TOKEN": "private",
                "HTTPS_PROXY": "http://proxy:8080", "NO_PROXY": "localhost"}, clear=True):
            env = act_env.environment("/empty", "unix:///var/run/docker.sock")
            self.assertNotIn("GITHUB_TOKEN", env)
            self.assertEqual(env["HTTPS_PROXY"], "http://proxy:8080")
            self.assertEqual(env["HOME"], "/empty")
            self.assertNotIn("TOOLSY_DEV_NO_CGROUPS", env)
            os.environ["HTTP_PROXY"] = "http://user:password@proxy:80"
            with self.assertRaises(ValueError):
                act_env.environment("/empty", "unix:///var/run/docker.sock")

    def test_desktop_runner(self):
        host = "unix:///Users/dev/.docker/run/docker.sock"
        with (patch.dict(os.environ, {"PATH": "/bin", "DOCKER_HOST": host}, clear=True),
              patch.object(act_env, "installed", return_value=True),
              patch.object(act_env, "daemon", return_value=("arm64", "systemd")),
              patch.object(act_env, "runner"),
              patch.object(act_env.platform, "system", return_value="Darwin"),
              patch.object(os, "execve") as execute):
            act_env.run("/empty", "/private/tmp/mount", "push")
            _, args, env = execute.call_args.args
            self.assertEqual(env["DOCKER_HOST"], host)
            self.assertEqual(args[args.index("--container-daemon-socket")+1], "unix:///var/run/docker.sock")
            self.assertEqual(args[args.index("--container-architecture")+1], "linux/arm64")
            self.assertIn("TOOLSY_DEV_NO_CGROUPS=0", args)
            self.assertIn("toolsy-act-", args[args.index("--container-options")+1])

    def test_no_implicit_fallback(self):
        with (patch.dict(os.environ, {"PATH": "/bin", "DOCKER_HOST": "unix:///var/run/docker.sock"}, clear=True),
              patch.object(act_env, "installed", return_value=True),
              patch.object(act_env, "daemon", return_value=("amd64", "none")),
              patch.object(os, "execve") as execute):
            with self.assertRaisesRegex(ValueError, "cgroups"):
                act_env.run("/empty", "/tmp/mount", "push")
            execute.assert_not_called()

    def test_pins(self):
        version = subprocess.check_output(["awk", '$1=="go"{print $2;exit}', "go.mod"],
                                          cwd=ROOT, text=True).strip()
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        self.assertIn(f"GO_VERSION: '{version}'", workflow)
        for system in ("Linux", "Darwin"):
            for machine in ("x86_64", "arm64"):
                self.assertIn(f"{version}-{system}-{machine})", (ROOT / "scripts/setup.sh").read_text())
        for line in (ROOT / "scripts/warm.yml").read_text().splitlines():
            if "uses: actions/" in line:
                self.assertIn(line.strip(), workflow)

if __name__ == "__main__":
    unittest.main()
