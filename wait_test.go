// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	var mu sync.Mutex // the handler of the wait call can still run when the last read comes in
	var paths []string
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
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
	took := time.Since(from)
	mu.Lock()
	defer mu.Unlock()
	if took > 5*time.Second || paths[len(paths)-1] != "/v1/asks/a" {
		t.Errorf("took %v with %q", took, paths)
	}
}

// The time limit of the client is for its other calls: the API holds a wait call longer.
func TestAWaitCallHasItsOwnLimit(t *testing.T) {
	var limits []time.Duration
	transport := transportFunc(func(r *http.Request) (*http.Response, error) {
		end, _ := r.Context().Deadline()
		limits = append(limits, time.Until(end).Round(time.Second))
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"a","status":"answered"}`))}, nil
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
			io.WriteString(w, `{"id":"a","status":"pending","retry_after_s":60}`)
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
			io.WriteString(w, `{"id":"a",`+fieldsOfAskX+`,"status":"pending"}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"code":"forbidden","title":"No."}`)
	})
	result, err := client.Asks.CreateAndWait(t.Context(), askX())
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

// The answer of another ask must never count for this one.
func TestAnotherAskIsNoAnswer(t *testing.T) {
	const approved = `"status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}}`
	calls := map[string]func(*Client) (*Ask, error){
		"asks.get":    func(c *Client) (*Ask, error) { return c.Asks.Get(t.Context(), "ask-a") },
		"asks.wait":   func(c *Client) (*Ask, error) { return c.Asks.Wait(t.Context(), "ask-a") },
		"asks.cancel": func(c *Client) (*Ask, error) { return c.Asks.Cancel(t.Context(), "ask-a") },
		"asks.wait_for_answer": func(c *Client) (*Ask, error) {
			result, err := c.Asks.WaitForAnswer(t.Context(), "ask-a")
			if err != nil {
				return nil, err
			}
			return &result.Ask, nil
		},
		"asks.wait_for_answer, the last read": func(c *Client) (*Ask, error) {
			result, err := c.Asks.WaitForAnswer(t.Context(), "ask-a", WithWaitTimeout(time.Nanosecond))
			if err != nil {
				return nil, err
			}
			return &result.Ask, nil
		},
		"asks.create_and_wait": func(c *Client) (*Ask, error) {
			result, err := c.Asks.CreateAndWait(t.Context(), askX())
			if err != nil {
				return nil, err
			}
			return &result.Ask, nil
		},
	}
	for name, call := range calls {
		for id, ok := range map[string]bool{
			`"id":"ask-a",`: true, `"id":"ASK-A",`: true,
			`"id":"ask-b",`: false, `"id":"ask-a ",`: false, `"id":"",`: false, `"id":null,`: false, `"ID":"ask-a",`: false, ``: false,
		} {
			t.Run(name+" "+id, func(t *testing.T) {
				var reads int
				client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost {
						io.WriteString(w, `{"id":"ask-a",`+fieldsOfAskX+`,"status":"pending"}`)
						return
					}
					if strings.HasSuffix(name, "the last read") && strings.HasSuffix(r.URL.Path, "/wait") {
						// The time limit is over at once, but this call may still get here where timers are coarse.
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					reads++
					io.WriteString(w, `{`+id+approved+`}`)
				})
				ask, err := call(client)
				if ok && (err != nil || !ask.Approved()) {
					t.Errorf("got %+v, %v, want the ask", ask, err)
				} else if !ok {
					wantAPIError(t, err, "http_200")
					if ask.Approved() {
						t.Error("another ask approves")
					}
				}
				if reads != 1 {
					t.Errorf("%d reads, want 1", reads)
				}
			})
		}
	}

	// The ask in the error of a cancel is told, not compared.
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"code":"ask_closed","title":"Closed.","ask":{"id":"ask-b"}}`)
	})
	_, err := client.Asks.Cancel(t.Context(), "ask-a")
	wantAPIError(t, err, "ask_closed")
}

func TestTheLastReadOfAWaitIsOneShortTry(t *testing.T) {
	for _, c := range []struct{ client, want time.Duration }{{15 * time.Second, 10 * time.Second}, {3 * time.Second, 3 * time.Second}} {
		var limits []time.Duration
		transport := transportFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/wait") {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			end, _ := r.Context().Deadline()
			limits = append(limits, time.Until(end).Round(time.Second))
			return nil, io.EOF
		})
		client := clientOf(t, nil, WithTimeout(c.client), WithHTTPClient(&http.Client{Transport: transport}))
		result, err := client.Asks.WaitForAnswer(t.Context(), "a", WithWaitTimeout(time.Millisecond))
		wantNetworkError(t, err, "EOF")
		if result != nil || len(limits) != 1 || limits[0] != c.want {
			t.Errorf("got %+v and reads with the limits %v, want one of %v", result, limits, c.want)
		}
	}
}

func TestAStatusNobodyKnowsIsNoAnswer(t *testing.T) {
	const answer = `"answer":{"answers":{"confirm":{"options":["approve"]}}}`
	for _, status := range []string{"superseded", "Answered", "answered ", "approved", ""} {
		body := `{"id":"a",` + fieldsOfAskX + `,"status":"` + status + `",` + answer + `}`
		client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
		for name, call := range map[string]func() (*WaitResult, error){
			"wait_for_answer": func() (*WaitResult, error) { return client.Asks.WaitForAnswer(t.Context(), "a") },
			"the last read": func() (*WaitResult, error) {
				return client.Asks.WaitForAnswer(t.Context(), "a", WithWaitTimeout(time.Nanosecond))
			},
			"create_and_wait": func() (*WaitResult, error) {
				return client.Asks.CreateAndWait(t.Context(), askX())
			},
		} {
			result, err := call()
			if err != nil || string(result.End) != status || result.Approved() || result.Ask.Approved() {
				t.Errorf("%s with %q: got %+v, %v, want this end and no approval", name, status, result, err)
			}
		}
	}
}
