package apitest

import (
	"fmt"
	"net/http"
	"regexp"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 108: what a server holds the input of a request to. Each has rules of its own, and a
// conversation from elsewhere may break them.

// openAIsTerms are those of OpenAI's that a conversation from another server may break, in its
// words: gpt-6-luna was asked with such requests on 2027-01-01.
func openAIsTerms(req codexapi.ResponsesRequest) *codexapi.APIError {
	for i, it := range req.Input {
		at := fmt.Sprintf("input[%d]", i)
		if n := len(it.CallID); n > 64 {
			return tooLong(at+".call_id", n)
		}
		if n := len(it.Content); it.Type == "reasoning" && n > 0 {
			return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Code: "array_above_max_length", Param: at + ".content",
				Message: fmt.Sprintf("Invalid '%s.content': array too long. Expected an array with maximum length 0, but got an array with length %d instead.", at, n)}
		}
	}
	return nil
}

var chatName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// openAIsChatTerms are those of its Chat Completions.
func openAIsChatTerms(req codexapi.ChatRequest) *codexapi.APIError {
	for i, m := range req.Messages {
		for j, c := range m.ToolCalls {
			at := fmt.Sprintf("messages[%d].tool_calls[%d]", i, j)
			if n := len(c.ID); n > 64 {
				return tooLong(at+".id", n)
			}
			if !chatName.MatchString(c.Function.Name) {
				return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Code: "invalid_value", Param: at + ".function.name",
					Message: fmt.Sprintf("Invalid '%s.function.name': string does not match pattern. Expected a string that matches the pattern '^[a-zA-Z0-9_-]+$'.", at)}
			}
		}
	}
	return nil
}

func tooLong(param string, n int) *codexapi.APIError {
	return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Code: "string_above_max_length", Param: param,
		Message: fmt.Sprintf("Invalid '%s': string too long. Expected a string with maximum length 64, but got a string with length %d instead.", param, n)}
}
