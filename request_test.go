// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clientOf makes a client of a test server. Its waits take no time.
func clientOf(t *testing.T, handler http.HandlerFunc, opts ...ClientOption) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(testKey, append([]ClientOption{WithBaseURL(server.URL)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	client.core.hooks.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return client
}

func wantNetworkError(t *testing.T, err error, reason string) {
	t.Helper()
	e, ok := errors.AsType[*NetworkError](err)
	if !ok || e.Reason != reason {
		t.Fatalf("got %T %v, want a NetworkError with the reason %q", err, err, reason)
	}
	if strings.Contains(e.URL, "/v1") || !strings.HasPrefix(e.URL, "http://127.0.0.1:") {
		t.Errorf("the URL is %q, want scheme and host only", e.URL)
	}
}

func TestNoSettingOfTheCallersClientFollowsARedirect(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	callers := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return nil },
		Jar:           jar,
		Timeout:       time.Nanosecond,
	}
	for name, location := range map[string]string{"another server": other.URL, "a broken address": "http://[broken%zz", "none": ""} {
		t.Run(name, func(t *testing.T) {
			var requests int
			client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Location", location)
				w.Header().Set("Set-Cookie", "a=1")
				w.WriteHeader(http.StatusTemporaryRedirect)
			}, WithHTTPClient(callers))
			_, err := client.Posts.Get(t.Context(), "p")
			wantNetworkError(t, err, "redirect")
			if requests != 1 || elsewhere.Load() != 0 {
				t.Errorf("%d requests, %d to the other server; want 1 and 0", requests, elsewhere.Load())
			}
		})
	}
}

func TestCookiesAreNotKept(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("a cookie was sent")
		}
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
		io.WriteString(w, `{}`)
	}, WithHTTPClient(&http.Client{Jar: jar}))
	for range 2 {
		if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRedirectWithAnEndlessBodyIsStillARedirect(t *testing.T) {
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusFound)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}, WithTimeout(5*time.Second))
	_, err := client.Posts.Get(t.Context(), "p")
	wantNetworkError(t, err, "redirect")
}

// A proxy could read the key of a plain HTTP call.
func TestACallToThisMachineUsesNoProxy(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"p"}`) }))
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":"):]

	proxyURL := func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }
	callers := &http.Transport{Proxy: proxyURL}
	defer callers.CloseIdleConnections()
	platforms := http.DefaultTransport
	defer func() { http.DefaultTransport = platforms }()
	http.DefaultTransport = &http.Transport{Proxy: proxyURL} // as with HTTP_PROXY, which net/http reads only once

	for name, opts := range map[string][]ClientOption{
		"of the caller":   {WithHTTPClient(&http.Client{Transport: callers})},
		"of the platform": nil,
	} {
		for _, host := range []string{"127.0.0.1", "localhost", "LOCALHOST", "[::1]"} {
			t.Run(name+" "+host, func(t *testing.T) {
				client, err := New(testKey, append([]ClientOption{WithBaseURL("http://" + host + port), WithMaxTries(1)}, opts...)...)
				if err != nil {
					t.Fatal(err)
				}
				// Nothing listens on [::1]; there only the proxy counts.
				if _, err := client.Posts.Get(t.Context(), "p"); err != nil && host != "[::1]" {
					t.Error(err)
				}
				if proxied.Swap(0) != 0 {
					t.Error("the call went to the proxy")
				}
			})
		}
		t.Run(name+" another host", func(t *testing.T) {
			client, err := New(testKey, append([]ClientOption{WithBaseURL("https://api.example.invalid"), WithMaxTries(1)}, opts...)...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Posts.Get(t.Context(), "p"); err == nil || proxied.Swap(0) != 1 {
				t.Errorf("the call did not go to the proxy: %v", err)
			}
		})
	}
	if callers.Proxy == nil {
		t.Error("the transport of the caller was changed")
	}
}

func TestTheTimeLimitCoversTheBody(t *testing.T) {
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}, WithTimeout(50*time.Millisecond), WithMaxTries(1))
	_, err := client.Posts.Get(t.Context(), "p")
	wantNetworkError(t, err, "timeout")
}

func TestDroppedConnection(t *testing.T) {
	for name, handler := range map[string]struct {
		handle http.HandlerFunc
		reason string
	}{
		"before the answer": {func(w http.ResponseWriter, _ *http.Request) {
			panic(http.ErrAbortHandler)
		}, "EOF"},
		"inside the body": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, `{"id":`)
		}, "unexpected EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				handler.handle(w, r)
			})
			_, err := client.Posts.Get(t.Context(), "p")
			wantNetworkError(t, err, handler.reason)
			if requests.Load() != 3 {
				t.Errorf("%d requests, want 3", requests.Load())
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The usual stub of a test leaves out what net/http always sets, and http.Client takes that.
func TestATransportMayLeaveOutTheBody(t *testing.T) {
	stub := func(answer *http.Response) (*Client, *int) {
		tries := new(int)
		return clientOf(t, nil, WithHTTPClient(&http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			*tries++
			return answer, nil
		})})), tries
	}
	client, _ := stub(&http.Response{StatusCode: http.StatusNoContent})
	if err := client.Posts.Retract(t.Context(), "p"); err != nil {
		t.Errorf("a 204: %v", err)
	}
	if answer, err := client.Request(t.Context(), http.MethodGet, "/v1/key", nil); err != nil || answer.Status != http.StatusNoContent || answer.JSON != nil {
		t.Errorf("a raw 204: %+v, %v", answer, err)
	}
	client, tries := stub(&http.Response{StatusCode: http.StatusOK})
	wantAPIError(t, second(client.Posts.Get(t.Context(), "p")), "http_200")
	if *tries != 1 {
		t.Errorf("a 200 was tried %d times, want 1", *tries)
	}
	client, tries = stub(&http.Response{StatusCode: http.StatusServiceUnavailable})
	wantAPIError(t, second(client.Posts.Get(t.Context(), "p")), "http_503")
	if *tries != 3 {
		t.Errorf("a 503 was tried %d times, want 3", *tries)
	}
	client, tries = stub(nil)
	wantNetworkError(t, second(client.Posts.Get(t.Context(), "p")), "connection failed")
	if *tries != 3 {
		t.Errorf("no answer and no error was tried %d times, want 3", *tries)
	}
}

func TestReasonsHoldNoTextOfAnAnswer(t *testing.T) {
	client := clientOf(t, nil, WithMaxTries(1), WithHTTPClient(&http.Client{
		Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("malformed MIME header line: X-Secret " + testKey)
		}),
	}))
	_, err := client.Posts.Get(t.Context(), "p")
	wantNetworkError(t, err, "connection failed")
}

func TestTheEndOfTheContextStopsTheCall(t *testing.T) {
	t.Run("during a request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var requests atomic.Int32
		client := clientOf(t, func(_ http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			cancel()
			<-r.Context().Done()
		}, WithOnRetry(func(error, time.Duration, int) { t.Error("a retry was announced") }))
		_, err := client.Posts.Get(ctx, "p")
		if err != context.Canceled || requests.Load() != 1 {
			t.Errorf("got %v after %d requests, want context.Canceled after 1", err, requests.Load())
		}
	})
	t.Run("its own deadline is no time-out of the SDK", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		client := clientOf(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		if _, err := client.Posts.Get(ctx, "p"); err != context.DeadlineExceeded {
			t.Errorf("got %v, want context.DeadlineExceeded", err)
		}
	})
	t.Run("during a real wait", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client, err := New(testKey, WithBaseURL(server.URL), WithOnRetry(func(error, time.Duration, int) {
			time.AfterFunc(20*time.Millisecond, cancel)
		}))
		if err != nil {
			t.Fatal(err)
		}
		from := time.Now()
		if _, err := client.Posts.Get(ctx, "p"); err != context.Canceled || time.Since(from) > 5*time.Second {
			t.Errorf("got %v after %v, want context.Canceled at once", err, time.Since(from))
		}
	})
}

func TestOneClientServesManyGoroutines(t *testing.T) {
	var requests atomic.Int32
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1)%2 == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"id":"p"}`)
	}, WithMaxTries(50))
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if post, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"}); err != nil || post.ID != "p" {
				t.Errorf("got %v, %v", post, err)
			}
		})
	}
	group.Wait()
}

func TestWholeNumber(t *testing.T) {
	for text, want := range map[string]int{"0": 0, "007": 7, "99999999999999999999999": math.MaxInt} {
		if got, ok := wholeNumber(text); !ok || got != want {
			t.Errorf("%q: got %d, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "-1", "+1", "1.5", "1a2", " 1", "Thu, 03 Dec 2026 04:30:00 GMT"} {
		if got, ok := wholeNumber(text); ok {
			t.Errorf("%q: got %d, want no number", text, got)
		}
	}
}

func TestAnIDIsOneSegment(t *testing.T) {
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if want := "/v1/posts/a%2Fb%3Fc%3D%C3%A9%25%20-._~%3A%40/resolve"; r.RequestURI != want {
			t.Errorf("got %s, want %s", r.RequestURI, want)
		}
		io.WriteString(w, `{"id":"p"}`)
	})
	if _, err := client.Posts.Resolve(t.Context(), "a/b?c=é% -._~:@"); err != nil {
		t.Fatal(err)
	}
}

func TestAnIDIsNoStepInAPath(t *testing.T) {
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	ctx := t.Context()
	for _, id := range []string{"", ".", ".."} {
		for name, err := range map[string]error{
			"posts.get":            second(client.Posts.Get(ctx, id)),
			"posts.resolve":        second(client.Posts.Resolve(ctx, id)),
			"posts.retract":        client.Posts.Retract(ctx, id),
			"asks.get":             second(client.Asks.Get(ctx, id)),
			"asks.cancel":          second(client.Asks.Cancel(ctx, id)),
			"asks.wait":            second(client.Asks.Wait(ctx, id)),
			"asks.wait_for_answer": second(client.Asks.WaitForAnswer(ctx, id)),
			"runs.get":             second(client.Runs.Get(ctx, id)),
			"runs.update":          client.Runs.Update(ctx, id, &RunUpdate{}),
			"runs.heartbeat":       client.Runs.Heartbeat(ctx, id),
			"runs.end":             second(client.Runs.End(ctx, id, &RunEnd{Result: RunResultFailed})),
			"channels.get":         second(client.Channels.Get(ctx, id)),
		} {
			if _, ok := errors.AsType[*ConfigError](err); !ok {
				t.Errorf("%s with %q: got %v, want a ConfigError", name, id, err)
			}
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestReadObject(t *testing.T) {
	var ask Ask
	err := readObject([]byte(`{"id":"a","ID":"other","questions":[{},{"key":"k"}],"tags":[],"answer": null ,"new":{"x":1}}`), reflect.ValueOf(&ask).Elem())
	if err != nil {
		t.Fatal(err)
	}
	if ask.ID != "a" || string(ask.Extra["ID"]) != `"other"` || string(ask.Extra["new"]) != `{"x":1}` || len(ask.Extra) != 2 {
		t.Errorf("id %q, extra %v", ask.ID, ask.Extra)
	}
	if len(ask.Questions) != 2 || ask.Questions[1].Key != "k" || ask.Tags == nil || ask.Answer != nil || ask.IgnoredTags != nil {
		t.Errorf("got %+v", ask)
	}
	for _, body := range []string{``, `null`, `[]`, `"text"`, `{"id":1}`, `{} {}`} {
		if err := readObject([]byte(body), reflect.ValueOf(new(Ask)).Elem()); err == nil {
			t.Errorf("%q was read as an ask", body)
		}
	}
}

// A list or a map with an entry that is null or of another type is wrong as a whole. If the entry were dropped or read
// as empty, an answer could say something else than the person did.
func TestAWrongEntryMakesTheWholeFieldWrong(t *testing.T) {
	for _, field := range []string{
		`"answer":{"answers":{"confirm":{"options":["approve",null]}}}`,
		`"answer":{"answers":{"confirm":{"options":["approve",7]}}}`,
		`"answer":{"answers":{"confirm":{"options":["approve"]},"other":null}}`,
		`"answer":{"answers":{"confirm":{"options":["approve"]},"other":"x"}}`,
		`"answer":{"answers":[{"options":["approve"]}]}`,
		`"tags":["a",null]`,
		`"questions":[null]`,
		`"questions":["x"]`,
		`"questions":[{"key":"confirm","options":[null]}]`,
	} {
		body := `{"id":"a","status":"answered",` + field + `}`
		client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
		ask, err := client.Asks.Get(t.Context(), "a")
		if e, ok := errors.AsType[*APIError](err); !ok || e.Code != "http_200" || ask != nil {
			t.Errorf("%s: got %+v, %v, want the error http_200", field, ask, err)
		}
		event, err := readEvent("msg_1", []byte(`{"type":"ask.answered","data":{"ask":`+body+`}}`))
		if err != nil || event.Ask != nil || event.Ask.Approved() {
			t.Errorf("%s: got the event %+v, %v, want one without an ask", field, event, err)
		}
	}

	var ask Ask
	free := `{"metadata":{"a":null,"b":[null]},"answer":{"answers":{"confirm":{"options":["approve"],"new":1},"note":{"text":"x"}}},"status":"answered"}`
	if err := readObject([]byte(free), reflect.ValueOf(&ask).Elem()); err != nil || len(ask.Metadata) != 2 || !ask.Approved() || *ask.Answer.Answers["note"].Text != "x" {
		t.Errorf("got %+v, %v", ask, err)
	}

	problem := problemIn([]byte(`{"code":"x","title":"X","errors":[{"code":"c"},null],"ask":{"id":"a","tags":[1]}}`))
	if problem == nil || problem.Code != "x" || problem.Errors != nil || problem.Ask == nil || problem.Ask.ID != "a" || problem.Ask.Tags != nil {
		t.Errorf("got %+v", problem)
	}
}

func TestProblemWithAFieldOfAnotherTypeIsStillAProblem(t *testing.T) {
	problem := problemIn([]byte(`{"code":"x","title":"X","status":"409","errors":[{"field":1,"code":"c"}],"retry_after_s":-3,"scope":"global","limit":"many","ask":"gone"}`))
	if problem == nil || problem.Code != "x" || problem.Errors[0].Code != "c" || problem.Scope == nil || problem.Limit != nil || problem.Ask != nil {
		t.Fatalf("got %+v", problem)
	}
	if e := newAPIError(&answer{status: 409, header: http.Header{}}, problem); e.RetryAfterS != nil {
		t.Errorf("the wait is %d, want none", *e.RetryAfterS)
	}
}
