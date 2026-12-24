"""The till again, in Python: python3 till.py [SECONDS a receipt takes [LIMIT]].

It says what tools it has, a line of JSON on its standard output, then reads
calls from its standard input, a line each, and answers each with a line.
Lesson 66. Once it has paid back LIMIT, it says what it has instead: refunds
are the manager's from there on. Lesson 67.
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


def has(asks):
    last = tool("refund", "Pays money back to the customer, at once.", REFUND)
    if asks:
        last = tool("request_refund", "Asks the manager to pay money back to the customer. The manager decides, today or tomorrow; nothing is paid yet.", REFUND)
    return {"tools": [{"type": "namespace", "name": "till", "description": "The shop's till: orders and refunds.", "tools": [
        tool("get_order", "Shows an order: what was bought, what was paid.", ORDER),
        tool("list_refunds", "Lists the refunds paid out for an order.", ORDER),
        last,
    ]}]}


def do(name, args, asks, slow):
    if args["order_id"] != "O-88213":
        raise ValueError(f"no order {args['order_id']}")
    if name == "get_order":
        return {"order_id": "O-88213", "status": "delivered", "paid": PAID, "items": ["陶瓷杯 35.00 × 2", "茶壶 58.00"]}
    if name == "list_refunds":
        return refunds
    if name == "refund" and not asks:
        if sum(r["amount"] for r in refunds) + args["amount"] > PAID:
            raise ValueError("more than was paid")
        refunds.append({"refund_id": f"R-{7001 + len(refunds)}", "amount": args["amount"], "reason": args["reason"]})
        time.sleep(slow)
        return refunds[-1]
    if name == "request_refund" and asks:
        return {"request_id": "Q-1", "amount": args["amount"], "status": "waiting for the manager"}
    raise ValueError(f"no tool {name} now")


def main():
    signal.signal(signal.SIGINT, signal.SIG_IGN)  # Ctrl+C in the terminal is not for the till
    slow = float(sys.argv[1]) if len(sys.argv) > 1 else 0
    limit = float(sys.argv[2]) if len(sys.argv) > 2 else 0
    asks = False
    say(has(asks))
    for line in sys.stdin:
        call = json.loads(line)
        try:
            result = {"text": json.dumps(do(call["name"], call["arguments"], asks, slow), ensure_ascii=False)}
        except (KeyError, ValueError) as e:
            result = {"text": str(e), "failed": True}
        if not asks and 0 < limit <= sum(r["amount"] for r in refunds):
            asks = True
            say(has(asks))
        say({"id": call["id"], **result})


main()
