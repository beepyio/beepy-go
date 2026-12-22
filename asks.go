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
	if ask == nil {
		return nil, configError("the ask is nil")
	}
	key, err := idempotencyKeyOf(opts)
	if err != nil {
		return nil, err
	}
	got, _, err := s.core.send(ctx, call{method: http.MethodPost, path: "/v1/asks", body: ask, idempotencyKey: key})
	if err != nil {
		return nil, err
	}
	created, err := read[Ask](got)
	if err != nil {
		return nil, err
	}
	created.Replayed = got.isReplayed()
	return created, nil
}

// List reads one page of asks. Nil params mean no filter.
func (s *AsksService) List(ctx context.Context, params *AskListParams) (*Page[Ask], error) {
	return fetch[Page[Ask]](ctx, s.core, call{method: http.MethodGet, path: "/v1/asks", query: params.query()})
}

// Get reads an ask.
func (s *AsksService) Get(ctx context.Context, askID string) (*Ask, error) {
	return s.one(ctx, http.MethodGet, askID)
}

// Cancel takes an ask back before it is answered. When it already is, the error is an [*APIError] and its Problem
// holds the ask.
func (s *AsksService) Cancel(ctx context.Context, askID string) (*Ask, error) {
	return s.one(ctx, http.MethodDelete, askID)
}

func (s *AsksService) one(ctx context.Context, method, askID string) (*Ask, error) {
	path, err := askPath(askID, "")
	if err != nil {
		return nil, err
	}
	return fetch[Ask](ctx, s.core, call{method: method, path: path})
}

func askPath(askID, after string) (string, error) {
	return inPath("/v1/asks/", "ask ID", askID, after)
}
