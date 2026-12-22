// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// AsksService sends asks and reads their answers. It is the field Asks of a [Client].
type AsksService struct{ core *core }

// Create sends an ask and returns at once, without waiting for the answer. It takes [WithIdempotencyKey].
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
	created.Replayed = got.isReplayed(key)
	return created, nil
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
