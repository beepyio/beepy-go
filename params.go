// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"net/url"
	"strconv"
)

// In every type below, a field at its zero value is not sent, and the API uses its own default.

// PostCreate is a new post. Title is required.
type PostCreate struct {
	ChannelID   string          `json:"channel_id,omitzero"`
	Title       string          `json:"title,omitzero"`
	Text        string          `json:"text,omitzero"`
	Priority    Priority        `json:"priority,omitzero"`
	URL         string          `json:"url,omitzero"`
	Links       []PostLinkInput `json:"links,omitzero"`
	Event       string          `json:"event,omitzero"`
	Tags        []string        `json:"tags,omitzero"`
	Tone        Tone            `json:"tone,omitzero"`
	CollapseKey string          `json:"collapse_key,omitzero"`
	// ExpiresIn is in seconds.
	ExpiresIn int `json:"expires_in,omitzero"`
	// Body is a text, or a value that is sent as JSON.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"`
	Language string   `json:"language,omitzero"`
}

// PostLinkInput is a link of a new post. URL is required.
type PostLinkInput struct {
	URL      string `json:"url,omitzero"`
	Label    string `json:"label,omitzero"`
	Kind     string `json:"kind,omitzero"`
	FileName string `json:"file_name,omitzero"`
}

// PostListParams are the filters of [PostsService.List].
type PostListParams struct {
	ChannelID   string     `json:"channel_id,omitzero"`
	Status      PostStatus `json:"status,omitzero"`
	Sender      string     `json:"sender,omitzero"`
	CollapseKey string     `json:"collapse_key,omitzero"`
	Tag         []string   `json:"tag,omitzero"`
	Tone        Tone       `json:"tone,omitzero"`
	Limit       int        `json:"limit,omitzero"`
	// Cursor is the NextCursor of the page before.
	Cursor string `json:"cursor,omitzero"`
}

func (p *PostListParams) query() url.Values {
	query := url.Values{}
	if p == nil {
		return query
	}
	setText(query, "channel_id", p.ChannelID)
	setText(query, "status", string(p.Status))
	setText(query, "sender", p.Sender)
	setText(query, "collapse_key", p.CollapseKey)
	setText(query, "tone", string(p.Tone))
	setNumber(query, "limit", p.Limit)
	setText(query, "cursor", p.Cursor)
	for _, tag := range p.Tag {
		query.Add("tag", tag)
	}
	return query
}

func setText(query url.Values, name, value string) {
	if value != "" {
		query.Set(name, value)
	}
}

func setNumber(query url.Values, name string, value int) {
	if value != 0 {
		query.Set(name, strconv.Itoa(value))
	}
}
