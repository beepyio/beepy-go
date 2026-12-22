// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// AsksService sends asks and reads their answers. It is the field Asks of a [Client].
type AsksService struct{ core *core }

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
	path, err := inPath("/v1/asks/", "ask ID", askID, "")
	if err != nil {
		return nil, err
	}
	return fetch[Ask](ctx, s.core, call{method: method, path: path})
}
