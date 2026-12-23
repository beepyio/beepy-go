// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// ChannelsService reads channels. It is the field Channels of a [Client].
type ChannelsService struct{ core *core }

// List reads one page of the channels the API key can reach. Nil params mean no filter.
func (s *ChannelsService) List(ctx context.Context, params *ChannelListParams) (*Page[Channel], error) {
	return fetch[Page[Channel]](ctx, s.core, call{method: http.MethodGet, path: "/v1/channels", query: params.query()})
}

// Get reads a channel.
func (s *ChannelsService) Get(ctx context.Context, channelID string) (*Channel, error) {
	path, err := inPath("/v1/channels/", "channel ID", channelID, "")
	if err != nil {
		return nil, err
	}
	return fetch[Channel](ctx, s.core, call{method: http.MethodGet, path: path})
}
