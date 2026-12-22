// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"encoding/json"
	"net/http"
)

// The lists below are open: the API may send a value that has no constant here, and it is kept as it is.

// Priority is how loud a post is.
type Priority string

// The priorities.
const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "normal"
	PriorityUrgent Priority = "urgent"
)

// Tone is the meaning of a post, shown as its color. It never changes the delivery; that is the [Priority].
type Tone string

// The tones.
const (
	ToneNeutral Tone = "neutral"
	ToneInfo    Tone = "info"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneError   Tone = "error"
)

// PostStatus says whether a post is still open.
type PostStatus string

// The statuses of a post.
const (
	PostStatusOpen     PostStatus = "open"
	PostStatusResolved PostStatus = "resolved"
)

// AskStatus says where an ask stands.
type AskStatus string

// The statuses of an ask.
const (
	AskStatusPending   AskStatus = "pending"
	AskStatusAnswered  AskStatus = "answered"
	AskStatusExpired   AskStatus = "expired"
	AskStatusCancelled AskStatus = "cancelled"
)

// RunStatus says where a run stands.
type RunStatus string

// The statuses of a run.
const (
	RunStatusRunning   RunStatus = "running"
	RunStatusSucceeded RunStatus = "succeeded"
	RunStatusFailed    RunStatus = "failed"
	RunStatusCancelled RunStatus = "cancelled"
	RunStatusStale     RunStatus = "stale"
)

// RunResult is how a run ended.
type RunResult string

// The results of a run.
const (
	RunResultSucceeded RunResult = "succeeded"
	RunResultFailed    RunResult = "failed"
	RunResultCancelled RunResult = "cancelled"
)

// WaitEnd says how a wait for an answer ended: the status of the ask, or [WaitEndOpen] when the time limit of the wait
// passed first.
type WaitEnd string

// The ends of a wait.
const (
	WaitEndAnswered  WaitEnd = "answered"
	WaitEndExpired   WaitEnd = "expired"
	WaitEndCancelled WaitEnd = "cancelled"
	WaitEndOpen      WaitEnd = "open"
)

// BodyType is the form of a body.
type BodyType string

// The body types.
const (
	BodyTypeText     BodyType = "text"
	BodyTypeJSON     BodyType = "json"
	BodyTypeXML      BodyType = "xml"
	BodyTypeForm     BodyType = "form"
	BodyTypeLog      BodyType = "log"
	BodyTypeMarkdown BodyType = "markdown"
	BodyTypeDiff     BodyType = "diff"
	BodyTypeNDJSON   BodyType = "ndjson"
	BodyTypeCode     BodyType = "code"
	BodyTypeCSV      BodyType = "csv"
)

// ChannelType is how a channel takes posts.
type ChannelType string

// The channel types.
const (
	ChannelTypeAPI     ChannelType = "api"
	ChannelTypeWebhook ChannelType = "webhook"
	ChannelTypeForm    ChannelType = "form"
	ChannelTypeEmail   ChannelType = "email"
	ChannelTypeAgent   ChannelType = "agent"
	ChannelTypeConnect ChannelType = "connect"
	ChannelTypeApp     ChannelType = "app"
)

// KeyMode says whether an API key sends for real.
type KeyMode string

// The modes of an API key.
const (
	KeyModeLive KeyMode = "live"
	KeyModeTest KeyMode = "test"
)

// Post is one notification in a channel.
//
// In this and every other returned type, a pointer is nil when the API sent no value, and Extra holds the fields this
// version of the SDK does not know. Times are text, as the API sends them.
type Post struct {
	ID           string       `json:"id"`
	ChannelID    *string      `json:"channel_id"`
	ConnectionID *string      `json:"connection_id"`
	IsTest       *bool        `json:"is_test"`
	DryRun       *bool        `json:"dry_run"`
	Sender       Sender       `json:"sender"`
	Title        string       `json:"title"`
	Text         *string      `json:"text"`
	Priority     Priority     `json:"priority"`
	URL          *string      `json:"url"`
	Links        []PostLink   `json:"links"`
	Event        *string      `json:"event"`
	Tags         []string     `json:"tags"`
	Tone         Tone         `json:"tone"`
	CollapseKey  *string      `json:"collapse_key"`
	Revision     int          `json:"revision"`
	BodySummary  *BodySummary `json:"body_summary"`
	Status       PostStatus   `json:"status"`
	ResolvedAt   *string      `json:"resolved_at"`
	ResolvedBy   *Sender      `json:"resolved_by"`
	AskID        *string      `json:"ask_id"`
	RunID        *string      `json:"run_id"`
	ExpiresAt    string       `json:"expires_at"`
	CreatedAt    string       `json:"created_at"`
	UpdatedAt    string       `json:"updated_at"`

	Extra map[string]json.RawMessage `json:"-"`
}

// PostWriteResult is the post that was written, and what the API did with the request.
type PostWriteResult struct {
	ID              string       `json:"id"`
	ChannelID       *string      `json:"channel_id"`
	ConnectionID    *string      `json:"connection_id"`
	IsTest          *bool        `json:"is_test"`
	DryRun          *bool        `json:"dry_run"`
	Sender          Sender       `json:"sender"`
	Title           string       `json:"title"`
	Text            *string      `json:"text"`
	Priority        Priority     `json:"priority"`
	URL             *string      `json:"url"`
	Links           []PostLink   `json:"links"`
	Event           *string      `json:"event"`
	Tags            []string     `json:"tags"`
	Tone            Tone         `json:"tone"`
	CollapseKey     *string      `json:"collapse_key"`
	Revision        int          `json:"revision"`
	BodySummary     *BodySummary `json:"body_summary"`
	Status          PostStatus   `json:"status"`
	ResolvedAt      *string      `json:"resolved_at"`
	ResolvedBy      *Sender      `json:"resolved_by"`
	AskID           *string      `json:"ask_id"`
	RunID           *string      `json:"run_id"`
	ExpiresAt       string       `json:"expires_at"`
	CreatedAt       string       `json:"created_at"`
	UpdatedAt       string       `json:"updated_at"`
	Outcome         string       `json:"outcome"`
	PriorityApplied *Priority    `json:"priority_applied"`
	IgnoredTags     []IgnoredTag `json:"ignored_tags"`

	Extra map[string]json.RawMessage `json:"-"`
	// Replayed says that an earlier call with the same idempotency key wrote the post, and this one wrote nothing.
	Replayed bool `json:"-"`
}

// PostLink is a link of a post.
type PostLink struct {
	URL      string  `json:"url"`
	Host     string  `json:"host"`
	Label    *string `json:"label"`
	Kind     string  `json:"kind"`
	FileName *string `json:"file_name"`
}

// Sender is who sent or resolved a post.
type Sender struct {
	Type string  `json:"type"`
	ID   *string `json:"id"`
	Name string  `json:"name"`
}

// BodySummary describes the body of a post without its content.
type BodySummary struct {
	Type     BodyType `json:"type"`
	Keys     *int     `json:"keys"`
	Lines    *int     `json:"lines"`
	Rows     *int     `json:"rows"`
	Bytes    int      `json:"bytes"`
	Invalid  *bool    `json:"invalid"`
	Language *string  `json:"language"`
}

// IgnoredTag is a tag the API did not take, and why.
type IgnoredTag struct {
	Tag    *string `json:"tag"`
	Reason string  `json:"reason"`
}

// Ask is a question sent to a channel, with its answer when there is one.
type Ask struct {
	ID                 string         `json:"id"`
	PostID             string         `json:"post_id"`
	ChannelID          *string        `json:"channel_id"`
	ConnectionID       *string        `json:"connection_id"`
	DryRun             *bool          `json:"dry_run"`
	Kind               string         `json:"kind"`
	Title              string         `json:"title"`
	Text               *string        `json:"text"`
	Questions          []AskQuestion  `json:"questions"`
	Ref                *string        `json:"ref"`
	Metadata           map[string]any `json:"metadata"`
	Tags               []string       `json:"tags"`
	Tone               Tone           `json:"tone"`
	IgnoredTags        []IgnoredTag   `json:"ignored_tags"`
	CallbackEndpointID *string        `json:"callback_endpoint_id"`
	Status             AskStatus      `json:"status"`
	ExpiresAt          string         `json:"expires_at"`
	Answer             *AskAnswer     `json:"answer"`
	CancelledAt        *string        `json:"cancelled_at"`
	CancelledBy        *string        `json:"cancelled_by"`
	Escalation         *AskEscalation `json:"escalation"`
	CreatedAt          string         `json:"created_at"`
	RetryAfterS        *int           `json:"retry_after_s"`

	Extra map[string]json.RawMessage `json:"-"`
	// Replayed says that an earlier call with the same idempotency key made the ask, and this one made nothing.
	Replayed bool `json:"-"`
}

// WaitResult is an ask after a wait for its answer, and how the wait ended.
type WaitResult struct {
	Ask Ask     `json:"ask"`
	End WaitEnd `json:"end"`

	// Replayed says that an earlier call with the same idempotency key made the ask, and this one made nothing.
	Replayed bool `json:"-"`
}

// AskQuestion is one question of an ask. It is both sent and returned.
type AskQuestion struct {
	Key       string      `json:"key,omitzero"`
	Text      string      `json:"text,omitzero"`
	Options   []AskOption `json:"options,omitzero"`
	Multi     bool        `json:"multi,omitzero"`
	AllowText bool        `json:"allow_text,omitzero"`
}

// AskOption is one option of a question. It is both sent and returned.
type AskOption struct {
	Key         string `json:"key,omitzero"`
	Label       string `json:"label,omitzero"`
	Description string `json:"description,omitzero"`
	Recommended bool   `json:"recommended,omitzero"`
}

// AskAnswer is the answer to an ask: one entry in Answers for each question, under its key.
type AskAnswer struct {
	Answers    map[string]AnswerValue `json:"answers"`
	AnsweredBy *PersonName            `json:"answered_by"`
	AnsweredAt string                 `json:"answered_at"`
	AnsweredAs *string                `json:"answered_as"`
	Source     *string                `json:"source"`
}

// AnswerValue is the answer to one question: the keys of the chosen options, a text, or both.
type AnswerValue struct {
	Options []string `json:"options,omitzero"`
	Text    *string  `json:"text,omitzero"`
}

// AskEscalation says how far the escalation of an unanswered ask went.
type AskEscalation struct {
	Step                 string  `json:"step"`
	EscalatedAt          *string `json:"escalated_at"`
	StandInNotifiedAt    *string `json:"stand_in_notified_at"`
	StandInSkippedReason *string `json:"stand_in_skipped_reason"`
}

// PersonName is a person by name.
type PersonName struct {
	UserID    *string `json:"user_id"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
}

// Run is a job that reports its progress.
type Run struct {
	ID           string    `json:"id"`
	PostID       string    `json:"post_id"`
	ChannelID    string    `json:"channel_id"`
	RunKey       string    `json:"run_key"`
	DryRun       *bool     `json:"dry_run"`
	Title        string    `json:"title"`
	Status       RunStatus `json:"status"`
	Seq          int       `json:"seq"`
	StepIndex    *int      `json:"step_index"`
	StepCount    *int      `json:"step_count"`
	StepLabel    *string   `json:"step_label"`
	Progress     *int      `json:"progress"`
	ResultText   *string   `json:"result_text"`
	StartedAt    string    `json:"started_at"`
	LastUpdateAt *string   `json:"last_update_at"`
	EndedAt      *string   `json:"ended_at"`

	Extra map[string]json.RawMessage `json:"-"`
	// Replayed says that the run was already there, and this call started or ended nothing.
	Replayed bool `json:"-"`
}

// Channel is a channel the API key can reach.
type Channel struct {
	ID          string      `json:"id"`
	Code        string      `json:"code"`
	Type        ChannelType `json:"type"`
	Recipients  string      `json:"recipients"`
	Name        string      `json:"name"`
	Description *string     `json:"description"`
	Paused      *Pause      `json:"paused"`
	CreatedAt   string      `json:"created_at"`

	Extra map[string]json.RawMessage `json:"-"`
}

// Pause says since when and why a channel is paused.
type Pause struct {
	At     string  `json:"at"`
	Reason string  `json:"reason"`
	Until  *string `json:"until"`
}

// KeyInfo describes the API key of the client. It never holds the key itself.
type KeyInfo struct {
	ID                 string              `json:"id"`
	Kind               string              `json:"kind"`
	Mode               *KeyMode            `json:"mode"`
	Name               string              `json:"name"`
	Prefix             string              `json:"prefix"`
	Last4              string              `json:"last4"`
	Scopes             []string            `json:"scopes"`
	Workspace          *KeyWorkspace       `json:"workspace"`
	App                *KeyApp             `json:"app"`
	ChannelAccess      *string             `json:"channel_access"`
	Channels           []KeyChannel        `json:"channels"`
	DefaultChannel     *KeyChannel         `json:"default_channel"`
	ReachedChannels    []KeyReachedChannel `json:"reached_channels"`
	ReachedCount       *int                `json:"reached_count"`
	Maker              *KeyMaker           `json:"maker"`
	Origin             *string             `json:"origin"`
	ExpiresAt          *string             `json:"expires_at"`
	RateLimitPerMinute *int                `json:"rate_limit_per_minute"`
	Usage              []UsageLine         `json:"usage"`

	Extra map[string]json.RawMessage `json:"-"`
}

// KeyWorkspace is the workspace of an API key.
type KeyWorkspace struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	PlanKey *string `json:"plan_key"`
}

// KeyApp is the app of an API key.
type KeyApp struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Mode   string `json:"mode"`
}

// KeyChannel is a channel on the list of an API key.
type KeyChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// KeyReachedChannel is a channel an API key can send to now.
type KeyReachedChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Recipients string `json:"recipients"`
	Default    bool   `json:"default"`
}

// KeyMaker is who made an API key.
type KeyMaker struct {
	ID    string  `json:"id"`
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// UsageLine is one limit and how much of it is used.
type UsageLine struct {
	LimitKey string  `json:"limit_key"`
	Limit    *int    `json:"limit"`
	Used     int     `json:"used"`
	ResetsAt *string `json:"resets_at"`
}

// Problem is what the API says about an error. See [APIError].
type Problem struct {
	Type        string       `json:"type"`
	Title       string       `json:"title"`
	Status      int          `json:"status"`
	Detail      *string      `json:"detail"`
	Code        string       `json:"code"`
	RequestID   string       `json:"request_id"`
	Errors      []FieldError `json:"errors"`
	LimitKey    *string      `json:"limit_key"`
	Limit       *int         `json:"limit"`
	Used        *int         `json:"used"`
	ResetsAt    *string      `json:"resets_at"`
	RetryAfterS *int         `json:"retry_after_s"`
	Surface     *string      `json:"surface"`
	Scope       *string      `json:"scope"`
	Ask         *Ask         `json:"ask"`

	Extra map[string]json.RawMessage `json:"-"`
}

// FieldError says what is wrong with one field of a request.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Page is one page of a list. NextCursor asks for the next one; it is nil on the last page.
type Page[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"next_cursor"`

	Extra map[string]json.RawMessage `json:"-"`
}

// RawResponse is the answer to [Client.Request].
type RawResponse struct {
	Status  int         `json:"status"`
	Headers http.Header `json:"headers"`
	// JSON is the body, read as [encoding/json.Unmarshal] reads into an any; nil when there is none.
	JSON any `json:"json"`
}
