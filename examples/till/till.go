package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

// The till itself, a program that knows nothing of models or of kcodex: it
// could as well be till.py, which is one, or an old thing in the shop's
// back room. It has one order, made up, and takes one call at a time.

const (
	orderID = "O-88213"
	paid    = 128.00
)

// has is what the till says it can do.
func has() []kcodex.DynamicTool {
	order := `{"type":"object","properties":{"order_id":{"type":"string","description":"like O-88213"}},"required":["order_id"]}`
	return []kcodex.DynamicTool{kcodex.DynamicNamespace("till", "The shop's till: orders and refunds.",
		kcodex.DynamicFunction("get_order", "Shows an order: what was bought, what was paid.", order),
		kcodex.DynamicFunction("list_refunds", "Lists the refunds paid out for an order.", order),
		kcodex.DynamicFunction("refund", "Pays money back to the customer, at once.", `{"type":"object","properties":{`+
			`"order_id":{"type":"string"},"amount":{"type":"number","exclusiveMinimum":0},"reason":{"type":"string"}},`+
			`"required":["order_id","amount","reason"]}`))}
}

type refund struct {
	ID     string  `json:"refund_id"`
	Amount float64 `json:"amount"`
	Reason string  `json:"reason"`
}

// serve is the till's day: it says what it has, then does what it is
// called for, until in ends. A refund is paid at once; its receipt takes
// slow.
func serve(in io.Reader, out io.Writer, slow time.Duration) error {
	to := json.NewEncoder(out)
	if err := to.Encode(hello{has()}); err != nil {
		return err
	}
	refunds := []refund{}
	from := json.NewDecoder(in)
	for {
		var c call
		if err := from.Decode(&c); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		text, err := do(c, &refunds, slow)
		r := result{ID: c.ID, Text: text}
		if err != nil {
			r.Text, r.Failed = err.Error(), true
		}
		if err := to.Encode(r); err != nil {
			return err
		}
	}
}

func do(c call, refunds *[]refund, slow time.Duration) (string, error) {
	var args struct {
		OrderID string  `json:"order_id"`
		Amount  float64 `json:"amount"`
		Reason  string  `json:"reason"`
	}
	if err := json.Unmarshal(c.Arguments, &args); err != nil {
		return "", err
	}
	if args.OrderID != orderID {
		return "", fmt.Errorf("no order %s", args.OrderID)
	}
	back := 0.0
	for _, r := range *refunds {
		back += r.Amount
	}
	var v any
	switch c.Name {
	case "get_order":
		v = map[string]any{"order_id": orderID, "status": "delivered", "paid": paid, "items": []string{"陶瓷杯 35.00 × 2", "茶壶 58.00"}}
	case "list_refunds":
		v = *refunds
	case "refund":
		if back+args.Amount > paid {
			return "", fmt.Errorf("%.2f of %.2f is paid back already", back, paid)
		}
		r := refund{ID: fmt.Sprintf("R-%d", 7001+len(*refunds)), Amount: args.Amount, Reason: args.Reason}
		*refunds = append(*refunds, r)
		time.Sleep(slow)
		v = r
	default:
		return "", fmt.Errorf("no tool %s", c.Name)
	}
	b, err := json.Marshal(v)
	return string(b), err
}
