// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/beepyio/beepy-go/internal/hooks"
)

// call is one call of the API, whatever the number of its tries.
type call struct {
	method         string
	path           string // from /v1/, percent-encoded
	query          url.Values
	body           any           // nil: none
	idempotencyKey string        // empty: none
	timeout        time.Duration // of one try; 0: the client's
	once           bool          // never tried again
	isOwn          bool          // of the SDK, inside a call of the caller: with the default tries, and WithOnRetry hears nothing
	status         int           // the only good one, for a call that returns nothing; 0: any 2xx
}

// largestBody is how many bytes the body of an answer may have, after unpacking.
const largestBody = 32 << 20

// answer is a whole HTTP answer. Of a redirect and a switch of the protocol it is only the status.
type answer struct {
	status       int
	header       http.Header
	body         []byte
	isUnreadable bool // the body is too large or cannot be unpacked
}

// isReplayed says whether an earlier call with the same idempotency key did the work. A key the SDK made belongs to
// this call alone, so there the header only tells of an earlier try.
func (a *answer) isReplayed(key idempotencyKey) bool {
	return key.isOfCaller && a.header.Get("Idempotent-Replayed") == "true"
}

// Request calls an operation of the API that has no method here, with the same API key, errors and retries. The path
// starts with /v1/ and is sent as it is, so put an ID into it with [net/url.PathEscape]; a query goes into the request,
// which may be nil. A GET or DELETE is tried again when another try can help, any other method only with an idempotency
// key.
func (c *Client) Request(ctx context.Context, method, path string, request *RawRequest) (*RawResponse, error) {
	if request == nil {
		request = &RawRequest{}
	}
	if method == "" || strings.Trim(method, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return nil, configError("the method must be capital letters, such as GET")
	}
	if err := checkRawPath(path); err != nil {
		return nil, err
	}
	if request.IdempotencyKey != "" {
		if err := checkIdempotencyKey("RawRequest", request.IdempotencyKey); err != nil {
			return nil, err
		}
	}
	if err := checkNoBytes("RawRequest.JSON", request.JSON); err != nil {
		return nil, err
	}
	got, _, err := c.core.send(ctx, call{
		method:         method,
		path:           path,
		query:          request.Query,
		body:           request.JSON,
		idempotencyKey: request.IdempotencyKey,
		once:           method != http.MethodGet && method != http.MethodDelete && request.IdempotencyKey == "",
	})
	if err != nil {
		return nil, err
	}
	response := &RawResponse{Status: got.status, Headers: got.header}
	if len(got.body) > 0 && (!json.Valid(got.body) || readFree(got.body, &response.JSON) != nil) {
		return nil, newAPIError(got, nil)
	}
	return response, nil
}

// send makes a call, with its retries. It also returns the number of the last try.
func (c *core) send(ctx context.Context, what call) (*answer, int, error) {
	var body []byte
	if what.body != nil {
		var err error
		if body, err = json.Marshal(what.body); err != nil {
			return nil, 0, configError("the request cannot be written as JSON: " + err.Error())
		}
	}
	maxTries, onRetry := c.maxTries, c.onRetry
	if what.isOwn {
		maxTries, onRetry = defaultMaxTries, nil
	}
	for try := 1; ; try++ {
		got, isFinal, err := c.exchange(hooks.WithTry(ctx, try), what, body)
		if err == nil {
			return got, try, nil
		}
		wait, again := waitBefore(try+1, err)
		if !again || isFinal || what.once || try >= maxTries {
			return nil, try, err
		}
		if onRetry != nil {
			onRetry(err, wait, try+1)
		}
		if err := c.hooks.Sleep(ctx, wait); err != nil {
			return nil, try, err
		}
	}
}

// exchange sends one request and reads its answer, all within the time limit. When isFinal is true, another try would
// not help, whatever the error says.
func (c *core) exchange(ctx context.Context, what call, body []byte) (got *answer, isFinal bool, err error) {
	limited, cancel := context.WithTimeout(ctx, cmp.Or(what.timeout, c.timeout))
	defer cancel()
	transport := c.roundTripper()
	var isShared atomic.Bool
	request, err := c.newRequest(withConnection(limited, &isShared), transport, what, body)
	if err != nil {
		return nil, true, err
	}
	if silent := c.silent.Swap(nil); silent != nil {
		closeIdleConnections(*silent)
	}
	got, err = roundTrip(transport, request)
	isSilent := err != nil && limited.Err() == context.DeadlineExceeded
	if isSilent && isShared.Load() {
		c.leave(transport)
	}
	if isSilent || c.hasLeft(transport) {
		c.silent.Store(&transport)
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, true, ctx.Err()
	case err != nil && limited.Err() != nil:
		return nil, false, &NetworkError{URL: c.origin, Reason: reasonTimeout}
	case err != nil:
		return nil, false, &NetworkError{URL: c.origin, Reason: reasonOf(err)}
	case got.status/100 == 3:
		return nil, true, &NetworkError{URL: c.origin, Reason: reasonRedirect}
	case got.isUnreadable:
		return nil, true, newAPIError(got, nil)
	case got.status/100 != 2:
		return nil, false, newAPIError(got, problemIn(got.body))
	case what.status != 0 && got.status != what.status:
		return nil, true, newAPIError(got, nil) // such as a page of a proxy: it does not say that the API did the work
	default:
		return got, false, nil
	}
}

func (c *core) newRequest(ctx context.Context, transport http.RoundTripper, what call, body []byte) (*http.Request, error) {
	target := c.baseURL + what.path
	if len(what.query) > 0 {
		target += "?" + what.query.Encode()
	}
	var content io.Reader
	if body != nil {
		content = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, what.method, target, content)
	if err != nil {
		return nil, configError("the method or the path of the request is not valid")
	}
	request.Header.Set("Authorization", c.authorization())
	request.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if what.idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", what.idempotencyKey)
	}
	if platform, ok := transport.(*http.Transport); what.method != http.MethodHead && !(ok && platform.DisableCompression) {
		// Asked for here and not by net/http, which would unpack the body itself: then a broken one looks like a lost
		// connection.
		request.Header.Set("Accept-Encoding", "gzip")
	}
	return request, nil
}

// withConnection notes whether the connection of a request is one of HTTP/2, which all requests share.
func withConnection(ctx context.Context, isShared *atomic.Bool) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) {
		connection, ok := got.Conn.(*tls.Conn)
		isShared.Store(ok && connection.ConnectionState().NegotiatedProtocol == "h2")
	}})
}

// closeIdleConnections ends the connections of a transport that nothing uses. One that let a time limit pass may be
// dead without a sign, as after a change of the network. This stands before the next request and not right behind the
// failed one, which the connection still counts for a moment.
func closeIdleConnections(transport http.RoundTripper) {
	if transport, ok := transport.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

// leave makes the next request open a new connection, in a copy of the transport. Over HTTP/2, net/http would send it
// on the old one for as long as any other request waits there. That one may be only slow, so what runs on it goes on.
// Of several requests that fail on one transport, only the first makes a copy.
func (c *core) leave(transport http.RoundTripper) {
	now := c.fresh.Load()
	if platform, ok := transport.(*http.Transport); ok && (now == nil || now == platform) {
		c.fresh.CompareAndSwap(now, platform.Clone())
	}
}

// hasLeft says whether later requests use another transport, so that this one only has connections to end.
func (c *core) hasLeft(transport http.RoundTripper) bool {
	platform, ok := transport.(*http.Transport)
	now := c.fresh.Load()
	return ok && now != nil && now != platform
}

func (c *core) roundTripper() http.RoundTripper {
	if fresh := c.fresh.Load(); fresh != nil {
		return fresh
	}
	if c.transport == nil {
		return http.DefaultTransport
	}
	return c.transport
}

// roundTrip uses the transport itself, not an http.Client: only that way no setting of a caller's client can follow a
// redirect, which would carry the key to another address, or add a cookie.
func roundTrip(transport http.RoundTripper, request *http.Request) (*answer, error) {
	response, err := transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	// A transport of the caller, such as the stub of a test, may return no answer and no error, or an answer without a
	// body. As with http.Client, the first is an error and the second an empty body.
	if response == nil {
		return nil, errNoAnswer
	}
	if response.Body == nil {
		response.Body = http.NoBody
	}
	defer response.Body.Close()
	if group := response.StatusCode / 100; group == 1 || group == 3 {
		// Final, whatever the body does. After a switch of the protocol it is the bare connection, and no time limit
		// ends a read from it.
		return &answer{status: response.StatusCode}, nil
	}
	got := &answer{status: response.StatusCode, header: response.Header}
	encoding := strings.ToLower(strings.Join(response.Header.Values("Content-Encoding"), ","))
	got.body, err = readBody(response.Body, encoding)
	switch {
	case err == errUnreadable:
		got.isUnreadable = true
	case err != nil:
		return nil, err
	case encoding == "gzip":
		got.header = got.header.Clone()
		got.header.Del("Content-Encoding") // both tell of the packed body
		got.header.Del("Content-Length")
	}
	return got, nil
}

var (
	errNoAnswer   = errors.New("the transport returned no answer and no error")
	errUnreadable = errors.New("the body is too large or cannot be unpacked")
)

// readBody reads and unpacks a body. The error is errUnreadable, or that of the connection.
func readBody(body io.Reader, encoding string) ([]byte, error) {
	connection := &errorKeeper{reader: body}
	packed := bufio.NewReader(connection)
	if _, err := packed.Peek(1); err == io.EOF {
		return nil, nil // nothing to unpack, whatever the encoding
	}
	var plain io.Reader = packed
	switch encoding {
	case "", "identity":
	case "gzip":
		unpacked, err := gzip.NewReader(packed)
		if err != nil {
			return nil, cmp.Or(connection.err, errUnreadable)
		}
		plain = unpacked
	default:
		return nil, errUnreadable
	}
	content, err := io.ReadAll(io.LimitReader(plain, largestBody+1))
	switch {
	case len(content) > largestBody:
		return nil, errUnreadable
	case err != nil:
		return nil, cmp.Or(connection.err, errUnreadable)
	default:
		return content, nil
	}
}

// errorKeeper remembers the error of a connection, which is else hard to tell from one of the unpacking.
type errorKeeper struct {
	reader io.Reader
	err    error // nil at the regular end
}

func (k *errorKeeper) Read(into []byte) (int, error) {
	n, err := k.reader.Read(into)
	if err != nil && err != io.EOF {
		k.err = err
	}
	return n, err
}

func newAPIError(got *answer, problem *Problem) *APIError {
	e := &APIError{Status: got.status, Code: "http_" + strconv.Itoa(got.status), Problem: problem}
	if problem != nil {
		e.Code = problem.Code
	}
	if id := got.header.Get("X-Request-Id"); id != "" {
		e.RequestID = &id
	} else if problem != nil && problem.RequestID != "" {
		e.RequestID = &problem.RequestID
	}
	if s, ok := wholeNumber(got.header.Get("Retry-After")); ok {
		e.RetryAfterS = &s
	} else if problem != nil && problem.RetryAfterS != nil && *problem.RetryAfterS >= 0 {
		e.RetryAfterS = problem.RetryAfterS
	}
	return e
}

// wholeNumber reads digits and nothing else. One too large for an int is still a number.
func wholeNumber(text string) (int, bool) {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return math.MaxInt, true
	}
	return n, true
}

// checkRawPath guards the key: the path is put right behind the API address, so one that starts otherwise could name
// another host, and one with a step in it could be read as another path on the way.
func checkRawPath(path string) error {
	switch {
	case !strings.HasPrefix(path, "/v1/"):
		return configError("the path must start with /v1/")
	case strings.ContainsAny(path, "?#"):
		return configError("the path must not hold a query or a fragment; a query goes into RawRequest")
	case strings.Contains(path, `\`) || !isVisibleASCII(path):
		return configError("the path must be percent-encoded: it holds a backslash or a character that is not visible ASCII")
	}
	for segment := range strings.SplitSeq(path, "/") {
		if isPathStep(strings.ReplaceAll(strings.ToLower(segment), "%2e", ".")) {
			return configError(`the path must not hold a segment "." or "..", also not written with %2e`)
		}
	}
	return nil
}

// isPathStep names the two segments that a server or a proxy reads as a step in a path.
func isPathStep(segment string) bool { return segment == "." || segment == ".." }

// inPath puts an ID or a run key into a path as one segment.
func inPath(before, name, id, after string) (string, error) {
	if id == "" {
		return "", configError("the " + name + " is empty")
	}
	if isPathStep(id) {
		return "", configError("the " + name + ` is "." or "..", which is a step in a path`)
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString(before)
	for i := range len(id) {
		switch c := id[i]; {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', strings.IndexByte("-._~", c) >= 0:
			b.WriteByte(c)
		default:
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		}
	}
	b.WriteString(after)
	return b.String(), nil
}

// fetch makes a call that returns an object.
func fetch[T any](ctx context.Context, c *core, what call) (*T, error) {
	got, _, err := c.send(ctx, what)
	if err != nil {
		return nil, err
	}
	return read[T](got)
}

// read reads the object of a 2xx answer. An answer that is none is an API error, and final: the API did the work.
func read[T any](got *answer) (*T, error) {
	value := new(T)
	if err := readObject(got.body, reflect.ValueOf(value).Elem()); err != nil {
		return nil, newAPIError(got, nil)
	}
	return value, nil
}

// readWritten reads the object that a call has written. One without an ID is not from the API, or not about the work.
func readWritten[T any](got *answer) (*T, error) {
	value, err := read[T](got)
	if err == nil && reflect.ValueOf(value).Elem().FieldByName("ID").String() == "" {
		return nil, newAPIError(got, nil)
	}
	return value, err
}

// readAsk reads the ask that a call is about. Another one is an error: its answer must never count for this one.
func readAsk(got *answer, askID string) (*Ask, error) {
	ask, err := read[Ask](got)
	if err == nil && !strings.EqualFold(ask.ID, askID) {
		return nil, newAPIError(got, nil)
	}
	return ask, err
}

// problemIn returns the problem in the body of an answer, or nil when it is something else. A problem has a title and a
// code that is not empty; a field of another type than expected is passed over.
func problemIn(body []byte) *Problem {
	var fields map[string]json.RawMessage
	var code, title *string
	if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields["code"], &code) != nil || json.Unmarshal(fields["title"], &title) != nil {
		return nil
	}
	if code == nil || *code == "" || title == nil {
		return nil
	}
	problem := new(Problem)
	_ = readObject(body, reflect.ValueOf(problem).Elem())
	var shown struct {
		Details *AskDetails `json:"details"`
		Changed *AskChange  `json:"changed"`
	}
	if problem.Ask != nil && readObject(fields["ask"], reflect.ValueOf(&shown).Elem()) != nil {
		problem.Ask.Details = nil // half read, they could stand for something the ask did not show
	}
	return problem
}

var (
	errNoObject = errors.New("not a JSON object")
	errNoEntry  = errors.New("an entry of a list or a map is null")
	errNotWhole = errors.New("not a whole number, or one too large")
)

// readObject fills a struct from a JSON object. Names are compared exactly. A field that is missing or null keeps its
// zero value, and a field the struct does not have goes to its Extra, when it has one. It reads all it can and returns
// the errors of the fields that have another type.
func readObject(data []byte, into reflect.Value) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errNoObject // null
	}
	var errs []error
	for i := range into.NumField() {
		name, _, _ := strings.Cut(into.Type().Field(i).Tag.Get("json"), ",")
		if value, ok := fields[name]; ok && name != "-" {
			errs = append(errs, readValue(value, into.Field(i)))
			delete(fields, name)
		}
	}
	if extra := into.FieldByName("Extra"); extra.IsValid() && len(fields) > 0 {
		extra.Set(reflect.ValueOf(fields))
	}
	return errors.Join(errs...)
}

func readValue(data json.RawMessage, into reflect.Value) error {
	if string(data) == "null" {
		return nil
	}
	switch into.Kind() {
	case reflect.Pointer:
		if into.Type() == reflect.TypeFor[*AskDetails]() && !isWellFormed(data) {
			return nil // it stays nil: a broken character would read as U+FFFD and could pass for one that was sent
		}
		value := reflect.New(into.Type().Elem())
		err := readValue(data, value.Elem())
		if err == nil || !value.Elem().IsZero() {
			into.Set(value) // else it stays nil: a value of another type is no value, not an empty one
		}
		return err
	case reflect.Struct:
		return readObject(data, into)
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		list := reflect.MakeSlice(into.Type(), len(items), len(items))
		var errs []error
		for i, item := range items {
			whole, err := readEntry(item, list.Index(i))
			if !whole {
				return err
			}
			errs = append(errs, err)
		}
		into.Set(list)
		return errors.Join(errs...)
	case reflect.Map:
		if into.Type().Elem().Kind() != reflect.Struct {
			return readFree(data, into.Addr().Interface()) // where null is a value
		}
		var items map[string]json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		entries := reflect.MakeMap(into.Type())
		var errs []error
		for key, item := range items {
			entry := reflect.New(into.Type().Elem()).Elem()
			whole, err := readEntry(item, entry)
			if !whole {
				return err
			}
			errs = append(errs, err)
			entries.SetMapIndex(reflect.ValueOf(key), entry)
		}
		into.Set(entries)
		return errors.Join(errs...)
	case reflect.Int:
		number, err := readWhole(string(data))
		into.SetInt(int64(number))
		return err
	default:
		return json.Unmarshal(data, into.Addr().Interface())
	}
}

// isWellFormed says whether every character in JSON is whole: no byte that is no UTF-8, and no half of a pair.
func isWellFormed(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	text := string(data)
	for {
		at := strings.IndexByte(text, '\\')
		if at < 0 || len(text) < at+2 {
			return true
		}
		first := escaped(text[at:])
		switch {
		case first == 0:
			text = text[at+2:]
		case !utf16.IsSurrogate(first):
			text = text[at+6:]
		case utf16.DecodeRune(first, escaped(text[at+6:])) == utf8.RuneError:
			return false
		default:
			text = text[at+12:]
		}
	}
}

// escaped reads a character that is written as \uXXXX at the start of a text; 0 when there is none.
func escaped(text string) rune {
	if len(text) < 6 || text[:2] != `\u` {
		return 0
	}
	code, err := strconv.ParseUint(text[2:6], 16, 32)
	if err != nil {
		return 0
	}
	return rune(code)
}

// readFree reads data whose form only the caller knows. A number stays the text it is, because a float64 would change
// a large one. It does not look behind the first value.
func readFree(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(into)
}

// readWhole reads a JSON value that is a whole number, however it is written: 3, 3.0 and 30e-1 are the same.
func readWhole(value string) (int, error) {
	if number, err := strconv.Atoi(value); err == nil {
		return number, nil
	}
	mantissa, power, hasPower := strings.Cut(strings.ToLower(value), "e")
	whole, part, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimRight(whole+part, "0")
	if digits == "" || digits == "-" {
		return 0, nil
	}
	exponent := 0
	if hasPower {
		var err error
		if exponent, err = strconv.Atoi(power); err != nil {
			return 0, errNotWhole
		}
	}
	zeros := len(whole) - len(digits) + exponent // that belong behind the digits
	if zeros < 0 || zeros > 20 {
		return 0, errNotWhole
	}
	number, err := strconv.Atoi(digits + strings.Repeat("0", zeros))
	if err != nil {
		return 0, errNotWhole
	}
	return number, nil
}

// readEntry reads an entry of a list or a map. When it is null or has another type, it is not whole, and then neither
// is the list: without the entry, an answer of two options could read as one of them. An object with a wrong field is
// still whole.
func readEntry(data json.RawMessage, into reflect.Value) (whole bool, err error) {
	if string(data) == "null" {
		return false, errNoEntry
	}
	err = readValue(data, into)
	return err == nil || into.Kind() == reflect.Struct && data[0] == '{', err
}
