"""The till again, in Python: python3 till.py [SECONDS a receipt takes].

It says what tools it has, a line of JSON on its standard output, then reads
calls from its standard input, a line each, and answers each with a line.
Lesson 66.
"""

import json
import signal
import sys
import time

ORDER = {"type": "object", "properties": {"order_id": {"type": "string"}}, "required": ["order_id"]}
REFUND = {
    "type": "object",
    "properties": {"order_id": {"type": "string"}, "amount": {"type": "number"}, "reason": {"type": "string"}},
    "required": ["order_id", "amount", "reason"],
}
PAID = 128.00
refunds = []


def say(message):
    print(json.dumps(message, ensure_ascii=False), flush=True)


def tool(name, description, schema):
    return {"type": "function", "name": name, "description": description, "inputSchema": schema}


def do(name, args, slow):
    if args["order_id"] != "O-88213":
        raise ValueError(f"no order {args['order_id']}")
    if name == "get_order":
        return {"order_id": "O-88213", "status": "delivered", "paid": PAID, "items": ["陶瓷杯 35.00 × 2", "茶壶 58.00"]}
    if name == "list_refunds":
        return refunds
    if name == "refund":
        if sum(r["amount"] for r in refunds) + args["amount"] > PAID:
            raise ValueError("more than was paid")
        refunds.append({"refund_id": f"R-{7001 + len(refunds)}", "amount": args["amount"], "reason": args["reason"]})
        time.sleep(slow)
        return refunds[-1]
    raise ValueError(f"no tool {name}")


def main():
    signal.signal(signal.SIGINT, signal.SIG_IGN)  # Ctrl+C in the terminal is not for the till
    slow = float(sys.argv[1]) if len(sys.argv) > 1 else 0
    say({"tools": [{"type": "namespace", "name": "till", "description": "The shop's till: orders and refunds.", "tools": [
        tool("get_order", "Shows an order: what was bought, what was paid.", ORDER),
        tool("list_refunds", "Lists the refunds paid out for an order.", ORDER),
        tool("refund", "Pays money back to the customer, at once.", REFUND),
    ]}]})
    for line in sys.stdin:
        call = json.loads(line)
        try:
            text = json.dumps(do(call["name"], call["arguments"], slow), ensure_ascii=False)
            say({"id": call["id"], "text": text})
        except (KeyError, ValueError) as e:
            say({"id": call["id"], "text": str(e), "failed": True})


main()
