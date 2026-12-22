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

func TestCreateRefusesWhatCannotBeSent(t *testing.T) {
	client := clientOf(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	for _, post := range []*PostCreate{nil, {Title: "x", Body: func() {}}} {
		_, err := client.Posts.Create(t.Context(), post)
		if _, ok := errors.AsType[*ConfigError](err); !ok {
			t.Errorf("got %v, want a ConfigError", err)
		}
	}
}
