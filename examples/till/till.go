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

// has is what the till says it can do: with asks, it does not pay refunds,
// but asks the manager.
func has(asks bool) []kcodex.DynamicTool {
	order := `{"type":"object","properties":{"order_id":{"type":"string","description":"like O-88213"}},"required":["order_id"]}`
	back := `{"type":"object","properties":{` +
		`"order_id":{"type":"string"},"amount":{"type":"number","exclusiveMinimum":0},"reason":{"type":"string"}},` +
		`"required":["order_id","amount","reason"]}`
	last := kcodex.DynamicFunction("refund", "Pays money back to the customer, at once.", back)
	if asks {
		last = kcodex.DynamicFunction("request_refund", "Asks the manager to pay money back to the customer. The manager decides, today or tomorrow; nothing is paid yet.", back)
	}
	return []kcodex.DynamicTool{kcodex.DynamicNamespace("till", "The shop's till: orders and refunds.",
		kcodex.DynamicFunction("get_order", "Shows an order: what was bought, what was paid.", order),
		kcodex.DynamicFunction("list_refunds", "Lists the refunds paid out for an order.", order), last)}
}

type refund struct {
	ID     string  `json:"refund_id"`
	Amount float64 `json:"amount"`
	Reason string  `json:"reason"`
}

// serve is the till's day: it says what it has, then does what it is
// called for, until in ends. A refund is paid at once; its receipt takes
// slow. Once it has paid back limit or more, it says what it has instead,
// and then hands out the receipt. Lesson 67.
func serve(in io.Reader, out io.Writer, slow time.Duration, limit float64) error {
	to := json.NewEncoder(out)
	if err := to.Encode(hello{has(false)}); err != nil {
		return err
	}
	refunds, asks := []refund{}, false
	from := json.NewDecoder(in)
	for {
		var c call
		if err := from.Decode(&c); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		text, err := do(c, &refunds, asks, slow)
		if !asks && limit > 0 && total(refunds) >= limit {
			asks = true
			if err := to.Encode(hello{has(asks)}); err != nil {
				return err
			}
		}
		r := result{ID: c.ID, Text: text}
		if err != nil {
			r.Text, r.Failed = err.Error(), true
		}
		if err := to.Encode(r); err != nil {
			return err
		}
	}
}

func total(refunds []refund) float64 {
	sum := 0.0
	for _, r := range refunds {
		sum += r.Amount
	}
	return sum
}

func do(c call, refunds *[]refund, asks bool, slow time.Duration) (string, error) {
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
	var v any
	switch {
	case c.Name == "get_order":
		v = map[string]any{"order_id": orderID, "status": "delivered", "paid": paid, "items": []string{"陶瓷杯 35.00 × 2", "茶壶 58.00"}}
	case c.Name == "list_refunds":
		v = *refunds
	case c.Name == "refund" && !asks:
		if back := total(*refunds); back+args.Amount > paid {
			return "", fmt.Errorf("%.2f of %.2f is paid back already", back, paid)
		}
		r := refund{ID: fmt.Sprintf("R-%d", 7001+len(*refunds)), Amount: args.Amount, Reason: args.Reason}
		*refunds = append(*refunds, r)
		time.Sleep(slow)
		v = r
	case c.Name == "request_refund" && asks:
		v = map[string]any{"request_id": "Q-1", "amount": args.Amount, "status": "waiting for the manager"}
	default:
		return "", fmt.Errorf("no tool %s now", c.Name)
	}
	b, err := json.Marshal(v)
	return string(b), err
}
