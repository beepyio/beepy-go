// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	beepy "github.com/beepyio/beepy-go"
	"github.com/beepyio/beepy-go/beepytest"
)

// step is a line of a test that is played on one fake: a line of the script, a call, or a read of what was sent.
type step struct {
	Script string          `json:"script"`
	Op     string          `json:"op"`
	Read   string          `json:"read"`
	Args   json.RawMessage `json:"args"`
}

func init() { // not in the map itself, because playFake uses the other ops
	ops["testing.fake"] = func(ctx context.Context, _ *beepy.Client, a args) (any, error) { return playFake(ctx, a.Steps), nil }
	ops["testing.signed_event"] = func(_ context.Context, _ *beepy.Client, a args) (any, error) { return signedEvent(a) }
}

// notes is the test that the fake belongs to. It keeps what a real one would report.
type notes struct {
	testing.TB // nil: the fake must need nothing else of it
	heard      []any
}

// ended is the panic with which a test ends early.
type ended struct{}

func (n *notes) Helper()           {}
func (n *notes) Error(args ...any) { n.heard = append(n.heard, args...) }
func (n *notes) Fatal(args ...any) { n.Error(args...); panic(ended{}) }

// reported returns what the test has heard as an error: one of the SDK as it is, everything else as a mistake.
func (n *notes) reported() error {
	if len(n.heard) == 0 {
		return nil
	}
	for _, what := range n.heard {
		if err, ok := what.(error); ok {
			return err
		}
	}
	return mistake{strings.TrimSpace(fmt.Sprintln(n.heard...))}
}

// mistake is a wrong or a missing line of a test.
type mistake struct{ text string }

func (m mistake) Error() string { return m.text }

func playFake(ctx context.Context, steps []step) []object {
	t := &notes{}
	fake := beepytest.New(t)
	outcomes := make([]object, 0, len(steps))
	for _, s := range steps {
		t.heard = nil
		result, err := playStep(ctx, fake, s, outcomes)
		if told := t.reported(); told != nil {
			err = told // whatever the call returned
		}
		outcomes = append(outcomes, outcomeOf(result, err))
	}
	return outcomes
}

func playStep(ctx context.Context, fake *beepytest.Fake, s step, before []object) (result any, err error) {
	defer func() {
		if p := recover(); p != nil && p != any(ended{}) {
			result, err = nil, fault{fmt.Errorf("panic: %v", p)}
		}
	}()
	switch {
	case s.Script != "":
		return nil, script(fake, s)
	case s.Read != "":
		return sent(fake, s.Read)
	}
	op, ok := ops[s.Op]
	if !ok {
		return nil, fault{fmt.Errorf("there is no op %q", s.Op)}
	}
	data, err := withResults(s.Args, before)
	if err != nil {
		return nil, fault{err}
	}
	var a args
	if err := strictly(data, &a); err != nil {
		return nil, fault{err}
	}
	return op(ctx, fake.Client, a)
}

func script(fake *beepytest.Fake, s step) error {
	var a struct {
		Answers map[string]string `json:"answers"`
		Status  int               `json:"status"`
		Code    string            `json:"code"`
	}
	if s.Args != nil {
		if err := strictly(s.Args, &a); err != nil {
			return fault{err}
		}
	}
	switch s.Script {
	case "approve":
		fake.Approve()
	case "deny":
		fake.Deny()
	case "answer":
		fake.Answer(a.Answers)
	case "expire":
		fake.Expire()
	case "no_answer":
		fake.NoAnswer()
	case "fail":
		fake.Fail(a.Status, a.Code)
	case "no_network":
		fake.NoNetwork()
	default:
		return fault{fmt.Errorf("there is no line %q", s.Script)}
	}
	return nil
}

func sent(fake *beepytest.Fake, list string) (any, error) {
	switch list {
	case "sent":
		requests := []object{}
		for _, r := range fake.Sent() {
			request := object{"method": r.Method, "path": r.Path, "json": r.JSON, "idempotency_key": nil}
			if r.IdempotencyKey != "" {
				request["idempotency_key"] = r.IdempotencyKey
			}
			requests = append(requests, request)
		}
		return requests, nil
	case "sent_posts":
		return asSent(fake.SentPosts())
	case "sent_asks":
		return asSent(fake.SentAsks())
	default:
		return nil, fault{fmt.Errorf("there is no list %q", list)}
	}
}

// asSent writes parameters as the SDK sends them, without the fields that are not set.
func asSent[T any](list []T) (any, error) {
	bodies := make([]any, len(list))
	for i, entry := range list {
		body, err := json.Marshal(entry)
		if err == nil {
			bodies[i], err = read(body)
		}
		if err != nil {
			return nil, fault{err}
		}
	}
	return bodies, nil
}

// withResults puts what earlier lines returned in the place of each {"result_of": 2, "field": "id"}.
func withResults(data json.RawMessage, before []object) (json.RawMessage, error) {
	if data == nil {
		return json.RawMessage("{}"), nil
	}
	value, err := read(data)
	if err != nil {
		return nil, err
	}
	if value, err = filled(value, before); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func filled(value any, before []object) (any, error) {
	var err error
	switch value := value.(type) {
	case []any:
		for i := range value {
			if value[i], err = filled(value[i], before); err != nil {
				return nil, err
			}
		}
	case object:
		if line, ok := value["result_of"].(json.Number); ok {
			field, _ := value["field"].(string)
			return resultOf(line, field, before)
		}
		for name := range value {
			if value[name], err = filled(value[name], before); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

func resultOf(line json.Number, field string, before []object) (any, error) {
	missing := fmt.Errorf("line %s returned no %q", line, field)
	n, err := line.Int64()
	if err != nil || n < 1 || n > int64(len(before)) {
		return nil, missing
	}
	written, err := json.Marshal(before[n-1]["result"])
	if err != nil {
		return nil, err
	}
	value, err := read(written)
	if err != nil {
		return nil, err
	}
	if field != "" {
		for name := range strings.SplitSeq(field, ".") {
			fields, _ := value.(object)
			value = fields[name]
		}
	}
	if value == nil {
		return nil, missing
	}
	return value, nil
}

func read(data []byte) (value any, err error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err = decoder.Decode(&value)
	return value, err
}

func signedEvent(a args) (result any, err error) {
	t := &notes{}
	defer func() {
		if p := recover(); p != nil {
			if p != any(ended{}) {
				panic(p)
			}
			result, err = nil, t.reported()
		}
	}()
	payload, headers := beepytest.SignedEvent(t, a.Secret, a.Type, a.Data)
	return object{"payload": string(payload), "headers": written(reflect.ValueOf(headers))}, nil
}

// isMistake tells errorObject what it cannot see from the errors of the SDK.
func isMistake(err error) bool {
	_, ok := errors.AsType[mistake](err)
	return ok
}
