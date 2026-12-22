// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// waitingClient is a client with a clock that only its own sleeps move. The sleeps are added to the list.
func waitingClient(t *testing.T, handler http.HandlerFunc) (*Client, *[]time.Duration) {
	client := clientOf(t, handler)
	now, slept := time.Unix(0, 0), &[]time.Duration{}
	client.core.hooks.Now = func() time.Time { return now }
	client.core.hooks.Sleep = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		*slept = append(*slept, d)
		return ctx.Err()
	}
	return client, slept
}

func TestAWaitNeverRunsPastItsLimit(t *testing.T) {
	for name, pending := range map[string]string{
		"a pause beyond the limit": `{"id":"a","status":"pending","retry_after_s":60}`,
		"a pause beyond any limit": `{"id":"a","status":"pending","retry_after_s":9223372036854775807}`,
		"a pause of 0":             `{"id":"a","status":"pending","retry_after_s":0}`,
		"a pause below 0":          `{"id":"a","status":"pending","retry_after_s":-5}`,
	} {
		t.Run(name, func(t *testing.T) {
			client, slept := waitingClient(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, pending) })
			result, err := client.Asks.WaitForAnswer(t.Context(), "a", WithWaitTimeout(2500*time.Millisecond))
			if err != nil || result.End != WaitEndOpen || result.Approved() {
				t.Fatalf("got %+v, %v, want an open end", result, err)
			}
			var all time.Duration
			for _, d := range *slept {
				all += d
			}
			if all != 2500*time.Millisecond || len(*slept) > 3 {
				t.Errorf("slept %v, want 2.5 s in at most 3 pauses", *slept)
			}
		})
	}
}

func TestAWaitCallEndsWithTheWait(t *testing.T) {
	var paths []string
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/wait") {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, `{"id":"a","status":"answered"}`)
	})
	from := time.Now()
	result, err := client.Asks.WaitForAnswer(t.Context(), "a", WithWaitTimeout(50*time.Millisecond))
	if err != nil || result.End != WaitEndAnswered {
		t.Fatalf("got %+v, %v, want the answer of the last read", result, err)
	}
	if took := time.Since(from); took > 5*time.Second || paths[len(paths)-1] != "/v1/asks/a" {
		t.Errorf("took %v with %q", took, paths)
	}
}

// The time limit of the client is for its other calls: the API holds a wait call longer.
func TestAWaitCallHasItsOwnLimit(t *testing.T) {
	var limits []time.Duration
	transport := transportFunc(func(r *http.Request) (*http.Response, error) {
		end, _ := r.Context().Deadline()
		limits = append(limits, time.Until(end).Round(time.Second))
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"status":"answered"}`))}, nil
	})
	client, err := New(testKey, WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, err := range []error{
		second(client.Asks.Wait(ctx, "a")),
		second(client.Asks.WaitForAnswer(ctx, "a")),
		second(client.Asks.WaitForAnswer(ctx, "a", WithWaitTimeout(20*time.Second))),
		second(client.Asks.Get(ctx, "a")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []time.Duration{35 * time.Second, 35 * time.Second, 20 * time.Second, 15 * time.Second} {
		if limits[i] != want {
			t.Errorf("call %d: the limit is %v, want %v", i+1, limits[i], want)
		}
	}
}

func TestARedirectEndsAWait(t *testing.T) {
	client, slept := waitingClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusFound) })
	_, err := client.Asks.WaitForAnswer(t.Context(), "a")
	wantNetworkError(t, err, "redirect")
	if len(*slept) > 0 {
		t.Errorf("slept %v", *slept)
	}
}

func TestTheEndOfTheContextStopsAWait(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"during a pause": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"status":"pending","retry_after_s":60}`)
		},
		"during a call":    func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"while it is busy": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(answer)
			defer server.Close()
			client, err := New(testKey, WithBaseURL(server.URL)) // with the real sleep
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			from := time.Now()
			if _, err := client.Asks.WaitForAnswer(ctx, "a"); err != context.DeadlineExceeded || time.Since(from) > 4*time.Second {
				t.Errorf("got %v after %v, want context.DeadlineExceeded at once", err, time.Since(from))
			}
		})
	}
}

func TestCreateAndWaitMakesOneAsk(t *testing.T) {
	var created int
	client, _ := waitingClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			created++
			w.Header().Set("Idempotent-Replayed", "true")
			io.WriteString(w, `{"id":"a","status":"pending"}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"code":"forbidden","title":"No."}`)
	})
	result, err := client.Asks.CreateAndWait(t.Context(), &AskCreate{Title: "x"})
	if err == nil || err.Error() != "forbidden" || result != nil || created != 1 {
		t.Errorf("got %v, %v after %d asks, want the error of the wait after 1", result, err, created)
	}
}

func TestNoAskIsNoApproval(t *testing.T) {
	var ask *Ask
	var result *WaitResult
	if ask.Approved() || result.Approved() || new(Ask).ApprovedWith("", "") || new(WaitResult).ApprovedWith("", "") {
		t.Error("something empty was approved")
	}
	blank := Ask{Status: AskStatusAnswered, Answer: &AskAnswer{Answers: map[string]AnswerValue{"confirm": {}}}}
	if blank.Approved() || blank.ApprovedWith("other", "") {
		t.Error("an answer without an option was approved")
	}
}
