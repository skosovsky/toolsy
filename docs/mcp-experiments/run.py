"""Use a test-only Go overlay. No prototype enters the adapter build."""
import json
import subprocess
import sys
import tempfile
from pathlib import Path

lab = Path(__file__).resolve().parent
root = lab.parents[1]
data = root / "testdata" / "performance"


def market():
    # Arrange.
    inp, out = (json.loads((data / f"zalo_list_groups.{k}.json").read_bytes())
                for k in ("input", "output"))
    for n, full, expected in [(1000, True, 5535001), (2000, True, 11070001),
                              (1000, False, 410001), (5, False, 2051)]:
        # Act.
        rows = [{"name": f"list_{i:04}", "inputSchema": inp,
                 **({"outputSchema": out} if full else {})} for i in range(n)]
        actual = len(json.dumps(rows, ensure_ascii=False, separators=(",", ":")).encode())
        # Assert.
        print(n, full, actual, flush=True)
        if expected != actual:
            raise ValueError((actual, expected))


if __name__ == "__main__":
    market()
    with tempfile.TemporaryDirectory() as tmp:
        overlay = Path(tmp) / "overlay.json"
        files = {str(root / "mcp" / p.stem): str(p) for p in lab.glob("lab*_test.go.txt")}
        if not files:
            raise ValueError("lab fixtures missing")
        overlay.write_text(json.dumps({"Replace": files}))
        cmd = ["go", "test", "-overlay", str(overlay), "-count=1", "-timeout=10m", "-v",
               "-run", "^TestLab|^TestExportInlineFiles|^TestAuditTaskResult|^TestSDKDiscoveryRejects"]
        subprocess.run([*cmd, *sys.argv[1:], "."], cwd=root / "mcp", check=True)
