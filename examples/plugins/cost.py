#!/usr/bin/env python3
"""A line for kcodex: what it has cost so far.

In ~/.kcodex/config.toml, with your model's prices, in dollars a million
tokens: input, cached input, output:

    [features]
    ui_plugins = true

    [ui_plugins.cost]
    command = "/path/to/kernel-codex/examples/plugins/cost.py"
    args = ["2", "0.2", "8"]
"""

import json
import sys

fresh, cached, output = (float(price) / 1e6 for price in sys.argv[1:4])


def line(state):
    if not state["requests"]:
        return ""
    old = state["cached_tokens"]
    dollars = (state["input_tokens"] - old) * fresh + old * cached + state["output_tokens"] * output
    n = state["requests"]
    return f"{n} request{'s' if n != 1 else ''}, {state['seconds']:.0f}s, ${dollars:.4f}"


def say(message):
    print(json.dumps(message), flush=True)


say({"type": "ready", "protocol": 1})
for question in sys.stdin:
    ask = json.loads(question)
    say({"type": "line", "id": ask["id"], "text": line(ask["state"])})
