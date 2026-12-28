// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

// Package beepytest tests code that uses Beepy, with no network, no API key and no real wait.
//
// Make a [Fake] with [New] and give its Client to your code. Say first what the person answers:
//
//	fake := beepytest.New(t)
//	fake.Approve()
//	deploy(t.Context(), fake.Client)
//
// The client is the normal one of the SDK, with its own checks, retries and waits. Only the network and the clock
// behind it are not real: a wait of 10 minutes ends at once.
//
// # The script
//
// [Fake.Approve], [Fake.Deny], [Fake.Answer], [Fake.Expire] and [Fake.NoAnswer] each belong to one ask, in the order
// the asks are sent. An ask that was sent before its line takes the next free one when it is first read. [Fake.Fail]
// and [Fake.NoNetwork] start when every line above is taken, and last until the end of the test. Then only an ask that
// has its line can still be read.
//
// Sending and resolving posts, reporting runs and canceling asks need no line. What comes back has the fields that were
// sent, made-up IDs that count up and a fixed time; a field that your code did not send is empty. An ask shows the
// Details that were sent, so a test can also check what a yes is for.
//
// A line that no ask took is not reported. Check [Fake.SentAsks] too, so that code which sends no ask fails the test.
//
// # Mistakes
//
// A script that does not fit the code fails the test, with a text that names the fix: an ask nobody answers, an answer
// the ask does not have, a call the fake does not play. It is reported with the Error method of the test, so code that
// passes over every error of the SDK cannot hide it. The call returns a [*beepy.NetworkError], and every later use of
// the fake reports the mistake again.
//
// # What it does not play
//
// The fake does not check what the API checks: limits, permissions, channels and the fields of a request. Only an ask
// without a title or without questions is an error here too, an [*beepy.APIError] with another code. It plays no
// lists, no second call with the same idempotency key or run key, and no answer of a stand-in. For these, use a test key
// with the real API, or a normal client with [beepy.WithBaseURL] at a server of your own.
package beepytest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	beepy "github.com/beepyio/beepy-go"
	"github.com/beepyio/beepy-go/internal/hooks"
)

const (
	apiKey  = "bpy_test_fake" // made up
	address = "https://" + host
	host    = "beepy.invalid" // no name under .invalid can ever exist

	// Every object has the same times.
	createdAt = "2026-01-01T00:00:00Z"
	expiresAt = "2026-01-02T00:00:00Z"

	retryAfterS = 30 // of an ask that is still pending
	shortWaits  = 10 // how many wait calls for one ask take no time

	reasonNoNetwork = "no such host"
	reasonMistake   = "the test has a mistake; the test log names it"
)

// Fake is a Beepy for one test. It may be used by several goroutines at the same time.
type Fake struct {
	// Client is for the code under test. It is a normal client that can reach only this fake.
	Client *beepy.Client

	t testing.TB

	mu         sync.Mutex
	now        time.Time
	lines      []line   // the ask lines nobody has taken yet
	failure    *failure // nil: none
	mistake    string   // the first one; empty: none
	sent       []SentRequest
	lastID     int
	lastPostID int
	waits      map[string]int // how many wait calls each ask got
	asks       map[string]*ask
	posts      map[string]*beepy.Post
	runs       map[string]*beepy.Run // by ID
	runKeys    map[string]*beepy.Run // the newest run with each run key
}

// line is an ask line of the script.
type line struct {
	name    string // as it stands in the test, for the text of a mistake
	status  beepy.AskStatus
	answers map[string]string // of an ask that is answered
}

// failure is a failure line of the script.
type failure struct {
	name   string
	status int // 0: no network
	code   string
}

// ask is an ask as it was sent, and what becomes of it.
type ask struct {
	beepy.Ask
	line        *line // nil: none yet
	isCancelled bool
}

// SentRequest is a request that a call has sent.
type SentRequest struct {
	Method string // such as "POST"
	Path   string // from /v1/, percent-encoded as it was sent
	// JSON is the body, read as [encoding/json.Unmarshal] reads into an any, but with each number as an
	// [encoding/json.Number]. It is nil when there was no body.
	JSON           any
	IdempotencyKey string // empty when there was none
}

// New makes a fake for one test. It reads nothing from the environment.
func New(t testing.TB) *Fake {
	t.Helper()
	start, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{
		t: t, now: start,
		waits: map[string]int{},
		asks:  map[string]*ask{}, posts: map[string]*beepy.Post{}, runs: map[string]*beepy.Run{}, runKeys: map[string]*beepy.Run{},
	}
	f.Client, err = beepy.New(apiKey, beepy.WithBaseURL(address), beepy.WithHTTPClient(&http.Client{Transport: network{f}}))
	if err != nil {
		t.Fatal(err)
	}
	hooks.Install(f.Client, hooks.Hooks{Sleep: f.sleep, Now: f.clock})
	return f
}

// Approve lets the person approve the next ask: the answer to its question "confirm" is the option "approve". For an
// ask with other keys use [Fake.Answer].
func (f *Fake) Approve() {
	f.t.Helper()
	f.addLine(line{"Approve()", beepy.AskStatusAnswered, map[string]string{"confirm": "approve"}})
}

// Deny lets the person deny the next ask: the answer to its question "confirm" is the option "deny". For an ask with
// other keys use [Fake.Answer].
func (f *Fake) Deny() {
	f.t.Helper()
	f.addLine(line{"Deny()", beepy.AskStatusAnswered, map[string]string{"confirm": "deny"}})
}

// Answer lets the person answer the next ask. The answers name each question of the ask by its key. The value is the
// key of one of its options, or a text when the question has AllowText.
func (f *Fake) Answer(answers map[string]string) {
	f.t.Helper()
	f.addLine(line{"Answer(...)", beepy.AskStatusAnswered, maps.Clone(answers)})
}

// Expire lets the next ask expire without an answer.
func (f *Fake) Expire() {
	f.t.Helper()
	f.addLine(line{name: "Expire()", status: beepy.AskStatusExpired})
}

// NoAnswer leaves the next ask open: nobody has answered it when the wait of your code ends.
func (f *Fake) NoAnswer() {
	f.t.Helper()
	f.addLine(line{name: "NoAnswer()", status: beepy.AskStatusPending})
}

// Fail lets the API answer with an error from here on: a status from 400 to 599, and the code of the problem, such as
// 429 and "limit_exceeded". The client tries again when it would do so with the real API.
func (f *Fake) Fail(status int, code string) {
	f.t.Helper()
	f.use(func() {
		switch {
		case status < 400 || status > 599:
			f.wrong(`Fail(%d, "%s") is no error of the API. Use a status from 400 to 599.`, status, code)
		case strings.TrimSpace(code) == "":
			f.wrong(`Fail(%d, "%s") has no code. Name the one your code looks for, such as "limit_exceeded".`, status, code)
		default:
			f.setFailure(failure{"Fail(...)", status, code})
		}
	})
}

// NoNetwork takes the network away from here on: every call returns a [*beepy.NetworkError].
func (f *Fake) NoNetwork() {
	f.t.Helper()
	f.use(func() { f.setFailure(failure{name: "NoNetwork()"}) })
}

// Sent returns every request that was sent and is not a GET, in order. A call is there once, however many tries it
// took, and also when it failed.
func (f *Fake) Sent() []SentRequest {
	f.t.Helper()
	return f.sentTo("")
}

// SentPosts returns the posts that were sent, in order. In a Body that is not a text, each number is an
// [encoding/json.Number].
func (f *Fake) SentPosts() []beepy.PostCreate {
	f.t.Helper()
	return bodiesOf[beepy.PostCreate](f.sentTo("/v1/posts"))
}

// SentAsks returns the asks that were sent, in order. In Metadata, and in a Body that is not a text, each number is an
// [encoding/json.Number].
func (f *Fake) SentAsks() []beepy.AskCreate {
	f.t.Helper()
	return bodiesOf[beepy.AskCreate](f.sentTo("/v1/asks"))
}

// sentTo returns the requests that made something at a path, or all of them when it is empty. After a mistake it still
// returns them: code behind the first check may read an entry.
func (f *Fake) sentTo(path string) []SentRequest {
	f.t.Helper()
	f.use(func() {})
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.sent), func(r SentRequest) bool {
		return path != "" && (r.Method != http.MethodPost || r.Path != path)
	})
}

func bodiesOf[T any](requests []SentRequest) []T {
	bodies := make([]T, len(requests))
	for i, request := range requests {
		written, _ := json.Marshal(request.JSON) // it was read from JSON
		bodies[i] = decoded[T](written)
	}
	return bodies
}

// use does one thing with the fake, unless a mistake was made before. Then, and when this is one, the test fails.
func (f *Fake) use(do func()) (isGood bool) {
	f.t.Helper()
	f.mu.Lock()
	if f.mistake == "" {
		do()
	}
	mistake := f.mistake
	f.mu.Unlock()
	if mistake != "" {
		f.t.Error(mistake)
	}
	return mistake == ""
}

// wrong notes a mistake.
func (f *Fake) wrong(format string, args ...any) { f.mistake = fmt.Sprintf(format, args...) }

func (f *Fake) addLine(l line) {
	f.t.Helper()
	f.use(func() {
		if f.isLast(l.name) {
			f.lines = append(f.lines, l)
		}
	})
}

func (f *Fake) setFailure(what failure) {
	if f.isLast(what.name) {
		f.failure = &what
	}
}

// isLast says whether a line may stand here. Nothing may stand below a failure line, because it would never be reached.
func (f *Fake) isLast(name string) bool {
	if f.failure != nil {
		f.wrong("%s stands below %s, which lasts until the end of the test. Put it above.", name, f.failure.name)
	}
	return f.failure == nil
}

func (f *Fake) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// sleep moves the clock and returns at once. After a mistake it ends the call, which would else go on for all its tries
// or its whole wait.
func (f *Fake) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	if f.mistake != "" {
		return &beepy.NetworkError{URL: address, Reason: reasonMistake}
	}
	return nil
}

// network is the transport of the client. It opens no connection.
type network struct{ fake *Fake }

// answer is what a request gets.
type answer struct {
	status int // 0: no network
	body   any // nil: none
}

func (n network) RoundTrip(request *http.Request) (*http.Response, error) {
	n.fake.t.Helper()
	var body []byte
	if request.Body != nil {
		defer request.Body.Close()
		var err error
		if body, err = io.ReadAll(request.Body); err != nil {
			return nil, err
		}
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	var got answer
	var written []byte
	var err error
	isGood := n.fake.use(func() {
		if got = n.fake.answerTo(request, body); got.body != nil {
			written, err = json.Marshal(got.body) // here, because another goroutine may change what it points to
		}
	})
	switch {
	case !isGood:
		return nil, &net.DNSError{Err: reasonMistake, Name: host}
	case err != nil:
		return nil, err
	case got.status == 0:
		return nil, &net.DNSError{Err: reasonNoNetwork, Name: host, IsNotFound: true}
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", got.status, http.StatusText(got.status)),
		StatusCode:    got.status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(written)),
		ContentLength: int64(len(written)),
		Request:       request,
	}, nil
}

func (f *Fake) answerTo(request *http.Request, body []byte) answer {
	path := request.URL.EscapedPath()
	if request.Method != http.MethodGet && hooks.TryOf(request.Context()) == 1 {
		f.sent = append(f.sent, SentRequest{request.Method, path, decoded[any](body), request.Header.Get("Idempotency-Key")})
	}
	operation, id := operationOf(request.Method, path)
	if operation == "GET asks/{id}/wait" {
		f.hold(id)
	}
	if f.failure != nil && len(f.lines) == 0 && !f.isReadOfOwnLine(operation, id) {
		return f.failure.answer()
	}
	switch operation {
	case "POST posts":
		return f.createPost(decoded[beepy.PostCreate](body))
	case "GET posts/{id}":
		if post := f.posts[id]; post != nil {
			return answer{http.StatusOK, post}
		}
	case "POST posts/{id}/resolve":
		return f.resolvePost(id)
	case "DELETE posts/{id}":
		return answer{http.StatusNoContent, nil}
	case "POST asks":
		return f.createAsk(decoded[beepy.AskCreate](body))
	case "GET asks/{id}", "GET asks/{id}/wait":
		if ask := f.asks[id]; ask != nil {
			return answer{http.StatusOK, f.read(ask)}
		}
	case "DELETE asks/{id}":
		return f.cancelAsk(id)
	case "POST runs":
		return f.startRun(decoded[beepy.RunStart](body))
	case "GET runs/{id}":
		if run := f.runOf(id); run != nil {
			return answer{http.StatusOK, run}
		}
	case "PATCH runs/{id}":
		return f.updateRun(id, decoded[beepy.RunUpdate](body))
	case "POST runs/{id}/end":
		return f.endRun(id, decoded[beepy.RunEnd](body))
	}
	why := "the fake does not play this call"
	if id != "" && request.Method == http.MethodGet {
		why = "this test has made nothing with that ID"
	}
	f.wrong("%s %s: %s. Use a normal client with beepy.WithBaseURL at a server of your own for it.", request.Method, path, why)
	return answer{}
}

// hold moves the clock during a wait call, as the API holds such a call open. The first calls for an ask take no time.
// Then each takes twice as long as the one before, so a wait of any length ends after a few of them.
func (f *Fake) hold(askID string) {
	f.waits[askID]++
	if more := f.waits[askID] - shortWaits; more > 0 {
		f.now = f.now.Add(retryAfterS * time.Second << min(more, 28)) // 28: more is no time.Duration
	}
}

// operationOf names what a request does, such as "GET posts/{id}", and the ID in its path.
func operationOf(method, path string) (operation, id string) {
	parts := strings.Split(strings.TrimPrefix(path, "/v1/"), "/")
	if len(parts) > 1 && parts[1] != "" {
		if text, err := url.PathUnescape(parts[1]); err == nil {
			parts[1], id = "{id}", text
		}
	}
	return method + " " + strings.Join(parts, "/"), id
}

// isReadOfOwnLine names the one kind of request that goes on during a failure.
func (f *Fake) isReadOfOwnLine(operation, id string) bool {
	ask := f.asks[id]
	return strings.HasPrefix(operation, "GET asks/{id}") && ask != nil && ask.line != nil
}

func (w *failure) answer() answer {
	if w.status == 0 {
		return answer{}
	}
	return answer{w.status, map[string]any{"type": "about:blank", "title": "An error the test asked for", "status": w.status, "code": w.code}}
}

func (f *Fake) newID() string {
	f.lastID++
	return fmt.Sprintf("00000000-0000-7000-8000-%012d", f.lastID)
}

// newPostID makes the ID of the post that shows an ask or a run.
func (f *Fake) newPostID() string {
	f.lastPostID++
	return fmt.Sprintf("00000000-0000-7000-9000-%012d", f.lastPostID)
}

func (f *Fake) createPost(sent beepy.PostCreate) answer {
	post := &beepy.Post{
		ID: f.newID(), ChannelID: orNil(sent.ChannelID), Sender: beepy.Sender{Type: "api_key", Name: "Test key"},
		Title: sent.Title, Text: orNil(sent.Text), Priority: cmp.Or(sent.Priority, beepy.PriorityNormal), URL: orNil(sent.URL),
		Links: linksOf(sent.Links), Event: orNil(sent.Event), Tags: orEmpty(sent.Tags), Tone: cmp.Or(sent.Tone, beepy.ToneNeutral),
		CollapseKey: orNil(sent.CollapseKey), Revision: 1, Status: beepy.PostStatusOpen,
		ExpiresAt: expiresAt, CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	f.posts[post.ID] = post
	return answer{http.StatusCreated, struct {
		*beepy.Post
		Outcome     string             `json:"outcome"`
		IgnoredTags []beepy.IgnoredTag `json:"ignored_tags"`
	}{post, "created", []beepy.IgnoredTag{}}}
}

func (f *Fake) resolvePost(id string) answer {
	post := f.posts[id]
	if post == nil {
		post = &beepy.Post{ID: id} // of the user's own data
	}
	post.Status, post.ResolvedAt = beepy.PostStatusResolved, beepy.Ptr(createdAt)
	return answer{http.StatusOK, post}
}

func (f *Fake) createAsk(sent beepy.AskCreate) answer {
	made := &ask{line: f.takeLine(), Ask: beepy.Ask{
		ID: f.newID(), PostID: f.newPostID(), ChannelID: orNil(sent.ChannelID), Kind: sent.Kind, Title: sent.Title, Text: orNil(sent.Text),
		Details: detailsOf(sent.Details), Questions: sent.Questions, Ref: orNil(sent.Ref), Metadata: sent.Metadata, Tags: orEmpty(sent.Tags),
		Tone: cmp.Or(sent.Tone, beepy.ToneNeutral), CallbackEndpointID: orNil(sent.CallbackEndpointID),
		Status: beepy.AskStatusPending, ExpiresAt: expiresAt, CreatedAt: createdAt,
	}}
	f.asks[made.ID] = made
	return answer{http.StatusCreated, made.Ask}
}

func (f *Fake) cancelAsk(id string) answer {
	known := f.asks[id]
	if known == nil {
		known = &ask{Ask: beepy.Ask{ID: id, PostID: f.newPostID()}} // of the user's own data
		f.asks[id] = known
	}
	known.isCancelled = true
	return answer{http.StatusOK, f.read(known)}
}

// takeLine takes the next ask line of the script; nil when there is none.
func (f *Fake) takeLine() *line {
	if len(f.lines) == 0 {
		return nil
	}
	next := f.lines[0]
	f.lines = f.lines[1:]
	return &next
}

// read returns an ask as it stands after its line of the script.
func (f *Fake) read(of *ask) beepy.Ask {
	now := of.Ask
	if of.isCancelled {
		now.Status, now.CancelledAt, now.CancelledBy = beepy.AskStatusCancelled, beepy.Ptr(createdAt), beepy.Ptr("sender")
		return now
	}
	if of.line == nil {
		of.line = f.takeLine()
	}
	if of.line == nil {
		f.wrong(`Nobody was told how to answer the ask "%s". Call Approve(), Deny(), Answer(...), Expire() or NoAnswer() on the fake before your code sends the ask.`, of.Title)
		return now
	}
	now.Status = of.line.status
	switch now.Status {
	case beepy.AskStatusPending:
		now.RetryAfterS = beepy.Ptr(retryAfterS)
	case beepy.AskStatusAnswered:
		now.Answer = &beepy.AskAnswer{
			Answers: f.answersOf(of), AnsweredBy: &beepy.PersonName{FirstName: "Test", LastName: "Person"}, AnsweredAt: createdAt,
			AnsweredAs: beepy.Ptr("recipient"), Source: beepy.Ptr("app"),
		}
	}
	return now
}

// answersOf gives the answers of the script their form. They must fit the ask: all of its questions and no other.
func (f *Fake) answersOf(of *ask) map[string]beepy.AnswerValue {
	given, by := of.line.answers, of.line.name
	keys := make([]string, len(of.Questions))
	for i, question := range of.Questions {
		keys[i] = question.Key
	}
	for _, key := range slices.Sorted(maps.Keys(given)) {
		if !slices.Contains(keys, key) {
			f.wrong(`%s answers the question "%s", but the ask "%s" has: %s. Use Answer(...) with all of its questions and no other.`, by, key, of.Title, listOf(keys))
			return nil
		}
	}
	answers := map[string]beepy.AnswerValue{}
	for _, question := range of.Questions {
		value, isGiven := given[question.Key]
		options := make([]string, len(question.Options))
		for i, option := range question.Options {
			options[i] = option.Key
		}
		switch {
		case !isGiven:
			f.wrong(`%s leaves out the question "%s" of the ask "%s". Use Answer(...) with all of its questions.`, by, question.Key, of.Title)
			return nil
		case slices.Contains(options, value):
			answers[question.Key] = beepy.AnswerValue{Options: []string{value}}
		case question.AllowText:
			answers[question.Key] = beepy.AnswerValue{Text: &value}
		default:
			f.wrong(`%s picks "%s", but the question "%s" of the ask "%s" has: %s. Use Answer(...) with one of these.`, by, value, question.Key, of.Title, listOf(options))
			return nil
		}
	}
	return answers
}

func (f *Fake) startRun(sent beepy.RunStart) answer {
	run := &beepy.Run{
		ID: f.newID(), PostID: f.newPostID(), ChannelID: sent.ChannelID, RunKey: sent.RunKey, Title: sent.Title, Status: beepy.RunStatusRunning, Seq: 1,
		StepCount: orNil(sent.StepCount), StepLabel: orNil(sent.StepLabel), StartedAt: createdAt,
	}
	f.runs[run.ID], f.runKeys[run.RunKey] = run, run
	return answer{http.StatusCreated, run}
}

// runOf finds a run by its ID or its run key.
func (f *Fake) runOf(name string) *beepy.Run { return cmp.Or(f.runs[name], f.runKeys[name]) }

func (f *Fake) updateRun(name string, update beepy.RunUpdate) answer {
	if run := f.runOf(name); run != nil {
		run.Seq++
		run.StepIndex = cmp.Or(orNil(update.StepIndex), run.StepIndex)
		run.StepCount = cmp.Or(orNil(update.StepCount), run.StepCount)
		run.StepLabel = cmp.Or(orNil(update.StepLabel), run.StepLabel)
		run.Progress = cmp.Or(update.Progress, run.Progress)
		run.LastUpdateAt = beepy.Ptr(createdAt)
	}
	return answer{http.StatusAccepted, nil}
}

func (f *Fake) endRun(name string, end beepy.RunEnd) answer {
	run := f.runOf(name)
	if run == nil {
		run = &beepy.Run{ID: name, PostID: f.newPostID()} // of the user's own data
	}
	run.Seq++
	run.Status = beepy.RunStatus(cmp.Or(end.Result, beepy.RunResultSucceeded))
	run.ResultText, run.EndedAt = orNil(end.Text), beepy.Ptr(createdAt)
	return answer{http.StatusOK, run}
}

// detailsOf returns the details of an ask as they are shown; nil when none were sent.
func detailsOf(sent beepy.AskDetailsInput) *beepy.AskDetails {
	if sent == (beepy.AskDetailsInput{}) {
		return nil
	}
	return &beepy.AskDetails{
		Runs: sent.Runs, RunsKind: orNil(sent.RunsKind), About: orNil(sent.About), Where: orNil(sent.Where), Changes: orNil(sent.Changes),
		Checks: orNil(sent.Checks), Permanent: sent.Permanent, Tied: sent.Tied, HiddenParts: *cmp.Or(sent.HiddenParts, new(int)),
		Replaces: orNil(sent.Replaces),
	}
}

func linksOf(sent []beepy.PostLinkInput) []beepy.PostLink {
	links := make([]beepy.PostLink, len(sent))
	for i, link := range sent {
		links[i] = beepy.PostLink{URL: link.URL, Label: orNil(link.Label), Kind: cmp.Or(link.Kind, "link"), FileName: orNil(link.FileName)}
		if address, err := url.Parse(link.URL); err == nil {
			links[i].Host = address.Hostname()
		}
	}
	return links
}

// decoded reads the body of a request. A number stays the text it is, and a field of another type than expected, which
// only a raw request can have, is left empty.
func decoded[T any](body []byte) T {
	var value T
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	_ = decoder.Decode(&value)
	return value
}

// orNil returns nil for a value that was not sent.
func orNil[T comparable](value T) *T {
	if value == *new(T) {
		return nil
	}
	return &value
}

// orEmpty returns a list that is never null in JSON.
func orEmpty(list []string) []string { return append([]string{}, list...) }

func listOf(keys []string) string {
	if len(keys) == 0 {
		return "none"
	}
	return strings.Join(keys, ", ")
}
