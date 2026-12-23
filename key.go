// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"errors"
	"net/http"
)

// KeyService reads and revokes the API key of the client. It is the field Key of a [Client].
type KeyService struct{ core *core }

// Get describes the API key of the client.
func (s *KeyService) Get(ctx context.Context) (*KeyInfo, error) {
	return fetch[KeyInfo](ctx, s.core, call{method: http.MethodGet, path: "/v1/key"})
}

// Revoke ends the API key of the client for good. Every later call with it fails.
func (s *KeyService) Revoke(ctx context.Context) error {
	_, try, err := s.core.send(ctx, call{method: http.MethodPost, path: "/v1/key/revoke", status: http.StatusNoContent})
	if e, ok := errors.AsType[*APIError](err); ok && try > 1 && e.Status == http.StatusUnauthorized && e.Code == codeInvalidAPIKey {
		return nil // an earlier try revoked the key, and its answer was lost
	}
	return err
}
