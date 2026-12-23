// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "bpy_test_example_key"

func TestNewRefusesBadOptions(t *testing.T) {
	for name, opt := range map[string]ClientOption{
		"no limit":            WithTimeout(0),
		"negative limit":      WithTimeout(-time.Second),
		"line break in token": WithUserAgent("my-app\r\nX-Other: 1"),
		"token of spaces":     WithUserAgent("  "),
		"nil HTTP client":     WithHTTPClient(nil),
		"empty address":       WithBaseURL(""),
		"address, no host":    WithBaseURL("https://"),
		"address, bare query": WithBaseURL("https://api.example.invalid?"),
		"address, bare hash":  WithBaseURL("https://api.example.invalid#"),
		"other scheme":        WithBaseURL("ftp://127.0.0.1"),
		"almost localhost":    WithBaseURL("http://localhost.example.invalid"),
	} {
		t.Run(name, func(t *testing.T) {
			client, err := New(testKey, opt)
			if _, ok := errors.AsType[*ConfigError](err); !ok || client != nil {
				t.Fatalf("got %v, %v, want a ConfigError", client, err)
			}
		})
	}
}

func TestAddressErrorsDoNotQuoteTheAddress(t *testing.T) {
	for _, address := range []string{"https://me:hunter2@api.example.invalid", "https://me:hunter2@api.example.invalid:port"} {
		_, err := New(testKey, WithBaseURL(address))
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("got %v, want an error without the password", err)
		}
	}
}

func TestNewAllowsPlainHTTPOnThisMachine(t *testing.T) {
	for _, address := range []string{"http://127.0.0.1:8080", "http://localhost", "http://[::1]:8080/"} {
		if _, err := New(testKey, WithBaseURL(address)); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestNewFromEnv(t *testing.T) {
	for _, key := range []string{"", " \n"} {
		t.Setenv(envAPIKey, key)
		if _, err := NewFromEnv(); err == nil || !strings.Contains(err.Error(), envAPIKey) {
			t.Errorf("key %q: got %v, want an error that names %s", key, err, envAPIKey)
		}
	}

	t.Setenv(envAPIKey, testKey)
	t.Setenv(envBaseURL, "")
	client, err := NewFromEnv()
	if err != nil || client.core.baseURL != defaultBaseURL {
		t.Fatalf("got %v, %v, want the default address", client, err)
	}

	t.Setenv(envBaseURL, "https://env.example.invalid/")
	if client, err = NewFromEnv(); err != nil || client.core.baseURL != "https://env.example.invalid" {
		t.Fatalf("got %v, %v, want the address of the environment", client, err)
	}
	if client, err = NewFromEnv(WithBaseURL("https://option.example.invalid")); err != nil || client.core.baseURL != "https://option.example.invalid" {
		t.Fatalf("got %v, %v, want the address of the option", client, err)
	}
}

func TestNewDoesNotReadTheEnvironment(t *testing.T) {
	t.Setenv(envAPIKey, testKey)
	t.Setenv(envBaseURL, "https://env.example.invalid")
	if _, err := New(""); err == nil {
		t.Error("an empty key was accepted")
	}
	if client, err := New(testKey); err != nil || client.core.baseURL != defaultBaseURL {
		t.Errorf("got %v, %v, want the default address", client, err)
	}
}

func TestPrintedClientHoldsNoKey(t *testing.T) {
	client, err := New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, value := range []any{client, *client, client.Posts, *client.Posts, client.core, *client.core} {
			if text := fmt.Sprintf(format, value); strings.Contains(text, testKey) {
				t.Errorf("%s of %T holds the key", format, value)
			}
		}
	}
}

func TestUserAgent(t *testing.T) {
	for _, c := range []struct{ product, runtime, want string }{
		{"", "go1.27.1", "beepy-sdk-go/" + Version + " go/1.27"},
		{"", "go1.26rc1", "beepy-sdk-go/" + Version + " go/1.26"},
		{"", "devel go1.28-0a1b2c3 Tue Dec 1", "beepy-sdk-go/" + Version + " go/1.28"},
		{"", "unknown", "beepy-sdk-go/" + Version + " go/0.0"},
		{"my-app/1.2", "go1.27.1", "my-app/1.2 beepy-sdk-go/" + Version + " go/1.27"},
	} {
		if got := userAgent(c.product, c.runtime); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestIdempotencyKeyIsChecked(t *testing.T) {
	var sent int
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { sent++ })
	for _, key := range []string{"", "  ", "a\nb"} {
		_, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"}, WithIdempotencyKey(key))
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			t.Errorf("key %q: got %v, want a ConfigError", key, err)
		}
	}
	if sent != 0 {
		t.Errorf("%d requests were sent", sent)
	}
}

func TestWhatCannotBeSentIsRefused(t *testing.T) {
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	ctx, noJSON := t.Context(), func() {}
	for name, err := range map[string]error{
		"no post":                      second(client.Posts.Create(ctx, nil)),
		"a post that is no JSON":       second(client.Posts.Create(ctx, &PostCreate{Title: "x", Body: noJSON})),
		"no ask":                       second(client.Asks.Create(ctx, nil)),
		"no ask to wait for":           second(client.Asks.CreateAndWait(ctx, nil)),
		"an ask and no time":           second(client.Asks.CreateAndWait(ctx, &AskCreate{Title: "x"}, WithWaitTimeout(0))),
		"a wait and no time":           second(client.Asks.WaitForAnswer(ctx, "a", WithWaitTimeout(-1))),
		"no run":                       second(client.Runs.Start(ctx, nil)),
		"a run with an empty key":      second(client.Runs.Start(ctx, &RunStart{RunKey: "r"}, WithIdempotencyKey(""))),
		"no update":                    client.Runs.Update(ctx, "r", nil),
		"no end":                       second(client.Runs.End(ctx, "r", nil)),
		"an end with a key of spaces":  second(client.Runs.End(ctx, "r", &RunEnd{}, WithIdempotencyKey(" "))),
		"a request that is no JSON":    second(client.Request(ctx, "POST", "/v1/x", &RawRequest{JSON: noJSON})),
		"a request with a key of tabs": second(client.Request(ctx, "POST", "/v1/x", &RawRequest{IdempotencyKey: "\t"})),
		"no method":                    second(client.Request(ctx, "", "/v1/x", nil)),
		"a method of two words":        second(client.Request(ctx, "GET /", "/v1/x", nil)),
		"a method in small letters":    second(client.Request(ctx, "get", "/v1/x", nil)),
		"a method with a digit":        second(client.Request(ctx, "GET1", "/v1/x", nil)),
		"a method with a line break":   second(client.Request(ctx, "GET\n", "/v1/x", nil)),
	} {
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			t.Errorf("%s: got %v, want a ConfigError", name, err)
		}
	}
}

// The path stands right behind the API address, so one that does not start with a slash could change the host.
func TestARawPathCannotLeaveTheAPI(t *testing.T) {
	var sent []string
	transport := transportFunc(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.URL.String())
		return nil, errors.New("not sent")
	})
	client, err := New(testKey, WithHTTPClient(&http.Client{Transport: transport}), WithMaxTries(1))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"", "/", "/v1", "v1/posts", ".example.invalid/v1/", "@example.invalid/v1/", ":1/v1/", "//example.invalid/v1/",
		"https://example.invalid/v1/", "/v1/posts?limit=1", "/v1/posts#x", "/v1/a\nb",
		"/v1/.", "/v1/..", "/v1/../internal", "/v1/posts/../../x", "/v1/posts/./x", "/v1/posts/..", `/v1/posts\..\x`, `/v1/\`,
		"/v1/%2e", "/v1/%2E%2e/x", "/v1/posts/.%2e/x", "/v1/posts/%2E./x", "/v1/posts/%2e",
		"/v1/a b", "/v1/caf\u00e9", "/v1/a\x7f", "/v1/a\xff", "/v1/a%zz",
	} {
		_, err := client.Request(t.Context(), http.MethodGet, path, nil)
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			t.Errorf("%q: got %v, want a ConfigError", path, err)
		}
	}
	if len(sent) > 0 {
		t.Errorf("requests were sent to %q", sent)
	}
	for _, path := range []string{"/v1/", "/v1/...", "/v1/a..b/.c/d.", "/v1/posts/caf%C3%A9%2Fx", "/v1/a%2eb/%2e%2e%2e"} {
		sent = nil
		_, _ = client.Request(t.Context(), http.MethodGet, path, nil)
		if len(sent) != 1 || sent[0] != defaultBaseURL+path {
			t.Errorf("%q: got requests to %q, want it sent as it is", path, sent)
		}
	}
}

// A value of bytes would be sent as base64, which nobody who reads the post can use.
func TestABodyOfBytesIsRefused(t *testing.T) {
	type logBytes []byte
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); !strings.Contains(string(body), `{"a":1}`) {
			t.Errorf("the request %s was sent", body)
		}
		io.WriteString(w, `{"id":"x"}`)
	})
	text := []byte("a line of a log")
	ctx := t.Context()
	for _, body := range []any{text, &text, logBytes(text), []byte{}, []byte(nil)} {
		for name, err := range map[string]error{
			"posts.create":         second(client.Posts.Create(ctx, &PostCreate{Title: "x", Body: body})),
			"asks.create":          second(client.Asks.Create(ctx, &AskCreate{Title: "x", Body: body})),
			"asks.create_and_wait": second(client.Asks.CreateAndWait(ctx, &AskCreate{Title: "x", Body: body})),
			"runs.end":             second(client.Runs.End(ctx, "r", &RunEnd{Result: RunResultFailed, Body: body})),
			"request":              second(client.Request(ctx, http.MethodPost, "/v1/posts", &RawRequest{JSON: body})),
		} {
			if _, ok := errors.AsType[*ConfigError](err); !ok {
				t.Errorf("%s with a %T: got %v, want a ConfigError", name, body, err)
			}
		}
	}
	raw := json.RawMessage(`{"a":1}`) // bytes that say how they are written as JSON
	for _, body := range []any{raw, &raw, map[string]int{"a": 1}} {
		if _, err := client.Posts.Create(ctx, &PostCreate{Title: "x", Body: body}); err != nil {
			t.Errorf("%T: %v", body, err)
		}
		if _, err := client.Request(ctx, http.MethodPost, "/v1/posts", &RawRequest{JSON: body}); err != nil {
			t.Errorf("%T: %v", body, err)
		}
	}
}

func TestAnOptionOfAnotherCallIsRefused(t *testing.T) {
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	ctx, limit, key := t.Context(), WithWaitTimeout(time.Minute), WithIdempotencyKey("k")
	for name, err := range map[string]error{
		"posts.create with a wait":        second(client.Posts.Create(ctx, &PostCreate{Title: "x"}, limit)),
		"asks.create with a wait":         second(client.Asks.Create(ctx, &AskCreate{Title: "x"}, key, limit)),
		"runs.start with a wait":          second(client.Runs.Start(ctx, &RunStart{RunKey: "r"}, limit)),
		"runs.end with a wait":            second(client.Runs.End(ctx, "r", &RunEnd{}, limit)),
		"asks.wait_for_answer with a key": second(client.Asks.WaitForAnswer(ctx, "a", key, limit)),
	} {
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			t.Errorf("%s: got %v, want a ConfigError", name, err)
		}
	}
}

func TestANilOptionIsRefused(t *testing.T) {
	for name, make := range map[string]func() error{
		"of a client":  func() error { return second(New(testKey, nil)) },
		"of a webhook": func() error { return second(NewWebhook(testSecret, nil)) },
		"of a call": func() error {
			client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
			return second(client.Posts.Create(t.Context(), &PostCreate{Title: "x"}, nil))
		},
		"of a wait": func() error {
			client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
			return second(client.Asks.CreateAndWait(t.Context(), &AskCreate{Title: "x"}, nil))
		},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if caught := recover(); caught != nil {
					t.Errorf("it panics: %v", caught)
				}
			}()
			if _, ok := errors.AsType[*ConfigError](make()); !ok {
				t.Error("want a ConfigError")
			}
		})
	}
}

// Each transport keeps its own connections, so a new one for every client would leave them behind.
func TestClientsOfThisMachineShareTheirConnections(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"p"}`) }))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	callers := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	for name, opts := range map[string][]ClientOption{"of the platform": nil, "of the caller": {WithHTTPClient(callers)}} {
		connections.Store(0)
		for range 10 {
			client, err := New(testKey, append([]ClientOption{WithBaseURL(server.URL)}, opts...)...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
				t.Fatal(err)
			}
		}
		if connections.Load() != 1 {
			t.Errorf("the transport %s: 10 clients made %d connections, want 1", name, connections.Load())
		}
	}
}

// Two transports in turn, as in a program that reaches two workspaces in two ways.
func TestEachTransportHasOneCopyForThisMachine(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"p"}`) }))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	first, second := &http.Transport{Proxy: http.ProxyFromEnvironment}, &http.Transport{Proxy: http.ProxyFromEnvironment}
	for range 10 {
		for _, transport := range []*http.Transport{first, second} {
			client, err := New(testKey, WithBaseURL(server.URL), WithHTTPClient(&http.Client{Transport: transport}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if connections.Load() != 2 {
		t.Errorf("20 clients of 2 transports made %d connections, want 2", connections.Load())
	}
}

// A program that makes a transport for every call must not keep all of them in memory.
func TestTheCopyOfATransportGoesWithIt(t *testing.T) {
	count := func() int {
		direct.Lock()
		defer direct.Unlock()
		return len(direct.copies)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"p"}`) }))
	defer server.Close()
	before := count()
	for range 10 {
		client, err := New(testKey, WithBaseURL(server.URL), WithHTTPClient(&http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(5 * time.Second); count() > before && time.Now().Before(end); time.Sleep(time.Millisecond) {
		runtime.GC()
	}
	if left := count() - before; left > 0 {
		t.Errorf("%d copies of 10 are left", left)
	}
}

// The same program, with a garbage collection while a client is still in use: the copy must stay as long as the client,
// or the connection of its next call is never closed.
func TestAClientInUseKeepsTheCopyOfItsTransport(t *testing.T) {
	var open atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"p"}`) }))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Add(-1)
		}
	}
	server.Start()
	defer server.Close()
	for range 10 {
		client, err := New(testKey, WithBaseURL(server.URL), WithHTTPClient(&http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}))
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			runtime.GC()
			time.Sleep(time.Millisecond)
		}
		if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(5 * time.Second); open.Load() > 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		runtime.GC()
	}
	if open.Load() > 0 {
		t.Errorf("%d connections of 10 clients are left open", open.Load())
	}
}

func TestNoErrorHoldsTheKeyOrTheSecret(t *testing.T) {
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code":"invalid_api_key","title":"No."}`)
	})
	ctx := t.Context()
	for name, err := range map[string]error{
		"a bad address":          second(New(testKey, WithBaseURL("no address"))),
		"the key as the address": second(New(testKey, WithBaseURL(testKey))),
		"the key as a host":      second(New(testKey, WithBaseURL("http://"+testKey))),
		"the key as a password":  second(New(testKey, WithBaseURL("https://me:"+testKey+"@api.example.invalid"))),
		"the address as the key": second(New("https://\u00e9"+testKey, WithBaseURL(testKey))),
		"a bad time limit":       second(New(testKey, WithTimeout(-1))),
		"the key in the token":   second(New(testKey, WithUserAgent(testKey+"\n"))),
		"no HTTP client":         second(New(testKey, WithHTTPClient(nil))),
		"a key the API refuses":  second(client.Key.Get(ctx)),
		"a bad tolerance":        second(NewWebhook(testSecret, WithTolerance(-1))),
		"a secret that is none":  second(NewWebhook(testSecret + "!")),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
		for _, format := range []string{"%v", "%+v", "%#v", "%q"} {
			if text := fmt.Sprintf(format, err); strings.Contains(text, testKey) || strings.Contains(text, testSecret[6:]) {
				t.Errorf("%s: %s holds the key or the secret", name, format)
			}
		}
	}
}
