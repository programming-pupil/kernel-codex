package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// forecast is what the weather tool returns, as JSON.
type forecast struct {
	City  string  `json:"city"`
	TempC float64 `json:"temp_c"`
	Sky   string  `json:"sky"`
}

// getWeather is a tool whose output a program reads as data: it says so in
// an output schema.
func getWeather() tools.Tool {
	spec := codexapi.FunctionTool("get_weather", "查一个城市现在的天气。",
		json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`))
	spec.OutputSchema = json.RawMessage(`{"type":"object","properties":{
		"city":{"type":"string"},
		"temp_c":{"type":"number","description":"摄氏度"},
		"sky":{"enum":["晴","多云","雨","雪"]}},
		"required":["city","temp_c","sky"],"additionalProperties":false}`)
	return tools.New(spec, func(_ context.Context, a struct{ City string }) (string, error) {
		b, err := json.Marshal(forecast{City: a.City, TempC: 3, Sky: "晴"})
		return string(b), err
	})
}

// TestOutputFits: what the tool really returns, run as the model calls it,
// fits the schema it declares. If the tool's output changes and its schema
// does not, this test is where it shows.
func TestOutputFits(t *testing.T) {
	w := getWeather()
	r := tools.MustRegistry(w)
	out := r.Run(context.Background(), codexapi.Item{Type: "function_call", Name: "get_weather", Arguments: `{"city":"北京"}`})
	if err := tools.CheckOutput(w, out); err != nil {
		t.Errorf("get_weather returned %s:\n%v", out, err)
	}
	// In a namespace it is the same tool.
	if err := tools.CheckOutput(tools.Namespaced("w", "", w)[0], out); err != nil {
		t.Errorf("in a namespace: %v", err)
	}
}

// TestCheckOutputSays: outputs that drifted from the schema, and what
// CheckOutput says of each.
func TestCheckOutputSays(t *testing.T) {
	w := getWeather()
	for _, tc := range []struct{ out, want string }{
		{`{"city":"北京","temp_c":-2.5,"sky":"雪"}`, ""},
		{`{"city":"北京","temperature":3,"sky":"晴"}`,
			"/: missing required property \"temp_c\"\n/temperature: unexpected property (the schema has no \"temperature\")"},
		{`{"city":"北京","temp_c":"3","sky":"晴"}`, "/temp_c: want number, got string"},
		{`{"city":"北京","temp_c":3,"sky":"阴"}`, `/sky: "阴" is not one of "晴", "多云", "雨", "雪"`},
		{"北京 3 度，晴", "tools: get_weather: the output is not JSON"},
	} {
		err := tools.CheckOutput(w, tc.out)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("CheckOutput(%s) = %q, want %q", tc.out, got, tc.want)
		}
	}
	// A tool that declares no output schema: whatever it returns.
	if err := tools.CheckOutput(named("touch"), "随便什么"); err != nil {
		t.Errorf("CheckOutput of a tool with no output schema: %v", err)
	}
}

// TestOutputSchemaChecked: an output schema that is not a JSON object is
// refused when the tool is registered.
func TestOutputSchemaChecked(t *testing.T) {
	for _, s := range []string{`"object"`, `[{"type":"string"}]`, `{"type":`} {
		spec := codexapi.FunctionTool("get_weather", "", nil)
		spec.OutputSchema = json.RawMessage(s)
		want := "tools: get_weather: the output schema is not a JSON object"
		if err := tools.Check(spec); err == nil || err.Error() != want {
			t.Errorf("Check with output schema %s = %v, want %s", s, err, want)
		}
	}
}
