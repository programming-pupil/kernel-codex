package apitest

import (
	"net/http"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// ModelsReply is one answer to a GET of the model catalog (Lesson 34):
// Catalog, the body, with ETag in the reply's ETag header; or Err, the
// API's error, with its status.
type ModelsReply struct {
	Catalog []byte
	ETag    string
	Err     *codexapi.APIError
	// Hold, if not nil, keeps the reply back until it is closed, or the
	// request ends: a test sees what comes while a fetch is under way.
	Hold chan struct{}
}

// ServeModels makes the server serve the model catalog: GET /models next
// to the API (/v1/models, or where At says), or GET at, a path of its own,
// if at is not "": the address a provider's model_catalog_url gives.
// reply says how to answer the nth GET, from 1. The token is checked as
// for a request for the model (Accept). Each GET is in Requests, its
// query too: client_version. Without ServeModels, /models is a 404.
func (s *Server) ServeModels(at string, reply func(n int) ModelsReply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models, s.modelsAt = reply, at
}

// ModelsURL is the address of the catalog's own path: at, on this server.
func (s *Server) ModelsURL(at string) string { return s.srv.URL + "/" + strings.TrimLeft(at, "/") }

// ModelsFetched is how many GETs of the catalog the server got.
func (s *Server) ModelsFetched() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.modelsSeen
}

func (s *Server) serveModels(w http.ResponseWriter, r *http.Request, reply func(int) ModelsReply, valid func(string) bool) {
	if token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); valid != nil && !valid(token) {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusUnauthorized, Type: "invalid_request_error",
			Code: "invalid_api_key", Message: "Incorrect API key provided: " + token + "."})
		return
	}
	s.mu.Lock()
	s.modelsSeen++
	n := s.modelsSeen
	s.mu.Unlock()
	m := reply(n)
	if m.Hold != nil {
		select {
		case <-m.Hold:
		case <-r.Context().Done():
			return
		}
	}
	if m.Err != nil {
		writeError(w, m.Err)
		return
	}
	if m.ETag != "" {
		w.Header().Set("ETag", m.ETag)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(m.Catalog)
}
