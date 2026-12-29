"""Exercise view patch assertions against one isolated change at a time."""
import json
from pathlib import Path
import subprocess
import tempfile

source = Path("nativeui/view_patch.go").resolve()
original = source.read_text()
test = "TestDiffAndApplyViewPatchCoversAllOpsAndKeyedReorders"
args = ["go", "test", "-json", "-count=1", "-run", f"^{test}$", "./nativeui"]


def run(command, expected):
    result = subprocess.run(command, stdout=subprocess.PIPE, text=True)
    events = [json.loads(line) for line in result.stdout.splitlines()]
    if not any(e.get("Test") == test and e["Action"] == expected for e in events):
        raise SystemExit(result.stdout + f"expected {expected} for {test}")
    if result.returncode != (1 if expected == "fail" else 0):
        raise SystemExit(result.stdout + "unexpected go test exit")


run(args, "pass")
with tempfile.TemporaryDirectory() as directory:
    copy = Path(directory, "view_patch.go")
    overlay = Path(directory, "overlay.json")
    overlay.write_text(json.dumps({"Replace": {str(source): str(copy)}}))
    for field in ("Text", "Label", "Checked", "Disabled"):
        condition = f"if prev.{field} != next.{field} {{"
        if original.count(condition) != 1:
            raise SystemExit(f"update the mutation for {field}")
        print("Checking omitted", field, "update", flush=True)
        copy.write_text(original.replace(condition, "if false {"))
        run(args[:2] + ["-overlay", str(overlay)] + args[2:], "fail")
