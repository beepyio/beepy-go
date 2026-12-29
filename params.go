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
	ChannelID   string          `json:"channel_id,omitzero"`   // needed when the key has several channels and no default channel
	Title       string          `json:"title,omitzero"`        // required
	Text        string          `json:"text,omitzero"`         // the text under the title
	Priority    Priority        `json:"priority,omitzero"`     // how loud it is
	URL         string          `json:"url,omitzero"`          // the main link, https only
	Links       []PostLinkInput `json:"links,omitzero"`        // up to 5 more links
	Event       string          `json:"event,omitzero"`        // your label, such as "deploy.finished"
	Tags        []string        `json:"tags,omitzero"`         // up to 5 short labels
	Tone        Tone            `json:"tone,omitzero"`         // its meaning, shown as a color
	CollapseKey string          `json:"collapse_key,omitzero"` // a later post with the same key updates this one
	// ExpiresIn is in seconds.
	ExpiresIn int `json:"expires_in,omitzero"`
	// Body is a text, or a value that is sent as JSON. A []byte is refused, because it would arrive as base64: use
	// string(b) for a text and json.RawMessage(b) for JSON. An error or a *bytes.Buffer would arrive as {}: use its text.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"` // left out, the API works it out from the body
	Language string   `json:"language,omitzero"`  // of the code, only with BodyTypeCode
}

// PostLinkInput is a link of a new post. URL is required.
type PostLinkInput struct {
	URL      string `json:"url,omitzero"`       // required, https only
	Label    string `json:"label,omitzero"`     // the text to show
	Kind     string `json:"kind,omitzero"`      // "link" or "attachment"
	FileName string `json:"file_name,omitzero"` // only for an attachment
}

// PostListParams are the filters of [PostsService.List].
type PostListParams struct {
	ChannelID   string     `json:"channel_id,omitzero"`   // only posts of this channel
	Status      PostStatus `json:"status,omitzero"`       // only posts with this status
	Sender      string     `json:"sender,omitzero"`       // "self": only what this key sent
	CollapseKey string     `json:"collapse_key,omitzero"` // only posts with this key
	Tag         []string   `json:"tag,omitzero"`          // only posts that have every one of these tags
	Tone        Tone       `json:"tone,omitzero"`         // only posts with this tone
	Limit       int        `json:"limit,omitzero"`        // how many on a page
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
	ChannelID string        `json:"channel_id,omitzero"` // needed when the key has several channels and no default channel
	Title     string        `json:"title,omitzero"`      // required
	Text      string        `json:"text,omitzero"`       // the text under the title
	Priority  Priority      `json:"priority,omitzero"`   // how loud it is
	Kind      string        `json:"kind,omitzero"`       // what it is about, such as "deploy"
	Questions []AskQuestion `json:"questions,omitzero"`  // required, 1 to 4
	// Details show exactly what a yes starts; see [Ask.ApprovedFor]. Beepy writes the Text of such an ask itself.
	Details AskDetailsInput `json:"details,omitzero"`
	// ExpiresIn is in seconds.
	ExpiresIn          int            `json:"expires_in,omitzero"`
	Ref                string         `json:"ref,omitzero"`                  // your own ID, returned as it is
	Metadata           map[string]any `json:"metadata,omitzero"`             // your own data, returned as it is
	CallbackEndpointID string         `json:"callback_endpoint_id,omitzero"` // a webhook endpoint of the web dashboard
	TestOutcome        TestOutcome    `json:"test_outcome,omitzero"`         // only for a test key
	URL                string         `json:"url,omitzero"`                  // the main link, https only
	Event              string         `json:"event,omitzero"`                // your label, such as "deploy.finished"
	Tags               []string       `json:"tags,omitzero"`                 // up to 5 short labels
	Tone               Tone           `json:"tone,omitzero"`                 // its meaning, shown as a color
	// Body is a text, or a value that is sent as JSON. A []byte is refused, because it would arrive as base64: use
	// string(b) for a text and json.RawMessage(b) for JSON. An error or a *bytes.Buffer would arrive as {}: use its text.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"` // left out, the API works it out from the body
	Language string   `json:"language,omitzero"`  // of the code, only with BodyTypeCode
}

// AskDetailsInput is what a new ask shows of the thing that a yes starts. Runs is required.
//
// About, Where, Changes and Checks are one line each. A space at an end, or a character nobody sees, is an error,
// because the API would take it out.
type AskDetailsInput struct {
	// Runs is the command, commit, query or payment, letter for letter. Put … in the place of each secret in it, and
	// count them in HiddenParts.
	Runs      string `json:"runs,omitzero"`
	RunsKind  string `json:"runs_kind,omitzero"` // what Runs is, such as "command"
	About     string `json:"about,omitzero"`     // a line that explains it
	Where     string `json:"where,omitzero"`     // the place it runs in
	Changes   string `json:"changes,omitzero"`   // what it changes
	Checks    string `json:"checks,omitzero"`    // what was checked before
	Permanent bool   `json:"permanent,omitzero"` // it cannot be undone
	// Tied is your promise to start only what Runs and Where show, once. Beepy cannot check it.
	Tied bool `json:"tied,omitzero"`
	// HiddenParts is how many secrets stand as … in Runs. It is a pointer because 0 is a value of its own; see [Ptr].
	HiddenParts *int   `json:"hidden_parts,omitzero"`
	Replaces    string `json:"replaces,omitzero"` // the ID of the older ask that this one replaces
}

// TestOutcome says how the API answers an ask of a test key in place of a person.
type TestOutcome struct {
	Status  string                 `json:"status,omitzero"`  // "answered" or "expired"
	Answers map[string]AnswerValue `json:"answers,omitzero"` // by the key of the question
	// AfterS is in seconds. It is a pointer because 0 is a value of its own; see [Ptr].
	AfterS *int `json:"after_s,omitzero"`
}

// AskListParams are the filters of [AsksService.List].
type AskListParams struct {
	Ref       string    `json:"ref,omitzero"`        // only asks with this ID of yours
	Status    AskStatus `json:"status,omitzero"`     // only asks with this status
	ChannelID string    `json:"channel_id,omitzero"` // only asks of this channel
	Limit     int       `json:"limit,omitzero"`      // how many on a page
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
	ChannelID string   `json:"channel_id,omitzero"` // needed when the key has several channels and no default channel
	Title     string   `json:"title,omitzero"`      // required
	Text      string   `json:"text,omitzero"`       // the text under the title
	URL       string   `json:"url,omitzero"`        // the main link, https only
	Priority  Priority `json:"priority,omitzero"`   // how loud it is
	StepCount int      `json:"step_count,omitzero"` // how many steps there are
	StepLabel string   `json:"step_label,omitzero"` // what the first step is called
}

// RunUpdate is the progress of a run. Only the fields that are set change.
type RunUpdate struct {
	StepIndex int    `json:"step_index,omitzero"` // the step it is at
	StepCount int    `json:"step_count,omitzero"` // how many steps there are
	StepLabel string `json:"step_label,omitzero"` // what the step is called
	Text      string `json:"text,omitzero"`       // the text under the title
	// Progress is in percent. It is a pointer because 0 is a value of its own; see [Ptr].
	Progress *int `json:"progress,omitzero"`
}

// RunEnd is the end of a run. Result is required.
type RunEnd struct {
	Result RunResult `json:"result,omitzero"` // required
	Text   string    `json:"text,omitzero"`   // the text of the end
	URL    string    `json:"url,omitzero"`    // the main link, https only
	// Body is a text, or a value that is sent as JSON. A []byte is refused, because it would arrive as base64: use
	// string(b) for a text and json.RawMessage(b) for JSON. An error or a *bytes.Buffer would arrive as {}: use its text.
	Body     any      `json:"body,omitzero"`
	BodyType BodyType `json:"body_type,omitzero"` // left out, the API works it out from the body
	Language string   `json:"language,omitzero"`  // of the code, only with BodyTypeCode
}

// ChannelListParams are the filters of [ChannelsService.List].
type ChannelListParams struct {
	Type  ChannelType `json:"type,omitzero"`  // only channels of this type
	Limit int         `json:"limit,omitzero"` // how many on a page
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
	Query url.Values // put behind the path
	// JSON is a value that is sent as the JSON body; nil means no body. JSON that is written already goes in as a
	// json.RawMessage; a []byte is refused.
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
