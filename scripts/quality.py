"""Check production Go functions and clone groups against reviewed limits."""
from collections import Counter
import json
from pathlib import Path
import re
import subprocess
import sys


def production():
    paths = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "*.go"]
    ).decode().split("\0")
    for path in sorted(set(paths)):
        if not path or path.startswith("examples/") or "testdata" in Path(path).parts:
            continue
        if path.endswith(("_test.go", ".gen.go")) or not Path(path).exists():
            continue
        if "\n" in path or path.startswith("-"):
            sys.exit(f"unsupported Go path {path!r}")
        yield path


def complexity(files):
    # Without -over, exit one always signals failure. Filter the JSON here.
    records = subprocess.check_output(["gocognit", "-json", *files])
    for stat in json.loads(records):
        score = stat["Complexity"]
        if score > 25:
            yield f"{stat['Pos']['Filename']} {stat['FuncName']} {score}"


def duplicates(files):
    result = subprocess.run(["dupl", "-t", "120", "-files"], check=True,
                            text=True, capture_output=True, input="\n".join(files) + "\n")
    if result.stderr:
        sys.exit(result.stderr)
    # Ignore absolute positions so moving code within a file keeps its limit.
    groups = result.stdout.split("found ")[1:]
    if not result.stdout.rstrip().endswith(f"Found total {len(groups)} clone groups."):
        sys.exit("unexpected dupl output")
    for group in groups:
        locations = re.findall(r"^  (.+):(\d+),(\d+)$", group, re.M)
        if len(locations) != int(group.split()[0]):
            sys.exit("incomplete dupl group")
        yield " ".join(sorted(f"{path}:{int(end)-int(start)+1}" for path, start, end in locations))


def check(name, findings):
    baseline = Path("scripts", name + "-baseline.txt")
    current = Counter(findings)
    if sys.argv[1:] == ["--print", name]:
        print(*sorted(current.elements()), sep="\n")
        return True
    expected = Counter(baseline.read_text().splitlines())
    for prefix, diff in [("new or changed", current - expected), ("stale", expected - current)]:
        for entry in sorted(diff.elements()):
            print(f"{name} {prefix}: {entry}")
    return current == expected


if __name__ == "__main__":
    files = list(production())
    if not files:
        sys.exit("no Go files to check")
    checks = {"gocognit": complexity, "dupl": duplicates}
    names = list(checks) if len(sys.argv) == 1 else [sys.argv[-1]]
    results = [check(name, checks[name](files)) for name in names]
    sys.exit(0 if all(results) else 1)
