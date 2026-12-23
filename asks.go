// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

// AsksService sends asks and reads their answers. It is the field Asks of a [Client].
type AsksService struct{ core *core }

// Create sends an ask and returns at once, without waiting for the answer. It takes [WithIdempotencyKey]. When another
// ask comes back than the one that was sent, the error is an [*APIError].
func (s *AsksService) Create(ctx context.Context, ask *AskCreate, opts ...CallOption) (*Ask, error) {
	key, err := optionsOfWrite(opts)
	if err != nil {
		return nil, err
	}
	return s.create(ctx, ask, key)
}

func (s *AsksService) create(ctx context.Context, ask *AskCreate, key idempotencyKey) (*Ask, error) {
	if ask == nil {
		return nil, configError("the ask is nil")
	}
	if err := checkNoBytes("AskCreate.Body", ask.Body); err != nil {
		return nil, err
	}
	got, _, err := s.core.send(ctx, call{method: http.MethodPost, path: "/v1/asks", body: ask, idempotencyKey: key.text})
	if err != nil {
		return nil, err
	}
	created, err := readWritten[Ask](got)
	if err != nil {
		return nil, err
	}
	if !isSameAsk(ask, created) {
		return nil, newAPIError(got, nil)
	}
	created.Replayed = got.isReplayed(key)
	return created, nil
}

// isSameAsk says whether the ask that came back is the one that was sent: its title, and the keys of its questions and
// options in their order. The answer to another ask must never count for this one.
func isSameAsk(sent *AskCreate, got *Ask) bool {
	isSameOption := func(a, b AskOption) bool { return a.Key == b.Key }
	isSameQuestion := func(a, b AskQuestion) bool {
		return a.Key == b.Key && slices.EqualFunc(a.Options, b.Options, isSameOption)
	}
	title := comparableTitle(got.Title)
	return title != "" && title == comparableTitle(sent.Title) &&
		len(got.Questions) > 0 && slices.EqualFunc(sent.Questions, got.Questions, isSameQuestion)
}

// comparableTitle leaves out what the API may take out of a title: control characters, marks of the writing direction
// and white space. A byte that is no text becomes U+FFFD, as in the JSON that was sent.
func comparableTitle(title string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r <= 0x20, 0x7F <= r && r <= 0xA0, 0x2000 <= r && r <= 0x200F, 0x2028 <= r && r <= 0x202F,
			0x205F <= r && r <= 0x206F, r == 0x3000, r == 0xFEFF:
			return -1
		default:
			return r
		}
	}, title)
}

// List reads one page of asks. Nil params mean no filter.
func (s *AsksService) List(ctx context.Context, params *AskListParams) (*Page[Ask], error) {
	return fetch[Page[Ask]](ctx, s.core, call{method: http.MethodGet, path: "/v1/asks", query: params.query()})
}

// Get reads an ask.
func (s *AsksService) Get(ctx context.Context, askID string) (*Ask, error) {
	return s.one(ctx, askID, call{method: http.MethodGet})
}

// Cancel takes an ask back before it is answered. When it already is, the error is an [*APIError] and its Problem
// holds the ask.
func (s *AsksService) Cancel(ctx context.Context, askID string) (*Ask, error) {
	return s.one(ctx, askID, call{method: http.MethodDelete})
}

// one makes a call to the address of an ask.
func (s *AsksService) one(ctx context.Context, askID string, what call) (*Ask, error) {
	path, err := askPath(askID, "")
	if err != nil {
		return nil, err
	}
	what.path = path
	got, _, err := s.core.send(ctx, what)
	if err != nil {
		return nil, err
	}
	return readAsk(got, askID)
}

func askPath(askID, after string) (string, error) {
	return inPath("/v1/asks/", "ask ID", askID, after)
}
