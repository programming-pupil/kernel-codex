package main

import (
	"net/url"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/quota"
)

// Lesson 90: the limits of the account kcodex sends its requests on.

// listen has k hear all that the server says to m: a turn's requests, a
// search's, a picture's, for all of them go out by m's client.
func listen(m model.Model, k *quota.Keeper) {
	c := clientOf(m)
	if chat, ok := m.(model.Chat); ok { // no Responses API, but limits all the same
		c = chat.Client
	}
	if c != nil {
		c.Heard = k.Heard
	}
}

// placeOf is who the requests to provider id go to. openai with an
// openai_base_url is not OpenAI, but whoever is at that address.
func placeOf(id string, p provider.Info) quota.Place {
	base := p.BaseURL
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	host := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		host = u.Host
	}
	switch {
	case host == "api.openai.com" || host == "chatgpt.com":
		return quota.Place{Name: "OpenAI", OpenAI: true}
	case id == provider.OpenAI || p.Name == "":
		return quota.Place{Name: host}
	}
	return quota.Place{Name: p.Name}
}
