package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// script is the one gpt-6-luna wrote for the question, as it came.
const script = `const ids = await tools.list_orders({});
const orders = [];
for (const id of ids) {
  try {
    orders.push(await tools.get_order({id}));
  } catch (e) {
    orders.push({id, error: String(e)});
  }
}
const bad = orders.filter(o => !o.error && o.lines.reduce((s,l) => s + l.quantity*l.unit_price, 0) + o.shipping - o.discount !== o.total)
  .map(o => {
    const calculated = o.lines.reduce((s,l) => s + l.quantity*l.unit_price, 0) + o.shipping - o.discount;
    return {id:o.id, calculated, total:o.total, difference:calculated-o.total};
  });
text({count:ids.length, bad});`

// TestOrders: with a script, three orders go into the session; one by one,
// all twenty.
func TestOrders(t *testing.T) {
	var out bytes.Buffer
	m := modeltest.New(t, modeltest.Calls(modeltest.CustomCall("c1", "exec", script)), modeltest.Answer("三单不对。"))
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, true, question, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\n      list_orders {}\n", "\n      get_order {\"id\":\"O-1020\"}\n", "2 requests, 22 calls; ",
		`{"count":20,"bad":[{"id":"O-1004","calculated":5500,"total":7500,"difference":-2000},{"id":"O-1011",`, `"difference":-800}]}`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}

	out.Reset()
	calls := make([]codexapi.Item, 20)
	for i := range calls {
		calls[i] = modeltest.Call(fmt.Sprintf("c%d", i+2), "get_order", fmt.Sprintf(`{"id":"O-%d"}`, 1001+i))
	}
	m = modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "list_orders", `{}`)), modeltest.Calls(calls...), modeltest.Answer("三单不对。"))
	if err := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, false, question, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "3 requests, 21 calls; ") {
		t.Errorf("one by one:\n%s", out.String())
	}
}
