package osstest_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/oss/osstest"
)

// TestFakeAnswersAsOllama: what the fake sends is what Ollama v0.40.18
// sends: gin's 404 for a path it has no route for, a pull's lines in
// api.ProgressResponse's order with a 0 left out, an error before the
// stream as a JSON reply with its status.
func TestFakeAnswersAsOllama(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(model string) osstest.PullScript {
			if model == "bad" {
				return osstest.PullScript{Status: http.StatusInternalServerError, Error: "boom"}
			}
			return osstest.PullScript{Lines: osstest.PullLines(osstest.Layer{Digest: osstest.GPTOSS20B[3].Digest, Size: 18})}
		}})
	get := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, fake.Root()+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("POST", "/v1/responses", "{}"); code != 404 || body != "404 page not found" {
		t.Errorf("POST /v1/responses with no API: %d %q", code, body)
	}
	if code, body := get("GET", "/api/version", ""); code != 200 || body != "{\"version\":\"0.40.18\"}\n" {
		t.Errorf("GET /api/version: %d %q", code, body)
	}
	if code, body := get("POST", "/api/pull", `{"model":"bad"}`); code != 500 || body != "{\"error\":\"boom\"}\n" {
		t.Errorf("POST /api/pull bad: %d %q", code, body)
	}
	want := `{"status":"pulling manifest"}
{"status":"pulling d8ba2f9a17b3","digest":"sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182","total":18}
{"status":"pulling d8ba2f9a17b3","digest":"sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182","total":18,"completed":4}
{"status":"pulling d8ba2f9a17b3","digest":"sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182","total":18,"completed":9}
{"status":"pulling d8ba2f9a17b3","digest":"sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182","total":18,"completed":13}
{"status":"pulling d8ba2f9a17b3","digest":"sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182","total":18,"completed":18}
{"status":"verifying sha256 digest"}
{"status":"writing manifest"}
{"status":"success"}
`
	if code, body := get("POST", "/api/pull", `{"model":"m"}`); code != 200 || body != want {
		t.Errorf("POST /api/pull: %d\n%s", code, body)
	}
	if got := fake.Models(); len(got) != 1 || got[0] != "m" {
		t.Errorf("models after the pull: %q", got)
	}
}
