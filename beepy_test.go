// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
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
