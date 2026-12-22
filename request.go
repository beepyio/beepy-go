// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"bytes"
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
)

// call is one call of the API, whatever the number of its tries.
type call struct {
	method         string
	path           string // from /v1/, percent-encoded
	query          url.Values
	body           any    // nil: none
	idempotencyKey string // empty: none
}

// answer is a whole HTTP answer; of a redirect, only the status.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a *answer) isReplayed() bool { return a.header.Get("Idempotent-Replayed") == "true" }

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
		if !again || try >= c.maxTries {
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
	limited, cancel := context.WithTimeout(ctx, c.timeout)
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

// inPath puts an ID or a run key into a path as one segment.
func inPath(before, name, id, after string) (string, error) {
	if id == "" {
		return "", configError("the " + name + " is empty")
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

var errNoObject = errors.New("not a JSON object")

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
		into.Set(reflect.New(into.Type().Elem()))
		return readValue(data, into.Elem())
	case reflect.Struct:
		return readObject(data, into)
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		into.Set(reflect.MakeSlice(into.Type(), len(items), len(items)))
		var errs []error
		for i, item := range items {
			errs = append(errs, readValue(item, into.Index(i)))
		}
		return errors.Join(errs...)
	default:
		return json.Unmarshal(data, into.Addr().Interface())
	}
}
