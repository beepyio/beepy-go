// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepytest_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	beepy "github.com/beepyio/beepy-go"
	"github.com/beepyio/beepy-go/beepytest"
	"github.com/beepyio/beepy-go/internal/hooks"
)

// recorder stands in for the t of a user's test, so that a test here can look at a test that fails.
type recorder struct {
	testing.TB
	mu    sync.Mutex
	heard []string
	fatal []any
}

func (r *recorder) Error(args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.heard = append(r.heard, fmt.Sprint(args...))
}

func (r *recorder) Fatal(args ...any) {
	r.fatal = args
	panic(r) // as FailNow, it does not return
}

// next returns what the fake said since the last call.
func (r *recorder) next() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	heard := r.heard
	r.heard = nil
	return heard
}

// says fails unless the fake reported exactly one mistake that holds every text.
func (r *recorder) says(t *testing.T, during string, texts ...string) {
	t.Helper()
	heard := r.next()
	if len(heard) != 1 {
		t.Errorf("%s: %d mistakes, not one: %q", during, len(heard), heard)
		return
	}
	for _, text := range texts {
		if !strings.Contains(heard[0], text) {
			t.Errorf("%s: the mistake does not say %q: %s", during, text, heard[0])
		}
	}
}

func yesOrNo(title string) *beepy.AskCreate {
	options := []beepy.AskOption{{Key: "approve", Label: "Approve"}, {Key: "deny", Label: "Deny"}}
	return &beepy.AskCreate{Title: title, Questions: []beepy.AskQuestion{{Key: "confirm", Options: options}}}
}

func isNetworkError(err error) bool {
	_, ok := errors.AsType[*beepy.NetworkError](err)
	return ok
}

// The five things a person can do, read in each of the ways to read an ask.
func TestWhatAnAskReadsAs(t *testing.T) {
	for name, test := range map[string]struct {
		script   func(*beepytest.Fake)
		status   beepy.AskStatus
		end      beepy.WaitEnd
		approved bool
	}{
		"approve":   {(*beepytest.Fake).Approve, beepy.AskStatusAnswered, beepy.WaitEndAnswered, true},
		"deny":      {(*beepytest.Fake).Deny, beepy.AskStatusAnswered, beepy.WaitEndAnswered, false},
		"expire":    {(*beepytest.Fake).Expire, beepy.AskStatusExpired, beepy.WaitEndExpired, false},
		"no answer": {(*beepytest.Fake).NoAnswer, beepy.AskStatusPending, beepy.WaitEndOpen, false},
		"answer": {
			func(f *beepytest.Fake) { f.Answer(map[string]string{"confirm": "approve"}) },
			beepy.AskStatusAnswered, beepy.WaitEndAnswered, true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := beepytest.New(t)
			test.script(fake)
			created, err := fake.Client.Asks.Create(t.Context(), yesOrNo("Ship it?"))
			if err != nil || created.Status != beepy.AskStatusPending || created.Answer != nil || created.Approved() {
				t.Fatalf("a new ask is not pending: %+v, %v", created, err)
			}
			for _, read := range []func(context.Context, string) (*beepy.Ask, error){fake.Client.Asks.Get, fake.Client.Asks.Wait} {
				ask, err := read(t.Context(), created.ID)
				if err != nil || ask.Status != test.status || ask.Approved() != test.approved {
					t.Errorf("read: %+v, %v", ask, err)
				}
			}
			waited, err := fake.Client.Asks.WaitForAnswer(t.Context(), created.ID)
			if err != nil || waited.End != test.end || waited.Approved() != test.approved {
				t.Errorf("waited: %+v, %v", waited, err)
			}
		})
	}
}

func TestTheAnswerIsOfTheRecipient(t *testing.T) {
	fake := beepytest.New(t)
	fake.Answer(map[string]string{"ship": "go", "note": "After lunch"})
	result, err := fake.Client.Asks.CreateAndWait(t.Context(), &beepy.AskCreate{Title: "Ship it?", Questions: []beepy.AskQuestion{
		{Key: "ship", Options: []beepy.AskOption{{Key: "go", Label: "Go"}, {Key: "stop", Label: "Stop"}}},
		{Key: "note", AllowText: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	answer := result.Ask.Answer
	if !result.ApprovedWith("ship", "go") || result.Approved() || *answer.Answers["note"].Text != "After lunch" {
		t.Errorf("the answers are %+v", answer.Answers)
	}
	if *answer.AnsweredAs != "recipient" || *answer.Source != "app" || answer.AnsweredBy.FirstName != "Test" || answer.AnsweredBy.LastName != "Person" {
		t.Errorf("the answer is %+v", answer)
	}
}

// A question may have options and take a text: the key of an option chooses it, everything else is a text.
func TestAnOptionIsChosenWhereATextMayBeGiven(t *testing.T) {
	for value, isOption := range map[string]bool{"now": true, "Tomorrow": false} {
		fake := beepytest.New(t)
		fake.Answer(map[string]string{"when": value})
		result, err := fake.Client.Asks.CreateAndWait(t.Context(), &beepy.AskCreate{Title: "Ship it?", Questions: []beepy.AskQuestion{
			{Key: "when", Options: []beepy.AskOption{{Key: "now"}, {Key: "later"}}, AllowText: true},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if given := result.Ask.Answer.Answers["when"]; result.ApprovedWith("when", value) != isOption || (given.Text == nil) != isOption {
			t.Errorf("%s: %+v", value, given)
		}
	}
}

// During a failure an ask that has its line can be read, but not canceled.
func TestAFailureStopsTheWritesOfAnAsk(t *testing.T) {
	fake := beepytest.New(t)
	fake.Approve()
	fake.NoNetwork()
	ask, err := fake.Client.Asks.Create(t.Context(), yesOrNo("Ship it?"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fake.Client.Asks.Cancel(t.Context(), ask.ID); !isNetworkError(err) {
		t.Errorf("the cancel returned %v", err)
	}
	if got, err := fake.Client.Asks.Get(t.Context(), ask.ID); err != nil || !got.Approved() {
		t.Errorf("read: %+v, %v", got, err)
	}
}

// The map of an answer belongs to the user, who may change it later.
func TestTheAnswerIsKeptAsItWasGiven(t *testing.T) {
	fake := beepytest.New(t)
	answers := map[string]string{"confirm": "deny"}
	fake.Answer(answers)
	answers["confirm"] = "approve"
	result, err := fake.Client.Asks.CreateAndWait(t.Context(), yesOrNo("Ship it?"))
	if err != nil || result.Approved() {
		t.Errorf("%+v, %v", result, err)
	}
}

// Code that passes over every error still fails its test, at each later use too.
func TestAMistakeCannotBeHidden(t *testing.T) {
	r := &recorder{TB: t}
	fake := beepytest.New(r)
	result, err := fake.Client.Asks.CreateAndWait(t.Context(), yesOrNo("Ship v2.4.1?"))
	if result.Approved() || !isNetworkError(err) {
		t.Errorf("the call returned %+v, %v", result, err)
	}
	const said = `Nobody was told how to answer the ask "Ship v2.4.1?". Call Approve(), Deny(), Answer(...), Expire() or NoAnswer() on the fake before your code sends the ask.`
	r.says(t, "the ask", said)
	for name, use := range map[string]func(){
		"a post":       func() { _, err = fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"}) },
		"a read":       func() { _, err = fake.Client.Asks.Get(t.Context(), "a1") },
		"a wait":       func() { _, err = fake.Client.Asks.WaitForAnswer(t.Context(), "a1") },
		"a heartbeat":  func() { err = fake.Client.Runs.Heartbeat(t.Context(), "nightly") },
		"Sent":         func() { fake.Sent() },
		"SentPosts":    func() { fake.SentPosts() },
		"SentAsks":     func() { fake.SentAsks() },
		"another line": func() { fake.Approve() },
		"a failure":    func() { fake.Fail(503, "service_unavailable") },
		"no network":   func() { fake.NoNetwork() },
	} {
		err = &beepy.NetworkError{}
		use()
		r.says(t, name, said)
		if !isNetworkError(err) {
			t.Errorf("%s returned %v", name, err)
		}
	}
	// The lists are still there: code behind the first check may read an entry of them.
	if asks := fake.SentAsks(); len(asks) != 1 || asks[0].Title != "Ship v2.4.1?" {
		t.Errorf("the asks that were sent: %+v", asks)
	}
}

func TestMistakes(t *testing.T) {
	send := func(ask *beepy.AskCreate) func(*testing.T, *beepytest.Fake) {
		return func(t *testing.T, fake *beepytest.Fake) {
			if result, err := fake.Client.Asks.CreateAndWait(t.Context(), ask); result.Approved() || !isNetworkError(err) {
				t.Errorf("the call returned %+v, %v", result, err)
			}
		}
	}
	call := func(use func(context.Context, *beepy.Client) error) func(*testing.T, *beepytest.Fake) {
		return func(t *testing.T, fake *beepytest.Fake) {
			if err := use(t.Context(), fake.Client); !isNetworkError(err) {
				t.Errorf("the call returned %v", err)
			}
		}
	}
	line := func(use func(*beepytest.Fake)) func(*testing.T, *beepytest.Fake) {
		return func(_ *testing.T, fake *beepytest.Fake) { use(fake) }
	}
	other := &beepy.AskCreate{Title: "Ship it?", Questions: []beepy.AskQuestion{{Key: "ship", Options: []beepy.AskOption{{Key: "go"}}}}}
	noDeny := &beepy.AskCreate{Title: "Ship it?", Questions: []beepy.AskQuestion{{Key: "confirm", Options: []beepy.AskOption{{Key: "approve"}, {Key: "later"}}}}}
	for name, test := range map[string]struct {
		script  func(*beepytest.Fake)
		mistake func(*testing.T, *beepytest.Fake)
		says    []string
	}{
		"an option the question does not have": {
			func(f *beepytest.Fake) { f.Answer(map[string]string{"confirm": "yes"}) }, send(yesOrNo("Ship v2.4.1?")),
			[]string{`Answer(...) picks "yes", but the question "confirm" of the ask "Ship v2.4.1?" has: approve, deny. Use Answer(...) with one of these.`},
		},
		"a question the ask does not have": {
			func(f *beepytest.Fake) { f.Answer(map[string]string{"confirm": "approve", "ship": "go"}) }, send(yesOrNo("Ship it?")),
			[]string{"Answer(...)", `"ship"`, `"Ship it?"`, "confirm"},
		},
		"a question that is left out": {
			func(f *beepytest.Fake) { f.Answer(nil) }, send(yesOrNo("Ship it?")), []string{"Answer(...)", `"confirm"`, `"Ship it?"`},
		},
		"Approve for other questions": {
			(*beepytest.Fake).Approve, send(other), []string{"Approve()", "Answer(...)", `"confirm"`, `"Ship it?"`, "ship"},
		},
		"Deny for other options": {
			(*beepytest.Fake).Deny, send(noDeny), []string{"Deny()", "Answer(...)", `"deny"`, `"Ship it?"`, "approve, later"},
		},
		"a line after a failure": {
			func(f *beepytest.Fake) { f.Fail(503, "service_unavailable") }, line((*beepytest.Fake).Approve), []string{"Approve()", "Fail(...)"},
		},
		"a failure after a failure": {
			(*beepytest.Fake).NoNetwork, line(func(f *beepytest.Fake) { f.Fail(503, "x") }), []string{"Fail(...)", "NoNetwork()"},
		},
		"a status below 400": {nil, line(func(f *beepytest.Fake) { f.Fail(399, "x") }), []string{"Fail(399", "400 to 599"}},
		"a status above 599": {nil, line(func(f *beepytest.Fake) { f.Fail(600, "x") }), []string{"Fail(600", "400 to 599"}},
		"an empty code":      {nil, line(func(f *beepytest.Fake) { f.Fail(503, "") }), []string{"Fail(503", "code"}},
		"the channels":       {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Channels.List(ctx, nil); return err }), []string{"GET /v1/channels", "WithBaseURL"}},
		"the key":            {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Key.Get(ctx); return err }), []string{"GET /v1/key", "WithBaseURL"}},
		"the end of the key": {nil, call(func(ctx context.Context, c *beepy.Client) error { return c.Key.Revoke(ctx) }), []string{"POST /v1/key/revoke", "WithBaseURL"}},
		"a list of asks":     {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Asks.List(ctx, nil); return err }), []string{"GET /v1/asks", "WithBaseURL"}},
		"a path of its own": {nil, call(func(ctx context.Context, c *beepy.Client) error {
			_, err := c.Request(ctx, "POST", "/v1/asks/a1/remind", nil)
			return err
		}), []string{"POST /v1/asks/a1/remind", "WithBaseURL"}},
		"an ask of another test": {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Asks.Get(ctx, "a1"); return err }), []string{"GET /v1/asks/a1", "WithBaseURL"}},
		"a post of another test": {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Posts.Get(ctx, "p1"); return err }), []string{"GET /v1/posts/p1", "WithBaseURL"}},
		"a run of another test":  {nil, call(func(ctx context.Context, c *beepy.Client) error { _, err := c.Runs.Get(ctx, "nightly"); return err }), []string{"GET /v1/runs/nightly", "WithBaseURL"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := &recorder{TB: t}
			fake := beepytest.New(r)
			if test.script != nil {
				test.script(fake)
			}
			if heard := r.next(); len(heard) != 0 {
				t.Fatalf("a good line is a mistake: %q", heard)
			}
			test.mistake(t, fake)
			r.says(t, "the mistake", test.says...)
			fake.Sent()
			r.says(t, "Sent", test.says...)
		})
	}
}

// A scripted 503 is tried three times by the client, with its two waits; the call is listed once.
func TestTheTriesOfAFailure(t *testing.T) {
	for name, test := range map[string]struct {
		script func(*beepytest.Fake)
		waits  int
	}{
		"503":            {func(f *beepytest.Fake) { f.Fail(503, "service_unavailable") }, 2},
		"rate limited":   {func(f *beepytest.Fake) { f.Fail(429, "rate_limited") }, 2},
		"no network":     {(*beepytest.Fake).NoNetwork, 2},
		"limit exceeded": {func(f *beepytest.Fake) { f.Fail(429, "limit_exceeded") }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			fake := beepytest.New(t)
			var waits []time.Duration
			hooks.Install(fake.Client, hooks.Hooks{Now: time.Now, Sleep: func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return nil
			}})
			test.script(fake)
			for i, use := range []func() error{
				func() error {
					_, err := fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"}, beepy.WithIdempotencyKey("same"))
					return err
				},
				func() error {
					_, err := fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"}, beepy.WithIdempotencyKey("same"))
					return err
				},
				func() error { return fake.Client.Runs.Heartbeat(t.Context(), "nightly") },
				func() error { return fake.Client.Runs.Heartbeat(t.Context(), "nightly") },
				func() error { return fake.Client.Posts.Retract(t.Context(), "p1") },
			} {
				waits = nil
				if err := use(); err == nil {
					t.Error("the call has no error")
				}
				if len(waits) != test.waits {
					t.Errorf("call %d waited %v, not %d times", i+1, waits, test.waits)
				}
				if sent := fake.Sent(); len(sent) != i+1 {
					t.Errorf("after %d calls %d are listed", i+1, len(sent))
				}
			}
		})
	}
}

func TestAFailureHasTheStatusAndTheCode(t *testing.T) {
	for _, status := range []int{400, 401, 409, 422, 499, 500, 599} {
		fake := beepytest.New(t)
		fake.Fail(status, "made_up")
		_, err := fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"})
		e, ok := errors.AsType[*beepy.APIError](err)
		if !ok || e.Status != status || e.Code != "made_up" || e.Problem == nil || e.Problem.Status != status {
			t.Errorf("%d: %#v", status, err)
		}
	}
}

// A resolved post and an ended run read as such from then on.
func TestPostsAndRunsAreKept(t *testing.T) {
	ctx := t.Context()
	fake := beepytest.New(t)
	client := fake.Client
	created, err := client.Posts.Create(ctx, &beepy.PostCreate{
		Title: "Deployed", Text: "v2.4.1", Tags: []string{"deploy"}, Tone: beepy.ToneSuccess, Body: "log", ExpiresIn: 60,
		Links: []beepy.PostLinkInput{{URL: "https://example.com/build/1", Label: "Build"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != beepy.PostStatusOpen || created.ResolvedAt != nil || created.Replayed || len(created.Extra) != 0 {
		t.Errorf("the new post is %+v", created)
	}
	if created.Links[0].URL != "https://example.com/build/1" || created.Links[0].Host != "example.com" || *created.Links[0].Label != "Build" {
		t.Errorf("its links are %+v", created.Links)
	}
	resolved, err := client.Posts.Resolve(ctx, created.ID)
	if err != nil || resolved.Status != beepy.PostStatusResolved || resolved.ResolvedAt == nil || resolved.Title != "Deployed" {
		t.Errorf("resolved: %+v, %v", resolved, err)
	}
	if got, err := client.Posts.Get(ctx, created.ID); err != nil || !reflect.DeepEqual(got, resolved) {
		t.Errorf("read again: %+v, %v", got, err)
	}
	for result, want := range map[beepy.RunResult]beepy.RunStatus{
		"":                       beepy.RunStatusSucceeded,
		beepy.RunResultSucceeded: beepy.RunStatusSucceeded,
		beepy.RunResultFailed:    beepy.RunStatusFailed,
		beepy.RunResultCancelled: beepy.RunStatusCancelled,
	} {
		key := "backup/" + string(result) + ":1"
		run, err := client.Runs.Start(ctx, &beepy.RunStart{RunKey: key, Title: "Backup", StepCount: 3})
		if err != nil || run.Status != beepy.RunStatusRunning || run.EndedAt != nil || run.Replayed {
			t.Fatalf("started: %+v, %v", run, err)
		}
		if err := client.Runs.Update(ctx, key, &beepy.RunUpdate{StepIndex: 2, StepLabel: "Upload", Progress: beepy.Ptr(0)}); err != nil {
			t.Fatal(err)
		}
		if got, err := client.Runs.Get(ctx, run.ID); err != nil || *got.StepIndex != 2 || *got.StepCount != 3 || *got.StepLabel != "Upload" || *got.Progress != 0 {
			t.Errorf("updated: %+v, %v", got, err)
		}
		ended, err := client.Runs.End(ctx, key, &beepy.RunEnd{Result: result, Text: "Done"})
		if err != nil || ended.ID != run.ID || ended.Status != want || ended.EndedAt == nil || *ended.ResultText != "Done" {
			t.Errorf("ended: %+v, %v", ended, err)
		}
		for _, name := range []string{run.ID, key} {
			if got, err := client.Runs.Get(ctx, name); err != nil || !reflect.DeepEqual(got, ended) {
				t.Errorf("read again: %+v, %v", got, err)
			}
		}
	}
}

func TestAWriteOnAnUnknownIDIsAccepted(t *testing.T) {
	ctx := t.Context()
	fake := beepytest.New(t)
	if post, err := fake.Client.Posts.Resolve(ctx, "p1"); err != nil || post.ID != "p1" || post.Status != beepy.PostStatusResolved {
		t.Errorf("%+v, %v", post, err)
	}
	if run, err := fake.Client.Runs.End(ctx, "nightly", &beepy.RunEnd{Result: beepy.RunResultFailed}); err != nil || run.ID != "nightly" || run.Status != beepy.RunStatusFailed {
		t.Errorf("%+v, %v", run, err)
	}
	if _, err := fake.Client.Asks.Cancel(ctx, "a1"); err != nil {
		t.Error(err)
	}
	if ask, err := fake.Client.Asks.Get(ctx, "a1"); err != nil || ask.Status != beepy.AskStatusCancelled {
		t.Errorf("%+v, %v", ask, err)
	}
}

// The API never leaves the post of an ask or a run out, so code may resolve it.
func TestAnAskAndARunHaveAPost(t *testing.T) {
	ctx := t.Context()
	fake := beepytest.New(t)
	fake.Approve()
	seen := map[string]string{}
	note := func(name, postID string, err error) {
		t.Helper()
		if other, ok := seen[postID]; postID == "" || ok || err != nil {
			t.Errorf("%s: the post is %q, that of %q; %v", name, postID, other, err)
		}
		seen[postID] = name
	}
	ask, err := fake.Client.Asks.Create(ctx, yesOrNo("Ship it?"))
	note("an ask", ask.PostID, err)
	if read, err := fake.Client.Asks.Get(ctx, ask.ID); err != nil || read.PostID != ask.PostID {
		t.Errorf("the ask read again: %+v, %v", read, err)
	}
	if post, err := fake.Client.Posts.Resolve(ctx, ask.PostID); err != nil || post.ID != ask.PostID {
		t.Errorf("the post of the ask: %+v, %v", post, err)
	}
	run, err := fake.Client.Runs.Start(ctx, &beepy.RunStart{RunKey: "nightly", Title: "Backup"})
	note("a run", run.PostID, err)
	if ended, err := fake.Client.Runs.End(ctx, run.ID, &beepy.RunEnd{}); err != nil || ended.PostID != run.PostID {
		t.Errorf("the run at its end: %+v, %v", ended, err)
	}
	unknownAsk, err := fake.Client.Asks.Cancel(ctx, "a1")
	note("an ask of the user's own data", unknownAsk.PostID, err)
	unknownRun, err := fake.Client.Runs.End(ctx, "r1", &beepy.RunEnd{})
	note("a run of the user's own data", unknownRun.PostID, err)
	post, err := fake.Client.Posts.Create(ctx, &beepy.PostCreate{Title: "Deployed"})
	note("a post", post.ID, err)
	if want := "00000000-0000-7000-8000-000000000003"; post.ID != want {
		t.Errorf("the third thing that was made has the ID %q, want %q", post.ID, want)
	}
}

// What was sent comes back as the types of the SDK, and a large number unchanged.
func TestWhatWasSent(t *testing.T) {
	const large = 9007199254740993 // a float64 cannot hold it
	fake := beepytest.New(t)
	post := beepy.PostCreate{Title: "Deployed", ExpiresIn: 60, Tags: []string{"deploy"}, Priority: beepy.PriorityUrgent}
	if _, err := fake.Client.Posts.Create(t.Context(), &post, beepy.WithIdempotencyKey("deploy-1")); err != nil {
		t.Fatal(err)
	}
	ask := yesOrNo("Ship it?")
	ask.Metadata = map[string]any{"build": large}
	if _, err := fake.Client.Asks.Create(t.Context(), ask); err != nil {
		t.Fatal(err)
	}
	if err := fake.Client.Runs.Heartbeat(t.Context(), "deploy/api:1"); err != nil {
		t.Fatal(err)
	}
	if posts := fake.SentPosts(); !reflect.DeepEqual(posts, []beepy.PostCreate{post}) {
		t.Errorf("the posts are %+v", posts)
	}
	if asks := fake.SentAsks(); len(asks) != 1 || asks[0].Title != "Ship it?" || asks[0].Metadata["build"] != json.Number("9007199254740993") {
		t.Errorf("the asks are %+v", asks)
	}
	sent := fake.Sent()
	if len(sent) != 3 {
		t.Fatalf("%d requests are listed: %+v", len(sent), sent)
	}
	want := beepytest.SentRequest{Method: "POST", Path: "/v1/posts", IdempotencyKey: "deploy-1", JSON: map[string]any{
		"title": "Deployed", "expires_in": json.Number("60"), "tags": []any{"deploy"}, "priority": "urgent",
	}}
	if !reflect.DeepEqual(sent[0], want) {
		t.Errorf("the post was sent as %+v", sent[0])
	}
	want = beepytest.SentRequest{Method: "PATCH", Path: "/v1/runs/deploy%2Fapi%3A1", JSON: map[string]any{}}
	if !reflect.DeepEqual(sent[2], want) {
		t.Errorf("the heartbeat was sent as %+v", sent[2])
	}
	// The list is a copy: a change of it changes nothing in the fake.
	sent[0].Path = "/changed"
	if fake.Sent()[0].Path != "/v1/posts" {
		t.Error("a change of the list changed the fake")
	}
}

// The fake has a key and an address of its own. With these variables NewFromEnv cannot make a client.
func TestTheEnvironmentIsNotRead(t *testing.T) {
	t.Setenv("BEEPY_API_KEY", "not a\nkey")
	t.Setenv("BEEPY_API_URL", "not an address")
	if _, err := beepy.NewFromEnv(); err == nil {
		t.Fatal("the variables are good, so this test shows nothing")
	}
	fake := beepytest.New(t)
	fake.NoNetwork()
	_, err := fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"})
	if e, ok := errors.AsType[*beepy.NetworkError](err); !ok || e.URL != "https://beepy.invalid" {
		t.Errorf("%v", err)
	}
}

func TestNoRealTimePasses(t *testing.T) {
	start := time.Now()
	fake := beepytest.New(t)
	fake.NoAnswer()
	result, err := fake.Client.Asks.CreateAndWait(t.Context(), yesOrNo("Ship it?"), beepy.WithWaitTimeout(24*time.Hour))
	if err != nil || result.End != beepy.WaitEndOpen || result.Approved() {
		t.Errorf("%+v, %v", result, err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a wait of a day took %v", took)
	}
}

// However long the limit is, a wait takes a few steps. The context only ends a test that would run for hours.
func TestAVeryLongWaitTakesNoRealTime(t *testing.T) {
	for name, script := range map[string]func(*beepytest.Fake) (askID string){
		"nobody answers": func(fake *beepytest.Fake) string {
			fake.NoAnswer()
			ask, err := fake.Client.Asks.Create(t.Context(), yesOrNo("Ship it?"))
			if err != nil {
				t.Fatal(err)
			}
			return ask.ID
		},
		"nobody answers, after many reads": func(fake *beepytest.Fake) string {
			fake.NoAnswer()
			ask, err := fake.Client.Asks.Create(t.Context(), yesOrNo("Ship it?"))
			for range 100 {
				if err == nil {
					_, err = fake.Client.Asks.Wait(t.Context(), ask.ID)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			return ask.ID
		},
		"the API is down": func(fake *beepytest.Fake) string {
			fake.Fail(503, "unavailable")
			return "a1"
		},
	} {
		for _, limit := range []time.Duration{10 * time.Minute, 365 * 24 * time.Hour, math.MaxInt64} {
			t.Run(name+" "+limit.String(), func(t *testing.T) {
				fake := beepytest.New(t)
				id := script(fake)
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				result, err := fake.Client.Asks.WaitForAnswer(ctx, id, beepy.WithWaitTimeout(limit))
				if id == "a1" {
					if e, ok := errors.AsType[*beepy.APIError](err); !ok || e.Status != 503 {
						t.Errorf("got %v, want the 503", err)
					}
				} else if err != nil || result.End != beepy.WaitEndOpen || result.Ask.RetryAfterS == nil || *result.Ask.RetryAfterS != 30 {
					t.Errorf("got %+v, %v, want an open ask that says 30 s", result, err)
				}
			})
		}
	}
}

func TestAContextThatHasEndedEndsTheCall(t *testing.T) {
	fake := beepytest.New(t)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fake.Client.Posts.Create(ended, &beepy.PostCreate{Title: "Deployed"}); !errors.Is(err, context.Canceled) {
		t.Errorf("a post: %v", err)
	}
	if sent := fake.Sent(); len(sent) != 0 {
		t.Errorf("it was sent: %+v", sent)
	}

	// During a wait: a wait of the fake takes no time, so the context ends at one of its reads.
	during, cancel := context.WithCancel(t.Context())
	defer cancel()
	fake = beepytest.New(&endsAContext{TB: t, atRequest: 4, end: cancel})
	fake.NoAnswer()
	if _, err := fake.Client.Asks.CreateAndWait(during, yesOrNo("Ship it?")); !errors.Is(err, context.Canceled) {
		t.Errorf("a wait: %v", err)
	}
}

// endsAContext ends a context at one of the requests of a fake, which calls Helper at the start of each.
type endsAContext struct {
	testing.TB
	atRequest int
	end       func()
}

func (e *endsAContext) Helper() {
	if pc, _, _, ok := runtime.Caller(1); ok && strings.HasSuffix(runtime.FuncForPC(pc).Name(), ".RoundTrip") {
		if e.atRequest--; e.atRequest == 0 {
			e.end()
		}
	}
}

// One fake may be used by several goroutines: every ask gets one line, and every call is listed once.
func TestSeveralGoroutines(t *testing.T) {
	const asks, approvals = 50, 20
	fake := beepytest.New(t)
	for i := range asks {
		if i < approvals {
			fake.Approve()
		} else {
			fake.Deny()
		}
	}
	var group sync.WaitGroup
	var mu sync.Mutex
	approved, ids := 0, map[string]bool{}
	for i := range asks {
		group.Go(func() {
			result, err := fake.Client.Asks.CreateAndWait(t.Context(), yesOrNo(fmt.Sprintf("Ship v%d?", i)))
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[result.Ask.ID] = true
			if result.Approved() {
				approved++
			}
		})
	}
	group.Wait()
	if approved != approvals || len(ids) != asks || len(fake.SentAsks()) != asks {
		t.Errorf("%d approved, %d IDs, %d sent", approved, len(ids), len(fake.SentAsks()))
	}

	// One post and one run, changed and read at the same time.
	post, err := fake.Client.Posts.Create(t.Context(), &beepy.PostCreate{Title: "Deployed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fake.Client.Runs.Start(t.Context(), &beepy.RunStart{RunKey: "nightly", Title: "Backup"}); err != nil {
		t.Fatal(err)
	}
	for i := range asks {
		group.Go(func() {
			_, resolveErr := fake.Client.Posts.Resolve(t.Context(), post.ID)
			_, getErr := fake.Client.Posts.Get(t.Context(), post.ID)
			updateErr := fake.Client.Runs.Update(t.Context(), "nightly", &beepy.RunUpdate{StepIndex: i + 1})
			_, runErr := fake.Client.Runs.Get(t.Context(), "nightly")
			if err := errors.Join(resolveErr, getErr, updateErr, runErr); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()

	failing := beepytest.New(t)
	failing.Fail(503, "service_unavailable")
	for range asks {
		group.Go(func() { _ = failing.Client.Runs.Heartbeat(t.Context(), "nightly") })
	}
	group.Wait()
	if sent := failing.Sent(); len(sent) != asks {
		t.Errorf("%d calls were made, %d are listed", asks, len(sent))
	}
}

func TestSignedEvent(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("made up for this test"))
	webhook, err := beepy.NewWebhook(secret)
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"ask": map[string]any{
		"id": "a1", "status": "answered", "answer": map[string]any{"answers": map[string]any{"confirm": map[string]any{"options": []string{"approve"}}}},
	}}
	seen := map[string]bool{}
	for range 2 {
		payload, headers := beepytest.SignedEvent(t, secret, "ask.answered", data)
		event, err := webhook.Verify(payload, headers)
		if err != nil {
			t.Fatal(err)
		}
		if event.Type != "ask.answered" || !event.Ask.Approved() || seen[event.ID] {
			t.Errorf("the event is %+v", event)
		}
		if at, err := time.Parse(time.RFC3339, event.Timestamp); err != nil || time.Since(at).Abs() > time.Minute {
			t.Errorf("its time is %q", event.Timestamp)
		}
		seen[event.ID] = true
		payload[0] = '['
		if _, err := webhook.Verify(payload, headers); err == nil {
			t.Error("a changed payload is accepted")
		}
	}
}

func TestSignedEventEndsTheTestThatIsWrong(t *testing.T) {
	fatal := func(secret string, data map[string]any) (args []any, headers http.Header) {
		r := &recorder{TB: t}
		defer func() {
			if recover() != nil {
				args = r.fatal
			}
		}()
		_, headers = beepytest.SignedEvent(r, secret, "ask.answered", data)
		return nil, headers
	}
	for _, secret := range []string{"", "whsec_", "whsec_not base64"} {
		args, headers := fatal(secret, nil)
		if len(args) != 1 || headers != nil {
			t.Fatalf("%q: the test went on: %v", secret, args)
		}
		if e, ok := args[0].(*beepy.WebhookError); !ok || e.Reason != "bad_secret" {
			t.Errorf("%q: %v", secret, args[0])
		}
	}
	if args, _ := fatal("whsec_bWFkZS11cA==", map[string]any{"no JSON": func() {}}); len(args) != 1 {
		t.Error("data that is no JSON is accepted")
	}
}

// A program that uses the SDK does not carry the fake, nor the package testing.
func TestTheSDKDoesNotLoadTheFake(t *testing.T) {
	// go test keeps a result until a file that the test itself has opened changes, and go list opens them elsewhere.
	for _, pattern := range []string{"../*.go", "../internal/hooks/*.go"} {
		names, err := filepath.Glob(pattern)
		if err != nil || len(names) == 0 {
			t.Fatalf("%s: %v, %v", pattern, names, err)
		}
		for _, name := range names {
			if _, err := os.ReadFile(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := exec.Command("go", "list", "-deps", "github.com/beepyio/beepy-go").Output()
	if err != nil {
		t.Fatal(err)
	}
	packages := strings.Fields(string(list))
	if !slices.Contains(packages, "github.com/beepyio/beepy-go/internal/hooks") {
		t.Fatalf("the list is not that of the SDK: %v", packages)
	}
	for _, name := range []string{"testing", "github.com/beepyio/beepy-go/beepytest"} {
		if slices.Contains(packages, name) {
			t.Errorf("the SDK loads %s", name)
		}
	}
}

func TestAYesIsForTheDetailsThatWereSent(t *testing.T) {
	fake := beepytest.New(t)
	fake.Approve()
	fake.Approve()
	ask := yesOrNo("Deploy?")
	ask.Details = beepy.AskDetailsInput{Runs: "./deploy.sh", Where: "api-prod", HiddenParts: beepy.Ptr(1), Replaces: "AN-ID"}
	result, err := fake.Client.Asks.CreateAndWait(t.Context(), ask)
	if err != nil || !result.ApprovedFor("./deploy.sh", "api-prod") || result.ApprovedFor("./deploy.sh ", "api-prod") {
		t.Errorf("got %+v, %v", result, err)
	}
	if sent := fake.SentAsks()[0].Details; sent.Runs != "./deploy.sh" || *sent.HiddenParts != 1 {
		t.Errorf("sent %+v", sent)
	}
	result, err = fake.Client.Asks.CreateAndWait(t.Context(), yesOrNo("Deploy?"))
	if err != nil || !result.Approved() || result.Ask.Details != nil || result.ApprovedFor("./deploy.sh", "") {
		t.Errorf("without details: got %+v, %v", result, err)
	}
}
