package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

const check = `// @exec: {"yield_time_ms": 120000}
const bad = [];
await Promise.all(Array.from({length: 40}, async (_, i) => {
  for (const o of await tools.list_orders({page: i + 1})) {
    const sum = o.lines.reduce((s, l) => s + l.quantity * l.price, 0);
    if (sum === o.total) continue;
    if (bad.push({id: o.id, region: o.region, off: o.total - sum}) === 1) notify("the first: " + o.id);
  }
}));
store("bad", bad);
text(bad.length + " are wrong");
notify("done");`

const byRegion = `const by = {};
for (const o of load("bad") ?? []) by[o.region] = (by[o.region] ?? 0) + 1;
text(by);`

// TestLedger: the script says which is the first wrong order, and the model
// hears it while the others are fetched; the second question fetches
// nothing; after the session was resumed, what was stored is gone, and the
// model is told so.
func TestLedger(t *testing.T) {
	exec := func(id, src string) modeltest.Reply { return modeltest.Calls(modeltest.CustomCall(id, "exec", src)) }
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t,
			exec("a", check), modeltest.Calls(modeltest.Call("b", "wait", `{"cell_id":"1","yield_time_ms":60000}`)), modeltest.Answer("查完了。"),
			exec("c", byRegion), modeltest.Answer("华东最多。"),
			exec("d", byRegion), exec("e", check), modeltest.Calls(modeltest.Call("f", "wait", `{"cell_id":"3","yield_time_ms":60000}`)), modeltest.Answer("重查过了。"))
		var out bytes.Buffer
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", ToolMode: kcodex.ToolModeCodeMode, SessionsDir: t.TempDir()}
		if err := run(t.Context(), cfg, &out, 3*time.Second, 3, []string{"查一遍", "差多少？", "华南呢？"}); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			// Eight pages come at once: which is read first is chance.
			"  3.0s the model reads:\n       Script running with cell ID 1\n       Wall time 3.0 seconds\n       Output:\n       the first: A-0",
			" 15.0s the model reads:\n       Script completed\n       Wall time 12.0 seconds\n       Output:\n       54 are wrong\n       done\n       Stored for later scripts: \"bad\" (2.",
			" 15.0s 3 requests, 40 pages fetched\n",
			" 15.0s 2 requests, 0 pages fetched\n",
			" 15.0s the session was closed, and is resumed\n",
			"load found nothing under \"bad\", and gave the script undefined. Nothing is stored. What was stored before this session was resumed, or forked, is gone: get it anew.\n",
			" 30.0s 4 requests, 40 pages fetched\n",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("no %q in\n%s", want, out.String())
			}
		}
	})
}
