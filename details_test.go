// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func askWithDetails() *AskCreate {
	return &AskCreate{
		Title: "x", Questions: []AskQuestion{{Key: "confirm"}},
		Details: AskDetailsInput{Runs: "./deploy.sh", Where: "api-prod", Tied: true},
	}
}

const (
	plainAsk = `{"id":"A","title":"x","status":"pending","questions":[{"key":"confirm"}]}`
	yes      = `"status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}}`
)

func wantDetailsError(t *testing.T, err error) *DetailsError {
	t.Helper()
	e, ok := err.(*DetailsError)
	if !ok || e.Code != "details_not_shown" || e.Error() != e.Code || e.Status != http.StatusCreated {
		t.Fatalf("got %T %v, want a DetailsError", err, err)
	}
	return e
}

// silentCancel makes every ask and answers no cancel.
func silentCancel(t *testing.T, opts ...ClientOption) (*Client, *atomic.Int32) {
	cancels := new(atomic.Int32)
	return clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, plainAsk)
			return
		}
		cancels.Add(1)
		<-r.Context().Done()
	}, opts...), cancels
}

func TestTheCancelOfAnAskWithOtherDetailsEndsInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("it takes 10 s of real time")
	}
	t.Parallel()
	for name, opts := range map[string][]ClientOption{
		"one try takes all of it": nil,
		"several tries do":        {WithTimeout(4 * time.Second), WithMaxTries(1)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, cancels := silentCancel(t, opts...)
			start := time.Now()
			_, err := client.Asks.Create(t.Context(), askWithDetails())
			took := time.Since(start)
			if e := wantDetailsError(t, err); e.Ask.ID != "A" || e.Ask.Status != AskStatusPending {
				t.Errorf("the error names %+v, want the ask as it was made", e.Ask)
			}
			if took < 9*time.Second || took > 11*time.Second || cancels.Load() == 0 {
				t.Errorf("it took %v with %d cancels, want 10 s in all", took, cancels.Load())
			}
		})
	}
}

func TestTheEndOfTheContextDoesNotStopTheCancel(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, plainAsk)
			return
		}
		stop()
		time.Sleep(50 * time.Millisecond)
		io.WriteString(w, `{"id":"a","title":"x","status":"cancelled"}`)
	})
	_, err := client.Asks.Create(ctx, askWithDetails())
	if e := wantDetailsError(t, err); e.Ask.Status != AskStatusCancelled {
		t.Errorf("the ask is %s, want it canceled", e.Ask.Status)
	}
}

// An idempotency key that was used before brings the old ask back, with what that one showed.
func TestTheYesToAnOldAskDoesNotCount(t *testing.T) {
	const old = `{"id":"A","title":"x",` + yes + `,"questions":[{"key":"confirm"}],"details":{"runs":"./deploy.sh ","where":"api-prod","tied":true}}`
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("%s %s: an answered ask needs no cancel", r.Method, r.URL)
		}
		w.Header().Set("Idempotent-Replayed", "true")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, old)
	})
	result, err := client.Asks.CreateAndWait(t.Context(), askWithDetails(), WithIdempotencyKey("used"))
	e := wantDetailsError(t, err)
	if result != nil || !e.Ask.Replayed || e.Ask.ApprovedFor("./deploy.sh", "api-prod") {
		t.Errorf("got %+v and %+v", result, e.Ask)
	}
}

func TestWhatCannotBeShownIsNotSent(t *testing.T) {
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	for name, details := range map[string]AskDetailsInput{
		"a command that is not UTF-8":             {Runs: "rm \xff"},
		"a place that is not UTF-8":               {Runs: "x", Where: "a\xff"},
		"a variation selector at the start":       {Runs: "x", About: "\ufe0fa"},
		"a variation selector behind another one": {Runs: "x", About: "☁\ufe0f\ufe0f"},
	} {
		t.Run(name, func(t *testing.T) {
			ask := askWithDetails()
			ask.Details = details
			if _, err := client.Asks.Create(t.Context(), ask); err == nil || !strings.HasPrefix(err.Error(), "Details.") {
				t.Errorf("got %v, want a ConfigError about the details", err)
			}
		})
	}
}

// Every character is looked at, so that no yes counts for a line that only looks the same.
func TestALineIsShownAsSentOrRefused(t *testing.T) {
	for r := rune(1); r <= 0x10FFFF; r++ {
		isSurrogate := 0xD800 <= r && r <= 0xDFFF
		if got := isShownAsSent("a" + string(r) + "b"); got == isUnseen(r) && !isSurrogate {
			t.Fatalf("U+%04X: got %v", r, got)
		}
	}
	for _, line := range []string{"", "a b", "api-prod · /srv/api", "☁\ufe0f", "☁\ufe0f x", "é", "e\u0301", "数"} {
		if !isShownAsSent(line) {
			t.Errorf("%q is refused", line)
		}
	}
	for _, line := range []string{" ", " a", "a ", "a\n", "\u200ba", "\U000E0041", "1\ufe0f"} {
		if isShownAsSent(line) {
			t.Errorf("%q is taken", line)
		}
	}
}

func TestADoubtIsNoYes(t *testing.T) {
	where := "api-prod"
	good := func() *Ask {
		return &Ask{
			Status:  AskStatusAnswered,
			Answer:  &AskAnswer{Answers: map[string]AnswerValue{"confirm": {Options: []string{"approve"}}}},
			Details: &AskDetails{Runs: "x", Where: &where},
		}
	}
	if !good().ApprovedFor("x", "api-prod") {
		t.Fatal("the yes to exactly this does not count")
	}
	noPlace := good()
	noPlace.Details.Where = nil
	emptyPlace := good()
	emptyPlace.Details.Where = new(string)
	replaced := good()
	replaced.Changed = &AskChange{}
	nothing := good()
	nothing.Details = &AskDetails{}
	for name, got := range map[string]bool{
		"no ask":                  (*Ask)(nil).ApprovedFor("x", ""),
		"no result":               (*WaitResult)(nil).ApprovedFor("x", ""),
		"a wait that ended open":  (&WaitResult{Ask: *good(), End: WaitEndOpen}).ApprovedFor("x", "api-prod"),
		"no place given":          good().ApprovedFor("x", ""),
		"a place nobody showed":   noPlace.ApprovedFor("x", "api-prod"),
		"an empty place shown":    emptyPlace.ApprovedFor("x", ""),
		"a change without fields": replaced.ApprovedFor("x", "api-prod"),
		"nothing on both sides":   nothing.ApprovedFor("", ""),
		"another option":          good().ApprovedForWith("x", "api-prod", "confirm", "deny"),
	} {
		if got {
			t.Errorf("%s counts as a yes", name)
		}
	}
}

func TestAHalfReadAskInAProblemIsNoYes(t *testing.T) {
	for _, part := range []string{
		`"details":{"runs":"x","where":7}`, `"details":{"runs":"x"},"changed":true`, `"details":{"runs":"x"},"changed":{"at":1}`, `"details":["x"]`,
	} {
		problem := problemIn([]byte(`{"code":"c","title":"C","ask":{"id":"a",` + yes + `,` + part + `}}`))
		if problem.Ask == nil || !problem.Ask.Approved() || problem.Ask.ApprovedFor("x", "") {
			t.Errorf("%s: got %+v", part, problem.Ask)
		}
	}
	problem := problemIn([]byte(`{"code":"c","title":"C","ask":{"id":"a",` + yes + `,"details":{"runs":"x"}}}`))
	if !problem.Ask.ApprovedFor("x", "") {
		t.Error("a good ask in a problem is not read")
	}
}

// Such a character reads as U+FFFD, so it could pass for one that was sent.
func TestABrokenCharacterInTheAnswerIsNotTheOneThatWasSent(t *testing.T) {
	for name, runs := range map[string]string{
		"half of a pair":         `rm \ud83d`,
		"the other half":         `rm \uDE00`,
		"two first halves":       `rm \ud83d\ud83d`,
		"a byte that is no text": "rm \xff",
	} {
		t.Run(name, func(t *testing.T) {
			canceled := false
			client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					canceled = true
					io.WriteString(w, `{"id":"A","status":"cancelled"}`)
					return
				}
				w.WriteHeader(http.StatusCreated)
				io.WriteString(w, strings.TrimSuffix(plainAsk, "}")+`,"details":{"runs":"`+runs+`"}}`)
			})
			ask := askWithDetails()
			ask.Details = AskDetailsInput{Runs: "rm " + strings.Repeat("\ufffd", strings.Count(runs, `\ud83d`)+strings.Count(runs, `\uDE00`)+strings.Count(runs, "\xff"))}
			_, err := client.Asks.Create(t.Context(), ask)
			if wantDetailsError(t, err); !canceled {
				t.Error("the ask was not canceled")
			}
		})
	}
	good := new(Ask)
	text := `{` + yes + `,"details":{"runs":"\\ud83d \ud83d\ude00 \ufffd ` + "\ufffd" + `"}}`
	if err := readObject([]byte(text), reflect.ValueOf(good).Elem()); err != nil || !good.ApprovedFor(`\ud83d 😀 `+"\ufffd \ufffd", "") {
		t.Errorf("got %+v, %v", good.Details, err)
	}
}

// Some other letters become one of an ID when their case is ignored, as the sign for Kelvin (U+212A) does.
func TestOnlyTheCaseOfAnIDMayDiffer(t *testing.T) {
	for _, line := range []struct {
		sent, shown string
		want        bool
	}{
		{"019a-k", "019A-K", true},
		{"019a-k", "019a-\u212a", false},
		{"019a-\u212a", "019a-k", false},
		{"019a-s", "019a-\u017f", false},
		{"é", "é", true},
		{"é", "É", false},
		{"019a-k", "019a-x", false},
		{"", "019a-k", false},
	} {
		shown := &AskDetails{Runs: "x", Replaces: &line.shown}
		if got := showsDetails(shown, AskDetailsInput{Runs: "x", Replaces: line.sent}); got != line.want {
			t.Errorf("%+q sent and %+q shown: got %v", line.sent, line.shown, got)
		}
	}
}
