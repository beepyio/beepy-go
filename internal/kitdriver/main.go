// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

// Command kitdriver lets the shared test kit of the Beepy SDKs call this one: a JSON object per line comes in, and one
// goes out. It judges nothing.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	beepy "github.com/beepyio/beepy-go"
	"github.com/beepyio/beepy-go/internal/hooks"
)

type object = map[string]any

// message is a line of the kit.
type message struct {
	Cmd     string `json:"cmd"`
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	KitURL  string `json:"kit_url"`
	Client  struct {
		APIKey    string   `json:"api_key"`
		TimeoutS  *float64 `json:"timeout_s"`
		MaxTries  *int     `json:"max_tries"`
		UserAgent *string  `json:"user_agent"`
	} `json:"client"`
	NowMS int64           `json:"now_ms"`
	Op    string          `json:"op"`
	Args  json.RawMessage `json:"args"`
}

// args are the arguments of every op. Body and query wait for the type the op gives them.
type args struct {
	PostID         string          `json:"post_id"`
	AskID          string          `json:"ask_id"`
	Run            string          `json:"run"`
	ChannelID      string          `json:"channel_id"`
	Body           json.RawMessage `json:"body"`
	Query          json.RawMessage `json:"query"`
	IdempotencyKey *string         `json:"idempotency_key"`
}

func (a args) options() []beepy.CallOption {
	if a.IdempotencyKey == nil {
		return nil
	}
	return []beepy.CallOption{beepy.WithIdempotencyKey(*a.IdempotencyKey)}
}

var ops = map[string]func(context.Context, *beepy.Client, args) (any, error){
	"key.get":    func(ctx context.Context, c *beepy.Client, _ args) (any, error) { return c.Key.Get(ctx) },
	"key.revoke": func(ctx context.Context, c *beepy.Client, _ args) (any, error) { return nil, c.Key.Revoke(ctx) },
	"posts.create": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Posts.Create(ctx, as[beepy.PostCreate](a.Body), a.options()...)
	},
	"posts.get": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Posts.Get(ctx, a.PostID) },
	"posts.list": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Posts.List(ctx, as[beepy.PostListParams](a.Query))
	},
	"posts.resolve": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Posts.Resolve(ctx, a.PostID) },
	"posts.retract": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return nil, c.Posts.Retract(ctx, a.PostID)
	},
	"asks.get":    func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Asks.Get(ctx, a.AskID) },
	"asks.cancel": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Asks.Cancel(ctx, a.AskID) },
	"runs.get":    func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Runs.Get(ctx, a.Run) },
	"runs.heartbeat": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return nil, c.Runs.Heartbeat(ctx, a.Run)
	},
	"channels.get": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Channels.Get(ctx, a.ChannelID)
	},
}

// fault is a fault of the driver itself, never one of the SDK.
type fault struct{ error }

func main() {
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			text, failed := json.Marshal(answerTo(line))
			if failed != nil {
				text, _ = json.Marshal(object{"ok": false, "error": driverError(failed)})
			}
			fmt.Printf("%s\n", text)
		}
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func answerTo(line []byte) object {
	var m message
	if err := strictly(line, &m); err != nil {
		return object{"ok": false, "error": driverError(err)}
	}
	if m.Cmd == "hello" {
		return object{"sdk": "go", "version": beepy.Version, "protocol": 1, "ops": slices.Sorted(maps.Keys(ops))}
	}
	retries := []object{}
	result, err := run(m, func(e error, wait time.Duration, nextTry int) {
		heard, _ := errorObject(e)
		heard["wait_s"], heard["next_try"] = wait.Seconds(), nextTry
		retries = append(retries, heard)
	})
	answer := object{"id": m.ID, "ok": err == nil, "retries": retries}
	if err != nil {
		answer["error"], answer["extra_keys"] = errorObject(err)
		return answer
	}
	answer["result"], answer["extra_keys"] = written(reflect.ValueOf(result)), extraKeys(result)
	if v := reflect.Indirect(reflect.ValueOf(result)); v.Kind() == reflect.Struct && v.FieldByName("Replayed").IsValid() {
		answer["replayed"] = v.FieldByName("Replayed").Bool()
	}
	return answer
}

// run makes a client and calls the one method the line names.
func run(m message, onRetry func(error, time.Duration, int)) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			result, err = nil, fault{fmt.Errorf("panic: %v", p)}
		}
	}()
	op, ok := ops[m.Op]
	if !ok {
		return nil, fault{fmt.Errorf("there is no op %q", m.Op)}
	}
	var a args
	if err := strictly(m.Args, &a); err != nil {
		return nil, fault{err}
	}
	options := []beepy.ClientOption{beepy.WithBaseURL(m.BaseURL), beepy.WithOnRetry(onRetry)}
	if s := m.Client.TimeoutS; s != nil {
		options = append(options, beepy.WithTimeout(time.Duration(*s*float64(time.Second))))
	}
	if n := m.Client.MaxTries; n != nil {
		options = append(options, beepy.WithMaxTries(*n))
	}
	if product := m.Client.UserAgent; product != nil {
		options = append(options, beepy.WithUserAgent(*product))
	}
	client, err := beepy.New(m.Client.APIKey, options...)
	if err != nil {
		return nil, err
	}
	hooks.Install(client, kitHooks(m))
	return op(context.Background(), client, a)
}

// kitHooks hands every sleep to the kit, which moves its clock instead of waiting.
func kitHooks(m message) hooks.Hooks {
	now := m.NowMS
	return hooks.Hooks{
		Now: func() time.Time { return time.UnixMilli(now) },
		Sleep: func(ctx context.Context, d time.Duration) error {
			body, _ := json.Marshal(object{"s": d.Seconds()})
			response, err := http.Post(m.KitURL+"/__kit/sleep", "application/json", bytes.NewReader(body))
			if err != nil {
				return fault{err}
			}
			defer response.Body.Close()
			var clock struct {
				NowMS *int64 `json:"now_ms"`
			}
			if err := json.NewDecoder(response.Body).Decode(&clock); err != nil || clock.NowMS == nil {
				return fault{fmt.Errorf("the kit did not take the sleep: status %d", response.StatusCode)}
			}
			now = *clock.NowMS
			return ctx.Err()
		},
	}
}

// strictly reads JSON and refuses a field the type does not have.
func strictly(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(into)
}

// as gives a body or a query its type; nil when it is not there. run turns its panic into a fault.
func as[T any](data json.RawMessage) *T {
	if data == nil {
		return nil
	}
	value := new(T)
	if err := strictly(data, value); err != nil {
		panic(err)
	}
	return value
}

func driverError(err error) object { return object{"type": "driver", "message": err.Error()} }

// errorObject writes an error, and the names in the Extra of its problem.
func errorObject(err error) (object, []string) {
	var api *beepy.APIError
	var network *beepy.NetworkError
	var config *beepy.ConfigError
	e := object{"message": err.Error()}
	switch {
	case errors.As(err, &api):
		e["type"], e["status"], e["code"] = "api", api.Status, api.Code
		e["problem"] = written(reflect.ValueOf(api.Problem))
		e["request_id"], e["retry_after_s"] = api.RequestID, api.RetryAfterS
		return e, extraKeys(api.Problem)
	case errors.As(err, &network):
		e["type"], e["url"], e["reason"] = "network", network.URL, network.Reason
	case errors.As(err, &config):
		e["type"] = "config"
	default:
		e["type"] = "driver"
	}
	return e, []string{}
}

func extraKeys(value any) []string {
	v := reflect.Indirect(reflect.ValueOf(value))
	if v.Kind() == reflect.Struct && v.FieldByName("Extra").IsValid() {
		return slices.AppendSeq([]string{}, maps.Keys(v.FieldByName("Extra").Interface().(map[string]json.RawMessage)))
	}
	return []string{}
}

// written turns a value of the SDK back into the API's names, from its typed fields and its Extra.
func written(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Invalid:
		return nil
	case reflect.Pointer:
		return written(v.Elem())
	case reflect.Slice:
		if v.IsNil() {
			return nil
		}
		items := make([]any, v.Len())
		for i := range items {
			items[i] = written(v.Index(i))
		}
		return items
	case reflect.Struct:
		return writtenFields(v)
	case reflect.Map:
		if v.IsNil() || v.Type().Elem().Kind() != reflect.Struct {
			return v.Interface()
		}
		entries := object{}
		for _, key := range v.MapKeys() {
			entries[key.String()] = written(v.MapIndex(key))
		}
		return entries
	default:
		return v.Interface()
	}
}

func writtenFields(v reflect.Value) object {
	fields := object{}
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		if name == "-" || (v.Field(i).IsZero() && isPlainOptional(v.Type(), name)) {
			continue
		}
		fields[name] = written(v.Field(i))
	}
	if extra := v.FieldByName("Extra"); extra.IsValid() {
		for name, value := range extra.Interface().(map[string]json.RawMessage) {
			fields[name] = value
		}
	}
	return fields
}

// isPlainOptional names the fields whose type cannot tell an empty value from a missing one.
func isPlainOptional(t reflect.Type, name string) bool {
	switch t {
	case reflect.TypeFor[beepy.AskQuestion]():
		return name != "key"
	case reflect.TypeFor[beepy.AskOption]():
		return name != "key" && name != "label"
	default:
		return false
	}
}
