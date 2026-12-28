// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

// Package beepy sends posts and asks to the Beepy mobile app and reports the progress of runs.
// It also checks the signature of the webhook events that Beepy sends; see [Webhook].
//
// Make a [Client] with [New] or [NewFromEnv] and keep it: it may be used by several goroutines at the same time and
// needs no closing. A call is tried again when another try can help, always with the same idempotency key.
//
// A failed call returns one of these errors, to be told apart with [errors.As]:
//
//   - [*APIError]: the API answered with an error. Its Code says which.
//   - [*DetailsError]: an ask does not show the Details that were sent, and was canceled.
//   - [*NetworkError]: there was no HTTP answer.
//   - [*ConfigError]: an option or an argument is wrong; nothing was sent.
//   - [*WebhookError]: the check of a webhook event failed. Only [NewWebhook] and [Webhook.Verify] return it.
//
// When the context of a call ends, the call stops at once and returns the error of the context.
//
// The SDK writes no log. [WithOnRetry] is the way to see a retry.
//
// The package beepytest has a client for the tests of your own code, with no network and no API key.
package beepy

import (
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/beepyio/beepy-go/internal/hooks"
)

const (
	defaultBaseURL  = "https://api.beepy.io"
	defaultTimeout  = 15 * time.Second
	defaultMaxTries = 3

	envAPIKey  = "BEEPY_API_KEY"
	envBaseURL = "BEEPY_API_URL"
)

// Client calls the Beepy API with one API key.
type Client struct {
	Key      *KeyService      // the API key itself
	Posts    *PostsService    // posts
	Asks     *AsksService     // asks and their answers
	Runs     *RunsService     // the progress of jobs
	Channels *ChannelsService // the channels the key can reach

	core *core
}

// core is what the services share.
type core struct {
	// authorization is a function so that no printed form of a client, however deep it looks, holds the key.
	authorization func() string
	baseURL       string // without a slash at its end
	origin        string // scheme and host of baseURL, for errors
	userAgent     string
	timeout       time.Duration
	maxTries      int
	onRetry       func(err error, wait time.Duration, nextTry int)
	transport     http.RoundTripper // nil: http.DefaultTransport
	given         http.RoundTripper // as the caller gave it; held because its copy, see withoutProxy, goes when it goes
	hooks         hooks.Hooks

	fresh  *atomic.Pointer[http.Transport]    // in place of transport since a shared connection went silent; see leave
	silent *atomic.Pointer[http.RoundTripper] // it may hold idle connections that are dead; nil: none
}

func init() {
	hooks.Install = func(target any, h hooks.Hooks) {
		switch target := target.(type) {
		case *Client:
			target.core.hooks = h
		case *Webhook:
			target.now = h.Now
		}
	}
	hooks.ReadAsk = func(data []byte) (any, error) {
		ask := new(Ask)
		return ask, readObject(data, reflect.ValueOf(ask).Elem())
	}
}

// New makes a client. It reads nothing from the environment; see [NewFromEnv].
func New(apiKey string, opts ...ClientOption) (*Client, error) {
	config := clientConfig{baseURL: defaultBaseURL, timeout: defaultTimeout, maxTries: defaultMaxTries, httpClient: &http.Client{}}
	for _, opt := range opts {
		if opt == nil {
			return nil, configError("an option of the client is nil")
		}
		opt(&config)
	}
	key, err := checkedKey(apiKey)
	if err != nil {
		return nil, err
	}
	base, err := checkedBaseURL(config.baseURL)
	if err != nil {
		return nil, err
	}
	if config.timeout <= 0 {
		return nil, configError("WithTimeout: the time limit must be above 0")
	}
	if !isHeaderText(config.userAgent) {
		return nil, configError("WithUserAgent: the product token holds a control character")
	}
	if config.userAgent != "" && strings.TrimSpace(config.userAgent) == "" {
		return nil, configError("WithUserAgent: the product token is only white space")
	}
	if config.httpClient == nil {
		return nil, configError("WithHTTPClient: the client is nil")
	}
	transport := config.httpClient.Transport
	if isThisMachine(base.Hostname()) {
		transport = withoutProxy(transport)
	}
	c := &core{
		authorization: func() string { return "Bearer " + key },
		baseURL:       base.String(),
		origin:        base.Scheme + "://" + base.Host,
		userAgent:     userAgent(config.userAgent, runtime.Version()),
		timeout:       config.timeout,
		maxTries:      max(config.maxTries, 1),
		onRetry:       config.onRetry,
		transport:     transport,
		given:         config.httpClient.Transport,
		hooks:         hooks.Real(),
		fresh:         new(atomic.Pointer[http.Transport]),
		silent:        new(atomic.Pointer[http.RoundTripper]),
	}
	return &Client{
		Key:      &KeyService{c},
		Posts:    &PostsService{c},
		Asks:     &AsksService{c},
		Runs:     &RunsService{c},
		Channels: &ChannelsService{c},
		core:     c,
	}, nil
}

// NewFromEnv makes a client with the API key in BEEPY_API_KEY and, when it is set, the API address in BEEPY_API_URL.
// An option given here wins over the environment.
func NewFromEnv(opts ...ClientOption) (*Client, error) {
	key := os.Getenv(envAPIKey)
	if strings.TrimSpace(key) == "" {
		return nil, configError("the environment variable " + envAPIKey + " is missing or empty")
	}
	if address := os.Getenv(envBaseURL); address != "" {
		opts = append([]ClientOption{WithBaseURL(address)}, opts...)
	}
	return New(key, opts...)
}

// checkedKey cuts white space at both ends. Its errors never quote the key.
func checkedKey(apiKey string) (string, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return "", configError("the API key is empty")
	}
	if !isVisibleASCII(key) {
		return "", configError("the API key holds a character that is not visible ASCII")
	}
	return key, nil
}

// checkedBaseURL cuts slashes at the end. Its errors never quote the address, which may hold a password.
func checkedBaseURL(address string) (*url.URL, error) {
	base, err := url.Parse(address)
	switch {
	case err != nil || base.Hostname() == "":
		return nil, configError("the API address is not a URL")
	case base.User != nil:
		return nil, configError("the API address must not hold a user name or a password")
	case strings.ContainsAny(address, "?#"):
		return nil, configError("the API address must not hold a query or a fragment")
	case base.Scheme != "https" && (base.Scheme != "http" || !isThisMachine(base.Hostname())):
		return nil, configError("the API address must use https; plain http is only for 127.0.0.1, localhost and [::1]")
	}
	return url.Parse(strings.TrimRight(address, "/"))
}

func isThisMachine(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// withoutProxy returns a transport that asks no proxy. A call to this machine may be plain HTTP, so a proxy could read
// the key.
func withoutProxy(transport http.RoundTripper) http.RoundTripper {
	if transport == nil {
		transport = http.DefaultTransport
	}
	platform, ok := transport.(*http.Transport)
	if !ok || platform.Proxy == nil {
		return transport
	}
	direct.Lock()
	defer direct.Unlock()
	of := weak.Make(platform)
	kept := direct.copies[of]
	if kept == nil {
		kept = platform.Clone()
		kept.Proxy = nil
		direct.copies[of] = kept
		runtime.AddCleanup(platform, dropCopy, of)
	}
	return kept
}

// direct holds the one copy that withoutProxy makes of each transport, for as long as the transport itself is in use.
// Each copy keeps connections of its own, so a program that makes a client for every call would else leave one behind
// each time.
var direct = struct {
	sync.Mutex
	copies map[weak.Pointer[http.Transport]]*http.Transport
}{copies: map[weak.Pointer[http.Transport]]*http.Transport{}}

func dropCopy(of weak.Pointer[http.Transport]) {
	direct.Lock()
	kept := direct.copies[of]
	delete(direct.copies, of)
	direct.Unlock()
	kept.CloseIdleConnections()
}

var goVersion = regexp.MustCompile(`\d+\.\d+`)

// userAgent names the SDK and the version of Go, behind the product token of the caller when there is one.
func userAgent(product, runtimeVersion string) string {
	language := goVersion.FindString(runtimeVersion)
	if language == "" {
		language = "0.0"
	}
	return strings.TrimSpace(product + " beepy-sdk-go/" + Version + " go/" + language)
}

func isVisibleASCII(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x21 || r > 0x7E })
}

// isHeaderText says whether a header can carry the text.
func isHeaderText(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r == 0x7F })
}
