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

// AskCreate is a new ask. Title and Questions are required.
type AskCreate struct {
	ChannelID string        `json:"channel_id,omitzero"`
	Title     string        `json:"title,omitzero"`
	Text      string        `json:"text,omitzero"`
	Priority  Priority      `json:"priority,omitzero"`
	Kind      string        `json:"kind,omitzero"`
	Questions []AskQuestion `json:"questions,omitzero"`
	// ExpiresIn is in seconds.
	ExpiresIn          int            `json:"expires_in,omitzero"`
	Ref                string         `json:"ref,omitzero"`
	Metadata           map[string]any `json:"metadata,omitzero"`
	CallbackEndpointID string         `json:"callback_endpoint_id,omitzero"`
	TestOutcome        TestOutcome    `json:"test_outcome,omitzero"`
	URL                string         `json:"url,omitzero"`
	Event              string         `json:"event,omitzero"`
	Tags               []string       `json:"tags,omitzero"`
	Tone               Tone           `json:"tone,omitzero"`
	// Body is a text, or a value that is sent as JSON.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"`
	Language string   `json:"language,omitzero"`
}

// TestOutcome says how the API answers an ask of a test key in place of a person.
type TestOutcome struct {
	Status  string                 `json:"status,omitzero"`
	Answers map[string]AnswerValue `json:"answers,omitzero"`
	// AfterS is in seconds. It is a pointer because 0 is a value of its own; see [Ptr].
	AfterS *int `json:"after_s,omitzero"`
}

// AskListParams are the filters of [AsksService.List].
type AskListParams struct {
	Ref       string    `json:"ref,omitzero"`
	Status    AskStatus `json:"status,omitzero"`
	ChannelID string    `json:"channel_id,omitzero"`
	Limit     int       `json:"limit,omitzero"`
	// Cursor is the NextCursor of the page before.
	Cursor string `json:"cursor,omitzero"`
}

func (p *AskListParams) query() url.Values {
	query := url.Values{}
	if p == nil {
		return query
	}
	setText(query, "ref", p.Ref)
	setText(query, "status", string(p.Status))
	setText(query, "channel_id", p.ChannelID)
	setNumber(query, "limit", p.Limit)
	setText(query, "cursor", p.Cursor)
	return query
}

// RunStart is a new run. RunKey and Title are required.
type RunStart struct {
	// RunKey is your own name for the run. While a run with this key is running, starting it again returns that run.
	RunKey    string   `json:"run_key,omitzero"`
	ChannelID string   `json:"channel_id,omitzero"`
	Title     string   `json:"title,omitzero"`
	Text      string   `json:"text,omitzero"`
	URL       string   `json:"url,omitzero"`
	Priority  Priority `json:"priority,omitzero"`
	StepCount int      `json:"step_count,omitzero"`
	StepLabel string   `json:"step_label,omitzero"`
}

// RunUpdate is the progress of a run. Only the fields that are set change.
type RunUpdate struct {
	StepIndex int    `json:"step_index,omitzero"`
	StepCount int    `json:"step_count,omitzero"`
	StepLabel string `json:"step_label,omitzero"`
	Text      string `json:"text,omitzero"`
	// Progress is in percent. It is a pointer because 0 is a value of its own; see [Ptr].
	Progress *int `json:"progress,omitzero"`
}

// RunEnd is the end of a run. Result is required.
type RunEnd struct {
	Result RunResult `json:"result,omitzero"`
	Text   string    `json:"text,omitzero"`
	URL    string    `json:"url,omitzero"`
	// Body is a text, or a value that is sent as JSON.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"`
	Language string   `json:"language,omitzero"`
}

// ChannelListParams are the filters of [ChannelsService.List].
type ChannelListParams struct {
	Type  ChannelType `json:"type,omitzero"`
	Limit int         `json:"limit,omitzero"`
	// Cursor is the NextCursor of the page before.
	Cursor string `json:"cursor,omitzero"`
}

func (p *ChannelListParams) query() url.Values {
	query := url.Values{}
	if p == nil {
		return query
	}
	setText(query, "type", string(p.Type))
	setNumber(query, "limit", p.Limit)
	setText(query, "cursor", p.Cursor)
	return query
}

// RawRequest is what [Client.Request] sends besides the method and the path.
type RawRequest struct {
	Query url.Values
	// JSON is a value that is sent as the JSON body; nil means no body.
	JSON any
	// IdempotencyKey also makes the SDK try a POST, PUT or PATCH again when another try can help.
	IdempotencyKey string
}

// Ptr returns a pointer to a value, for the fields that take one: RunUpdate{Progress: beepy.Ptr(0)}.
func Ptr[T any](value T) *T { return &value }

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
