"""Compare the private v1 suite on the PR and its base without publishing fixture logs."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

REQUIRED = "TestGetReusesInspectedRevisionForImports"


def run_suite(source, suite, output):
    subprocess.run(
        ["go", "build", "-o", str(output) + "/", "./cmd/easyp", "./cmd/easyp-mcp"],
        cwd=source, check=True,
    )
    env = dict(os.environ, EASYP_SOURCE=str(source), EASYP_BIN=str(output / "easyp"),
               EASYP_MCP_BIN=str(output / "easyp-mcp"))
    results = {}
    finished = False
    # Keep private stdout, compiler diagnostics and fixture paths off the public runner log.
    with subprocess.Popen(
        ["go", "test", "-json", "-tags=v1", "-count=1", "-parallel=4",
         "-timeout=20m", "./tests/e2e/v1"],
        cwd=suite, env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
    ) as process:
        for line in process.stdout:
            event = json.loads(line)
            action = event["Action"]
            test = event.get("Test")
            if test and action in ("pass", "fail", "skip", "run"):
                results[test] = action
            if not test and action in ("pass", "fail"):
                finished = True
    failures = {name for name, result in results.items() if result == "fail"}
    if (not finished or not results or "run" in results.values()
            or process.returncode != int(bool(failures))):
        sys.exit("Regression suite did not complete normally. Check the build and test environment.")
    print(f"{source.name}: {len(results)} tests including subtests, {len(failures)} failed, "
          f"{REQUIRED}: {results.get(REQUIRED, 'missing')}", flush=True)
    return results, failures


def main():
    base, head, suite = (Path(arg).resolve() for arg in sys.argv[1:])
    with tempfile.TemporaryDirectory() as tmp:
        _, previous = run_suite(base, suite, Path(tmp) / "base")
        results, current = run_suite(head, suite, Path(tmp) / "pr")
    if results.get(REQUIRED) != "pass":
        sys.exit(f"{REQUIRED} must pass")
    existing = current & previous
    if existing:
        print(f"::warning::{len(existing)} tests also fail on the base commit.")
    print(f"Fixed failures: {len(previous - current)}")
    if current - previous:
        for name in sorted(current - previous):
            print(f"New failure: {name}")
        sys.exit("New v1 regression failures")


if __name__ == "__main__":
    main()
