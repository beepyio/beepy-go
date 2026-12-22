// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// ChannelsService reads channels. It is the field Channels of a [Client].
type ChannelsService struct{ core *core }

// Get reads a channel.
func (s *ChannelsService) Get(ctx context.Context, channelID string) (*Channel, error) {
	path, err := inPath("/v1/channels/", "channel ID", channelID, "")
	if err != nil {
		return nil, err
	}
	return fetch[Channel](ctx, s.core, call{method: http.MethodGet, path: path})
}
