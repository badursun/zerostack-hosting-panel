#!/usr/bin/env bash
# Sets each tracked file's modification time to the time of the last commit that changed it.
# A fresh checkout gives every file the time of the checkout, and go test's cache compares the
# modification time and size of the files a test reads: with this, a cached test result is reused
# only when no commit changed what the test read. Needs the full history (fetch-depth: 0); merge
# commits count with their first-parent diff, so a pull request's merge commit marks every file
# the pull request changed.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
git log --format='%x00%ct' --name-only --diff-merges=first-parent HEAD | python3 -c '
import os, subprocess, sys
tracked = set(subprocess.run(["git", "ls-files", "-z"], capture_output=True, text=True, check=True).stdout.split("\0"))
seen, when, n = set(), None, 0
for line in sys.stdin:
    line = line.rstrip("\n")
    if line.startswith("\0"):
        when = int(line[1:])
    elif line and when is not None and line in tracked and line not in seen:
        seen.add(line)
        if os.path.isfile(line) and not os.path.islink(line):
            os.utime(line, (when, when))
            n += 1
print(f"ci-restore-mtime: {n} of {len(tracked) - 1} files set to their last commit time")
'
