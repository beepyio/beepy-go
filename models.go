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
	ID           string       `json:"id"`            // names the post
	ChannelID    *string      `json:"channel_id"`    // nil for the key of a Connect app
	ConnectionID *string      `json:"connection_id"` // set when it went through a connection
	IsTest       *bool        `json:"is_test"`       // sent through a test connection and shown with a "Test" mark
	DryRun       *bool        `json:"dry_run"`       // made with a test key: checked, but never delivered
	Sender       Sender       `json:"sender"`        // who sent it
	Title        string       `json:"title"`         // the first line
	Text         *string      `json:"text"`          // the text under the title
	Priority     Priority     `json:"priority"`      // how loud it is
	URL          *string      `json:"url"`           // the main link
	Links        []PostLink   `json:"links"`         // more links, in the order they were sent
	Event        *string      `json:"event"`         // a label of the sender, such as "deploy.finished"
	Tags         []string     `json:"tags"`          // short labels to filter by
	Tone         Tone         `json:"tone"`          // its meaning, shown as a color
	CollapseKey  *string      `json:"collapse_key"`  // a later post with the same key updates this one
	Revision     int          `json:"revision"`      // 1, and one more after each update
	BodySummary  *BodySummary `json:"body_summary"`  // what the body is, without its content
	Status       PostStatus   `json:"status"`        // open or resolved
	ResolvedAt   *string      `json:"resolved_at"`   // when it was resolved
	ResolvedBy   *Sender      `json:"resolved_by"`   // who resolved it
	AskID        *string      `json:"ask_id"`        // the ask this post shows
	RunID        *string      `json:"run_id"`        // the run this post shows
	ExpiresAt    string       `json:"expires_at"`    // until when it may still be delivered
	CreatedAt    string       `json:"created_at"`    // when it was sent
	UpdatedAt    string       `json:"updated_at"`    // when it last changed

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
}

// PostWriteResult is the post that was written, and what the API did with the request.
type PostWriteResult struct {
	ID              string       `json:"id"`               // names the post
	ChannelID       *string      `json:"channel_id"`       // nil for the key of a Connect app
	ConnectionID    *string      `json:"connection_id"`    // set when it went through a connection
	IsTest          *bool        `json:"is_test"`          // sent through a test connection and shown with a "Test" mark
	DryRun          *bool        `json:"dry_run"`          // made with a test key: checked, but never delivered
	Sender          Sender       `json:"sender"`           // who sent it
	Title           string       `json:"title"`            // the first line
	Text            *string      `json:"text"`             // the text under the title
	Priority        Priority     `json:"priority"`         // how loud it is
	URL             *string      `json:"url"`              // the main link
	Links           []PostLink   `json:"links"`            // more links, in the order they were sent
	Event           *string      `json:"event"`            // a label of the sender, such as "deploy.finished"
	Tags            []string     `json:"tags"`             // short labels to filter by
	Tone            Tone         `json:"tone"`             // its meaning, shown as a color
	CollapseKey     *string      `json:"collapse_key"`     // a later post with the same key updates this one
	Revision        int          `json:"revision"`         // 1, and one more after each update
	BodySummary     *BodySummary `json:"body_summary"`     // what the body is, without its content
	Status          PostStatus   `json:"status"`           // open or resolved
	ResolvedAt      *string      `json:"resolved_at"`      // when it was resolved
	ResolvedBy      *Sender      `json:"resolved_by"`      // who resolved it
	AskID           *string      `json:"ask_id"`           // the ask this post shows
	RunID           *string      `json:"run_id"`           // the run this post shows
	ExpiresAt       string       `json:"expires_at"`       // until when it may still be delivered
	CreatedAt       string       `json:"created_at"`       // when it was sent
	UpdatedAt       string       `json:"updated_at"`       // when it last changed
	Outcome         string       `json:"outcome"`          // "created", "updated", "unchanged" or "duplicate"
	PriorityApplied *Priority    `json:"priority_applied"` // the priority the post really got, when the API names it
	IgnoredTags     []IgnoredTag `json:"ignored_tags"`     // the tags that were dropped

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
	// Replayed says that an earlier call with the same key of yours, given by [WithIdempotencyKey], wrote the post and this
	// one did nothing new. After a retry it can also be an earlier try of this call. Without a key of yours it is false.
	Replayed bool `json:"-"`
}

// PostLink is a link of a post.
type PostLink struct {
	URL      string  `json:"url"`       // where it leads
	Host     string  `json:"host"`      // the host name in URL
	Label    *string `json:"label"`     // the text to show
	Kind     string  `json:"kind"`      // "link" or "attachment"
	FileName *string `json:"file_name"` // of an attachment, only to show
}

// Sender is who sent or resolved a post.
type Sender struct {
	Type string  `json:"type"` // what kind of sender it is
	ID   *string `json:"id"`   // names the sender
	Name string  `json:"name"` // as it was when the post was sent
}

// BodySummary describes the body of a post without its content.
type BodySummary struct {
	Type     BodyType `json:"type"`     // how the body is written
	Keys     *int     `json:"keys"`     // the number of fields, for JSON and forms
	Lines    *int     `json:"lines"`    // the number of lines, for texts
	Rows     *int     `json:"rows"`     // the number of records, for CSV and NDJSON
	Bytes    int      `json:"bytes"`    // the size
	Invalid  *bool    `json:"invalid"`  // the body is not what its type says
	Language *string  `json:"language"` // of the code
}

// IgnoredTag is a tag the API did not take, and why.
type IgnoredTag struct {
	Tag    *string `json:"tag"`    // as it was sent
	Reason string  `json:"reason"` // such as "invalid" or "too_many"
}

// Ask is a question sent to a channel, with its answer when there is one.
//
// Take an ask only from the SDK: in one that you read yourself with [json.Unmarshal], nothing was checked, so
// [Ask.ApprovedFor] can say yes where it must say no.
type Ask struct {
	ID                 string         `json:"id"`                   // names the ask
	PostID             string         `json:"post_id"`              // the post that shows it
	ChannelID          *string        `json:"channel_id"`           // nil for the key of a Connect app
	ConnectionID       *string        `json:"connection_id"`        // set when it went through a connection
	DryRun             *bool          `json:"dry_run"`              // made with a test key: checked, but never delivered
	Kind               string         `json:"kind"`                 // what it is about, such as "deploy"
	Title              string         `json:"title"`                // the first line
	Text               *string        `json:"text"`                 // the text under the title
	Details            *AskDetails    `json:"details"`              // what a yes starts; nil when none were sent
	Changed            *AskChange     `json:"changed"`              // set when a newer ask has taken its place
	Questions          []AskQuestion  `json:"questions"`            // 1 to 4 questions, answered together
	Ref                *string        `json:"ref"`                  // your own ID, as you sent it
	Metadata           map[string]any `json:"metadata"`             // your own data, as you sent it; a number is a json.Number
	Tags               []string       `json:"tags"`                 // the tags of its post
	Tone               Tone           `json:"tone"`                 // the tone of its post
	IgnoredTags        []IgnoredTag   `json:"ignored_tags"`         // the tags that were dropped, only from Create
	CallbackEndpointID *string        `json:"callback_endpoint_id"` // the webhook endpoint that hears of the answer
	Status             AskStatus      `json:"status"`               // where it stands
	ExpiresAt          string         `json:"expires_at"`           // until when it can be answered
	Answer             *AskAnswer     `json:"answer"`               // nil until it is answered
	CancelledAt        *string        `json:"cancelled_at"`         // when it was canceled
	CancelledBy        *string        `json:"cancelled_by"`         // "sender", "member" or "post_deleted"
	Escalation         *AskEscalation `json:"escalation"`           // how far its escalation went
	CreatedAt          string         `json:"created_at"`           // when it was sent
	RetryAfterS        *int           `json:"retry_after_s"`        // while pending: seconds until the next wait call

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
	// Replayed says that an earlier call with the same key of yours, given by [WithIdempotencyKey], made the ask and this
	// one did nothing new. After a retry it can also be an earlier try of this call. Without a key of yours it is false.
	Replayed bool `json:"-"`
}

// AskDetails is what an ask shows of the thing that a yes starts.
type AskDetails struct {
	Runs        string  `json:"runs"`         // the command, commit, query or payment, letter for letter
	RunsKind    *string `json:"runs_kind"`    // what Runs is, such as "command"
	About       *string `json:"about"`        // a line that explains it
	Where       *string `json:"where"`        // the place it runs in
	Changes     *string `json:"changes"`      // what it changes
	Checks      *string `json:"checks"`       // what was checked before
	Permanent   bool    `json:"permanent"`    // it cannot be undone
	Tied        bool    `json:"tied"`         // the sender promised to start only this, once
	HiddenParts int     `json:"hidden_parts"` // how many secrets stand as … in Runs
	Replaces    *string `json:"replaces"`     // the ID of the older ask that this one replaces
}

// AskChange says that a newer ask has taken the place of an ask.
type AskChange struct {
	At    string  `json:"at"`     // when
	Now   *string `json:"now"`    // what the newer ask runs
	AskID string  `json:"ask_id"` // names the newer ask
}

// WaitResult is an ask after a wait for its answer, and how the wait ended.
type WaitResult struct {
	Ask Ask     `json:"ask"` // as it was when the wait ended
	End WaitEnd `json:"end"` // how the wait ended

	// Replayed says that an earlier call with the same key of yours, given by [WithIdempotencyKey], made the ask and this
	// one did nothing new. After a retry it can also be an earlier try of this call. Without a key of yours it is false.
	Replayed bool `json:"-"`
}

// AskQuestion is one question of an ask. It is both sent and returned.
type AskQuestion struct {
	Key       string      `json:"key,omitzero"`        // names the question inside the ask
	Text      string      `json:"text,omitzero"`       // may be empty when the title is the question
	Options   []AskOption `json:"options,omitzero"`    // 2 to 4, or none with AllowText
	Multi     bool        `json:"multi,omitzero"`      // several options may be chosen
	AllowText bool        `json:"allow_text,omitzero"` // a text may be given
}

// AskOption is one option of a question. It is both sent and returned.
type AskOption struct {
	Key         string `json:"key,omitzero"`         // names the option inside the question
	Label       string `json:"label,omitzero"`       // the text on the button
	Description string `json:"description,omitzero"` // a line that explains it
	Recommended bool   `json:"recommended,omitzero"` // the option the sender suggests
}

// AskAnswer is the answer to an ask: one entry in Answers for each question, under its key.
type AskAnswer struct {
	Answers    map[string]AnswerValue `json:"answers"`     // by the key of the question
	AnsweredBy *PersonName            `json:"answered_by"` // nil for the key of a Connect app
	AnsweredAt string                 `json:"answered_at"` // when it was given
	AnsweredAs *string                `json:"answered_as"` // "recipient" or "stand_in"
	Source     *string                `json:"source"`      // "app", "notification", "panel", or "test" for a test key
}

// AnswerValue is the answer to one question: the keys of the chosen options, a text, or both.
type AnswerValue struct {
	Options []string `json:"options,omitzero"` // the keys of the chosen options
	Text    *string  `json:"text,omitzero"`    // nil when no text was given
}

// AskEscalation says how far the escalation of an unanswered ask went.
type AskEscalation struct {
	Step                 string  `json:"step"`                    // "none", "channel" or "stand_in"
	EscalatedAt          *string `json:"escalated_at"`            // when the channel was rung again
	StandInNotifiedAt    *string `json:"stand_in_notified_at"`    // when the stand-in got the ask
	StandInSkippedReason *string `json:"stand_in_skipped_reason"` // why the stand-in did not get it
}

// PersonName is a person by name.
type PersonName struct {
	UserID    *string `json:"user_id"`    // names the person
	FirstName string  `json:"first_name"` // first name
	LastName  string  `json:"last_name"`  // last name
}

// Run is a job that reports its progress.
type Run struct {
	ID           string    `json:"id"`             // names the run
	PostID       string    `json:"post_id"`        // the post that shows it
	ChannelID    string    `json:"channel_id"`     // where it is shown
	RunKey       string    `json:"run_key"`        // your own name for it
	DryRun       *bool     `json:"dry_run"`        // made with a test key: checked, but never delivered
	Title        string    `json:"title"`          // the first line
	Status       RunStatus `json:"status"`         // where it stands
	Seq          int       `json:"seq"`            // grows with each change
	StepIndex    *int      `json:"step_index"`     // the step it is at
	StepCount    *int      `json:"step_count"`     // how many steps there are
	StepLabel    *string   `json:"step_label"`     // what the step is called
	Progress     *int      `json:"progress"`       // in percent
	ResultText   *string   `json:"result_text"`    // the text of its end
	StartedAt    string    `json:"started_at"`     // when it started
	LastUpdateAt *string   `json:"last_update_at"` // when it last reported
	EndedAt      *string   `json:"ended_at"`       // when it ended

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
	// Replayed says that this call did nothing new: a run with the same run key was running already, or an earlier call
	// with the same key of yours, given by [WithIdempotencyKey], started or ended this one. After a retry with a key of
	// yours it can also be an earlier try of this call.
	Replayed bool `json:"-"`
}

// Channel is a channel the API key can reach.
type Channel struct {
	ID          string      `json:"id"`          // names the channel in every call
	Code        string      `json:"code"`        // a number for people; it opens nothing
	Type        ChannelType `json:"type"`        // how it takes posts
	Recipients  string      `json:"recipients"`  // "only_me", "team" or "custom"
	Name        string      `json:"name"`        // its name
	Description *string     `json:"description"` // what it is for
	Paused      *Pause      `json:"paused"`      // nil when it is not paused
	CreatedAt   string      `json:"created_at"`  // when it was made

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
}

// Pause says since when and why a channel is paused.
type Pause struct {
	At     string  `json:"at"`     // since when
	Reason string  `json:"reason"` // such as "owner" or "flood"
	Until  *string `json:"until"`  // nil when no end is set
}

// KeyInfo describes the API key of the client. It never holds the key itself.
type KeyInfo struct {
	ID                 string              `json:"id"`                    // names the key; it is not the key
	Kind               string              `json:"kind"`                  // "api" or "connect"
	Mode               *KeyMode            `json:"mode"`                  // live or test
	Name               string              `json:"name"`                  // its name
	Prefix             string              `json:"prefix"`                // how the key starts, such as "bpy_live_"
	Last4              string              `json:"last4"`                 // its last four characters
	Scopes             []string            `json:"scopes"`                // what it may do
	Workspace          *KeyWorkspace       `json:"workspace"`             // nil for the key of a Connect app
	App                *KeyApp             `json:"app"`                   // only for the key of a Connect app
	ChannelAccess      *string             `json:"channel_access"`        // "all", or "custom" for those in Channels
	Channels           []KeyChannel        `json:"channels"`              // the listed channels, only with custom access
	DefaultChannel     *KeyChannel         `json:"default_channel"`       // where a post without a channel goes
	ReachedChannels    []KeyReachedChannel `json:"reached_channels"`      // the channels it can send to now, 200 at most
	ReachedCount       *int                `json:"reached_count"`         // how many it can send to now
	Maker              *KeyMaker           `json:"maker"`                 // who made it
	Origin             *string             `json:"origin"`                // where it was made
	ExpiresAt          *string             `json:"expires_at"`            // nil when it does not expire
	RateLimitPerMinute *int                `json:"rate_limit_per_minute"` // calls in a minute
	Usage              []UsageLine         `json:"usage"`                 // its limits and their use

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
}

// KeyWorkspace is the workspace of an API key.
type KeyWorkspace struct {
	ID      string  `json:"id"`       // names the workspace
	Name    string  `json:"name"`     // its name
	PlanKey *string `json:"plan_key"` // its plan
}

// KeyApp is the app of an API key.
type KeyApp struct {
	ID     string `json:"id"`     // names the app
	Name   string `json:"name"`   // its name
	Status string `json:"status"` // such as "live" or "suspended"
	Mode   string `json:"mode"`   // "test" or "live"
}

// KeyChannel is a channel on the list of an API key.
type KeyChannel struct {
	ID   string `json:"id"`   // names the channel
	Name string `json:"name"` // its name
}

// KeyReachedChannel is a channel an API key can send to now.
type KeyReachedChannel struct {
	ID         string `json:"id"`         // names the channel
	Name       string `json:"name"`       // its name
	Recipients string `json:"recipients"` // "only_me", "team" or "custom"
	Default    bool   `json:"default"`    // a post without a channel goes here
}

// KeyMaker is who made an API key.
type KeyMaker struct {
	ID    string  `json:"id"`    // names the person
	Name  *string `json:"name"`  // nil when the account is deleted
	Email *string `json:"email"` // only for a key made by the sign-in of the CLI
}

// UsageLine is one limit and how much of it is used.
type UsageLine struct {
	LimitKey string  `json:"limit_key"` // such as "posts_month"
	Limit    *int    `json:"limit"`     // nil means no limit
	Used     int     `json:"used"`      // how much is used
	ResetsAt *string `json:"resets_at"` // when it starts again at 0
}

// Problem is what the API says about an error. See [APIError].
type Problem struct {
	Type        string       `json:"type"`          // a URL that names the problem; it may lead nowhere
	Title       string       `json:"title"`         // a short text for developers
	Status      int          `json:"status"`        // the HTTP status
	Detail      *string      `json:"detail"`        // more about this case
	Code        string       `json:"code"`          // what to compare in code
	RequestID   string       `json:"request_id"`    // names the request, for the support
	Errors      []FieldError `json:"errors"`        // what is wrong with each field
	LimitKey    *string      `json:"limit_key"`     // the limit that was reached
	Limit       *int         `json:"limit"`         // how much it allows
	Used        *int         `json:"used"`          // how much is used
	ResetsAt    *string      `json:"resets_at"`     // when it starts again at 0
	RetryAfterS *int         `json:"retry_after_s"` // seconds to wait before another try
	Surface     *string      `json:"surface"`       // what is switched off for now
	Scope       *string      `json:"scope"`         // "global" or "workspace", with Surface
	Ask         *Ask         `json:"ask"`           // the ask, when it can no longer be changed

	Platform      *string `json:"platform"`       // of an app that is too old: which one
	MinVersion    *string `json:"min_version"`    // the oldest version that still works
	LatestVersion *string `json:"latest_version"` // the newest version
	StoreURL      *string `json:"store_url"`      // where to get it

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
}

// FieldError says what is wrong with one field of a request.
type FieldError struct {
	Field   string `json:"field"`   // such as "questions[0].options[2].label"
	Code    string `json:"code"`    // such as "required" or "too_long"
	Message string `json:"message"` // a text for developers
}

// Page is one page of a list. NextCursor asks for the next one; it is nil on the last page.
type Page[T any] struct {
	Data       []T     `json:"data"`        // the entries
	NextCursor *string `json:"next_cursor"` // nil on the last page

	Extra map[string]json.RawMessage `json:"-"` // the fields this version of the SDK does not know
}

// RawResponse is the answer to [Client.Request].
type RawResponse struct {
	Status  int         `json:"status"`  // the HTTP status
	Headers http.Header `json:"headers"` // the HTTP headers
	// JSON is the body, read as [encoding/json.Unmarshal] reads into an any, but with each number as an
	// [encoding/json.Number]: a float64 would change a large one. It is nil when there is no body.
	JSON any `json:"json"`
}
