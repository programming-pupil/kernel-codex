#!/usr/bin/env python3
"""A line for kcodex: the branch, and how many files are not committed.

In ~/.kcodex/config.toml:

    [features]
    ui_plugins = true

    [ui_plugins.git]
    command = "/path/to/kernel-codex/examples/plugins/git_line.py"
"""

import json
import subprocess
import sys

# git status takes .git/index.lock for a moment, to write down what it has
# found; killed just then, it leaves it there, and your next commit fails.
# It does not take it if told not to. And a repository can name a program for
# git to run (core.fsmonitor): not for a line on the screen.
GIT = ["git", "--no-optional-locks", "-c", "core.fsmonitor=false"]


def line(cwd):
    git = subprocess.run(GIT + ["-C", cwd, "status", "--porcelain", "--branch"],
                         stdin=subprocess.DEVNULL, capture_output=True, text=True)
    if git.returncode != 0:
        return ""  # no repository: nothing to show
    head, *files = git.stdout.splitlines()
    branch = head.removeprefix("## ").removeprefix("No commits yet on ").split("...")[0]
    return f"{branch}, {len(files)} not committed" if files else branch


def say(message):
    print(json.dumps(message), flush=True)  # without flush it stays in Python


say({"type": "ready", "protocol": 1})
for question in sys.stdin:  # until kcodex closes it: then end
    ask = json.loads(question)
    say({"type": "line", "id": ask["id"], "text": line(ask["state"]["cwd"])})
