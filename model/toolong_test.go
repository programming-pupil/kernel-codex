package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func TestAsTooLong(t *testing.T) {
	const openAI = "Your input exceeds the context window of this model. Please adjust your input and try again."
	for _, tt := range []struct {
		name string
		err  error
		want TooLong
		is   bool
	}{
		{"OpenAI, in the stream", &codexapi.StreamError{Event: "error", Code: "context_length_exceeded", Message: openAI}, TooLong{}, true},
		{"OpenAI, before it", &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "context_length_exceeded", Message: openAI}, TooLong{}, true},
		{"wrapped", fmt.Errorf("the summary: %w", &codexapi.StreamError{Code: "context_length_exceeded"}), TooLong{}, true},
		// vllm/renderers/params.py and tools/server/server-context.cpp, as of 2026-12-30
		{"vLLM", &codexapi.APIError{StatusCode: 400, Type: "BadRequestError", Message: "This model's maximum context length is 32768 tokens. However, your prompt contains 41230 input tokens, which exceeds this limit even without any output tokens. Please reduce the length of the input prompt."},
			TooLong{Limit: 32768, Had: 41230}, true},
		{"vLLM, which stopped counting", &codexapi.APIError{StatusCode: 400, Message: "This model's maximum context length is 32768 tokens. However, your prompt contains at least 32769 input tokens, which exceeds this limit"},
			TooLong{Limit: 32768, Had: 32769}, true},
		{"vLLM, by characters", &codexapi.APIError{StatusCode: 400, Message: "This model's maximum context length is 32768 tokens. However, your prompt contains 9000000 characters (more than 4194304 characters, which is the upper bound for 32768 input tokens)."},
			TooLong{Limit: 32768}, true},
		{"vLLM, with room kept for the reply", &codexapi.APIError{StatusCode: 400, Message: "This model's maximum context length is 32768 tokens. However, your prompt contains 30000 input tokens, which exceeds this limit"},
			TooLong{Limit: 32768}, true},
		{"llama.cpp", &codexapi.APIError{StatusCode: 400, Type: "exceed_context_size_error", Message: "request (9120 tokens) exceeds the available context size (8192 tokens), try increasing it"},
			TooLong{Limit: 8192, Had: 9120}, true},
		{"llama.cpp, in other words", &codexapi.APIError{StatusCode: 400, Type: "exceed_context_size_error", Message: "the prompt is too long"}, TooLong{}, true},
		{"vLLM, in the stream", &codexapi.StreamError{Event: "error", Message: "This model's maximum context length is 32768 tokens. However, your prompt contains 41230 input tokens"}, TooLong{Limit: 32768, Had: 41230}, true},
		{"413", &codexapi.APIError{StatusCode: 413, Message: "<html>nginx</html>"}, TooLong{Bytes: true}, true},
		{"413 with the other's code", &codexapi.APIError{StatusCode: 413, Code: "context_length_exceeded", Message: openAI}, TooLong{Bytes: true}, true},
		{"a body, by its words", &codexapi.APIError{StatusCode: 400, Message: "Request body too large"}, TooLong{Bytes: true}, true},

		{"too much for a minute", &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Request too large for gpt-6-luna: Limit 30000, Requested 45000"}, TooLong{}, false},
		{"another 400", &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: "Invalid type for 'input[3].output'"}, TooLong{}, false},
		{"a tool's description", &codexapi.APIError{StatusCode: 400, Code: "string_above_max_length", Message: "Invalid 'tools[0].description': string too long. Expected a string with maximum length 1024"}, TooLong{}, false},
		{"a reply cut short", &codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens"}, TooLong{}, false},
		{"no network", errors.New("dial tcp: no route to host"), TooLong{}, false},
		{"nothing", nil, TooLong{}, false},
	} {
		got, is := AsTooLong(tt.err)
		if got != tt.want || is != tt.is {
			t.Errorf("%s: AsTooLong = %+v, %v, want %+v, %v", tt.name, got, is, tt.want, tt.is)
		}
		if is && Classify(tt.err).Retry != Fatal {
			t.Errorf("%s: it is sent again as it is", tt.name)
		}
	}
	if !CutShort(&codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens"}) || CutShort(&codexapi.StreamError{Event: "response.incomplete", Code: "content_filter"}) || CutShort(nil) {
		t.Error("CutShort takes one for the other")
	}
}
