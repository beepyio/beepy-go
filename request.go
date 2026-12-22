// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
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
}

// answer is a whole HTTP answer; of a redirect, only the status.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a *answer) isReplayed() bool { return a.header.Get("Idempotent-Replayed") == "true" }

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
	if len(got.body) > 0 && json.Unmarshal(got.body, &response.JSON) != nil {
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
	for try := 1; ; try++ {
		got, err := c.exchange(ctx, what, body)
		if err == nil {
			return got, try, nil
		}
		wait, again := waitBefore(try+1, err)
		if !again || what.once || try >= c.maxTries {
			return nil, try, err
		}
		if c.onRetry != nil {
			c.onRetry(err, wait, try+1)
		}
		if err := c.hooks.Sleep(ctx, wait); err != nil {
			return nil, try, err
		}
	}
}

// exchange sends one request and reads its answer, all within the time limit.
func (c *core) exchange(ctx context.Context, what call, body []byte) (*answer, error) {
	limited, cancel := context.WithTimeout(ctx, cmp.Or(what.timeout, c.timeout))
	defer cancel()
	request, err := c.newRequest(limited, what, body)
	if err != nil {
		return nil, err
	}
	got, err := c.roundTrip(request)
	switch {
	case err == nil && got.status/100 == 2:
		return got, nil
	case err == nil && got.status/100 == 3:
		return nil, &NetworkError{URL: c.origin, Reason: reasonRedirect}
	case err == nil:
		return nil, newAPIError(got, problemIn(got.body))
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case limited.Err() != nil:
		return nil, &NetworkError{URL: c.origin, Reason: reasonTimeout}
	default:
		return nil, &NetworkError{URL: c.origin, Reason: reasonOf(err)}
	}
}

func (c *core) newRequest(ctx context.Context, what call, body []byte) (*http.Request, error) {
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
	return request, nil
}

// roundTrip uses the transport itself, not an http.Client: only that way no setting of a caller's client can follow a
// redirect, which would carry the key to another address, or add a cookie.
func (c *core) roundTrip(request *http.Request) (*answer, error) {
	transport := c.transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 == 3 {
		return &answer{status: response.StatusCode}, nil // final, whatever its body does
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return &answer{status: response.StatusCode, header: response.Header, body: body}, nil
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

// problemIn returns the problem in the body of an answer, or nil when it is something else. A problem has a code and a
// title; a field of another type than expected is passed over.
func problemIn(body []byte) *Problem {
	var has struct {
		Code  *string `json:"code"`
		Title *string `json:"title"`
	}
	if json.Unmarshal(body, &has) != nil || has.Code == nil || has.Title == nil {
		return nil
	}
	problem := new(Problem)
	_ = readObject(body, reflect.ValueOf(problem).Elem())
	return problem
}

var (
	errNoObject = errors.New("not a JSON object")
	errNoEntry  = errors.New("an entry of a list or a map is null")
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
			return json.Unmarshal(data, into.Addr().Interface()) // free data, where null is a value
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
	default:
		return json.Unmarshal(data, into.Addr().Interface())
	}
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
