// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ClientOption is an option of [New] and [NewFromEnv].
type ClientOption func(*clientConfig)

type clientConfig struct {
	baseURL    string
	timeout    time.Duration
	maxTries   int
	userAgent  string
	onRetry    func(err error, wait time.Duration, nextTry int)
	httpClient *http.Client
}

// WithBaseURL sets the API address. The default is https://api.beepy.io.
func WithBaseURL(address string) ClientOption {
	return func(c *clientConfig) { c.baseURL = address }
}

// WithTimeout sets the time limit of one try of a call, from the connection to the last byte of the answer.
// The default is 15 seconds.
func WithTimeout(limit time.Duration) ClientOption {
	return func(c *clientConfig) { c.timeout = limit }
}

// WithMaxTries sets how many times a call is tried in all. The default is 3; 1 means no retry.
func WithMaxTries(tries int) ClientOption {
	return func(c *clientConfig) { c.maxTries = tries }
}

// WithUserAgent puts a product token, such as "my-app/1.2", in front of the User-Agent of the SDK.
func WithUserAgent(product string) ClientOption {
	return func(c *clientConfig) { c.userAgent = product }
}

// WithOnRetry sets a function that hears of each retry before its wait: the error of the last try, the wait, and the
// number of the next try. Calls from several goroutines may run it at the same time.
func WithOnRetry(hear func(err error, wait time.Duration, nextTry int)) ClientOption {
	return func(c *clientConfig) { c.onRetry = hear }
}

// WithHTTPClient makes the SDK send its requests through the Transport of an HTTP client of yours, for a proxy or
// certificates of your own. Nothing else of that client is used: the SDK follows no redirect, keeps no cookie and has
// its own time limits. For an API address on this machine the proxy of an [http.Transport] is not used either.
func WithHTTPClient(client *http.Client) ClientOption {
	return func(c *clientConfig) { c.httpClient = client }
}

// CallOption is an option of one call.
type CallOption func(*callConfig)

type callConfig struct {
	idempotencyKey *string
	waitTimeout    time.Duration
}

func callConfigOf(opts []CallOption) callConfig {
	config := callConfig{waitTimeout: defaultWaitTimeout}
	for _, opt := range opts {
		opt(&config)
	}
	return config
}

// WithIdempotencyKey sets the idempotency key of a call. A second call with the same key does nothing new and returns
// the answer of the first. Without this option the SDK makes a random key for each call.
//
// Take care with [AsksService.CreateAndWait]: a key that was used before returns the ask of that time with its answer,
// so an old approval counts again. Give each thing to approve a key of its own.
func WithIdempotencyKey(key string) CallOption {
	return func(c *callConfig) { c.idempotencyKey = &key }
}

// WithWaitTimeout sets the time limit of a whole wait for an answer, in [AsksService.WaitForAnswer] and
// [AsksService.CreateAndWait]. The default is 10 minutes.
func WithWaitTimeout(limit time.Duration) CallOption {
	return func(c *callConfig) { c.waitTimeout = limit }
}

// idempotencyKeyOf returns the key of the caller, or a new random one.
func idempotencyKeyOf(opts []CallOption) (string, error) {
	key := callConfigOf(opts).idempotencyKey
	if key == nil {
		return randomUUID(), nil
	}
	return *key, checkIdempotencyKey("WithIdempotencyKey", *key)
}

func checkIdempotencyKey(option, key string) error {
	switch {
	case strings.TrimSpace(key) == "":
		return configError(option + ": the idempotency key is empty")
	case !isHeaderText(key):
		return configError(option + ": the idempotency key holds a control character")
	default:
		return nil
	}
}

func waitTimeoutOf(opts []CallOption) (time.Duration, error) {
	limit := callConfigOf(opts).waitTimeout
	if limit <= 0 {
		return 0, configError("WithWaitTimeout: the time limit must be above 0")
	}
	return limit, nil
}

// randomUUID returns a UUID of version 4.
func randomUUID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails: it ends the program instead
	b[6] = b[6]&0x0F | 0x40
	b[8] = b[8]&0x3F | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
