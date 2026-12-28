// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"cmp"
	"crypto/rand"
	"encoding"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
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

// WithMaxTries sets how many times a call is tried in all. The default is 3; 1 means no retry. When a kept connection
// turns out to be dead, net/http itself may send the request again on a new one, with the same idempotency key; that is
// no try of its own.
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
// its own time limits. The SDK asks for packed answers and unpacks them itself, so a transport of yours that reads the
// answers, such as one that logs them, sees packed bytes.
//
// When a time limit passes, the connection may be dead without a sign. The SDK then calls CloseIdleConnections of the
// transport, when it has such a method, so that the next request opens a new one. A transport of yours that wraps
// another should pass that call on.
//
// For an API address on this machine the proxy of an [http.Transport] is not used either: the SDK then works with a
// copy of the transport, made for the first such client. A later change of the transport does not reach that copy, and
// neither does its CloseIdleConnections.
func WithHTTPClient(client *http.Client) ClientOption {
	return func(c *clientConfig) { c.httpClient = client }
}

// CallOption is an option of one call.
type CallOption func(*callConfig)

// callConfig holds the options that were given; the others are nil.
type callConfig struct {
	idempotencyKey *string
	waitTimeout    *time.Duration
}

func callConfigOf(opts []CallOption) (callConfig, error) {
	var config callConfig
	for _, opt := range opts {
		if opt == nil {
			return config, configError("an option of the call is nil")
		}
		opt(&config)
	}
	return config, nil
}

// idempotencyKey is the key a call is sent with.
type idempotencyKey struct {
	text       string
	isOfCaller bool // else the SDK made it, for this call alone
}

// WithIdempotencyKey sets the idempotency key of a call. A second call with the same key does nothing new and returns
// the answer of the first. Without this option the SDK makes a random key for each call.
//
// Take care with [AsksService.CreateAndWait]: a key that was used before returns the ask of that time with its answer,
// so an old approval counts again. Give each thing to approve a key of its own.
//
// A call that takes no idempotency key returns a [*ConfigError].
func WithIdempotencyKey(key string) CallOption {
	return func(c *callConfig) { c.idempotencyKey = &key }
}

// WithWaitTimeout sets the time limit of a whole wait for an answer, in [AsksService.WaitForAnswer] and
// [AsksService.CreateAndWait]. The default is 10 minutes. Any other call returns a [*ConfigError].
func WithWaitTimeout(limit time.Duration) CallOption {
	return func(c *callConfig) { c.waitTimeout = &limit }
}

// optionsOfWrite reads the options of a call that writes and does not wait.
func optionsOfWrite(opts []CallOption) (idempotencyKey, error) {
	config, err := callConfigOf(opts)
	if err == nil && config.waitTimeout != nil {
		err = configError("WithWaitTimeout: this call does not wait for an answer")
	}
	if err != nil {
		return idempotencyKey{}, err
	}
	return config.key()
}

// optionsOfWait reads the options of a call that only waits.
func optionsOfWait(opts []CallOption) (time.Duration, error) {
	config, err := callConfigOf(opts)
	if err == nil && config.idempotencyKey != nil {
		err = configError("WithIdempotencyKey: this call takes no idempotency key")
	}
	if err != nil {
		return 0, err
	}
	return config.limit()
}

func optionsOfWriteAndWait(opts []CallOption) (idempotencyKey, time.Duration, error) {
	config, err := callConfigOf(opts)
	if err != nil {
		return idempotencyKey{}, 0, err
	}
	key, keyErr := config.key()
	limit, limitErr := config.limit()
	return key, limit, cmp.Or(keyErr, limitErr)
}

// key returns the key of the caller, or a new random one.
func (c callConfig) key() (idempotencyKey, error) {
	if c.idempotencyKey == nil {
		return idempotencyKey{text: randomUUID()}, nil
	}
	return idempotencyKey{*c.idempotencyKey, true}, checkIdempotencyKey("WithIdempotencyKey", *c.idempotencyKey)
}

// limit returns the time limit of a whole wait.
func (c callConfig) limit() (time.Duration, error) {
	switch {
	case c.waitTimeout == nil:
		return defaultWaitTimeout, nil
	case *c.waitTimeout <= 0:
		return 0, configError("WithWaitTimeout: the time limit must be above 0")
	default:
		return *c.waitTimeout, nil
	}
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

// checkNoBytes refuses a value that encoding/json would write as base64: a list of bytes that does not say itself how
// it is written.
func checkNoBytes(name string, value any) error {
	kind := reflect.TypeOf(value)
	for kind != nil && kind.Kind() == reflect.Pointer && !writesItself(kind) {
		kind = kind.Elem()
	}
	if kind == nil || writesItself(kind) || kind.Kind() != reflect.Slice {
		return nil
	}
	if entry := kind.Elem(); entry.Kind() != reflect.Uint8 || writesItself(reflect.PointerTo(entry)) {
		return nil
	}
	return configError(name + ": bytes would be sent as base64; use string(b) for a text and json.RawMessage(b) for JSON")
}

func writesItself(kind reflect.Type) bool {
	return kind.Implements(reflect.TypeFor[json.Marshaler]()) || kind.Implements(reflect.TypeFor[encoding.TextMarshaler]())
}

// randomUUID returns a UUID of version 4.
func randomUUID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails: it ends the program instead
	b[6] = b[6]&0x0F | 0x40
	b[8] = b[8]&0x3F | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
