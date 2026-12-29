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
	"net/url"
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
	TimeoutS       *float64        `json:"timeout_s"`
	Method         string          `json:"method"`
	Path           string          `json:"path"`
	JSON           any             `json:"json"`
	Ask            json.RawMessage `json:"ask"`
	Result         *struct {
		Ask json.RawMessage `json:"ask"`
		End beepy.WaitEnd   `json:"end"`
	} `json:"result"`
	Runs     string  `json:"runs"`
	Where    string  `json:"where"`
	Question *string `json:"question"`
	Option   *string `json:"option"`

	Secret     string            `json:"secret"`
	ToleranceS *float64          `json:"tolerance_s"`
	Headers    map[string]string `json:"headers"`
	Payload    string            `json:"payload"`

	Steps []step         `json:"steps"`
	Type  string         `json:"type"`
	Data  map[string]any `json:"data"`

	hooks hooks.Hooks // of the call, for what is no client
}

func (a args) options() []beepy.CallOption {
	var options []beepy.CallOption
	if a.IdempotencyKey != nil {
		options = append(options, beepy.WithIdempotencyKey(*a.IdempotencyKey))
	}
	if a.TimeoutS != nil {
		options = append(options, beepy.WithWaitTimeout(seconds(*a.TimeoutS)))
	}
	return options
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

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
	"asks.create": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Asks.Create(ctx, as[beepy.AskCreate](a.Body), a.options()...)
	},
	"asks.list": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Asks.List(ctx, as[beepy.AskListParams](a.Query))
	},
	"asks.wait": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Asks.Wait(ctx, a.AskID) },
	"asks.wait_for_answer": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Asks.WaitForAnswer(ctx, a.AskID, a.options()...)
	},
	"asks.create_and_wait": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Asks.CreateAndWait(ctx, as[beepy.AskCreate](a.Body), a.options()...)
	},
	"asks.get":    func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Asks.Get(ctx, a.AskID) },
	"asks.cancel": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Asks.Cancel(ctx, a.AskID) },
	"runs.start": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Runs.Start(ctx, as[beepy.RunStart](a.Body), a.options()...)
	},
	"runs.update": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return nil, c.Runs.Update(ctx, a.Run, as[beepy.RunUpdate](a.Body))
	},
	"runs.end": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Runs.End(ctx, a.Run, as[beepy.RunEnd](a.Body), a.options()...)
	},
	"runs.get": func(ctx context.Context, c *beepy.Client, a args) (any, error) { return c.Runs.Get(ctx, a.Run) },
	"runs.heartbeat": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return nil, c.Runs.Heartbeat(ctx, a.Run)
	},
	"channels.list": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Channels.List(ctx, as[beepy.ChannelListParams](a.Query))
	},
	"channels.get": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		return c.Channels.Get(ctx, a.ChannelID)
	},
	"request": func(ctx context.Context, c *beepy.Client, a args) (any, error) {
		raw := &beepy.RawRequest{Query: queryOf(a.Query), JSON: a.JSON}
		if a.IdempotencyKey != nil {
			raw.IdempotencyKey = *a.IdempotencyKey
		}
		return c.Request(ctx, a.Method, a.Path, raw)
	},
	"webhook.verify": func(_ context.Context, _ *beepy.Client, a args) (any, error) { return verify(a) },
	"approved":       func(_ context.Context, _ *beepy.Client, a args) (any, error) { return approved(a), nil },
	"approved_for":   func(_ context.Context, _ *beepy.Client, a args) (any, error) { return approvedFor(a), nil },
}

// queryOf gives a query its type, with every value as it is written in the line.
func queryOf(data json.RawMessage) url.Values {
	query := url.Values{}
	if data == nil {
		return query
	}
	for name, value := range *as[map[string]json.RawMessage](data) {
		text := string(value)
		if value[0] == '"' {
			text = *as[string](value)
		}
		query.Set(name, text)
	}
	return query
}

func verify(a args) (any, error) {
	var options []beepy.WebhookOption
	if a.ToleranceS != nil {
		options = append(options, beepy.WithTolerance(seconds(*a.ToleranceS)))
	}
	webhook, err := beepy.NewWebhook(a.Secret, options...)
	if err != nil {
		return nil, err
	}
	hooks.Install(webhook, a.hooks)
	headers := http.Header{}
	for name, value := range a.Headers {
		headers[name] = []string{value} // not Set, which would tidy the name
	}
	return webhook.Verify([]byte(a.Payload), headers)
}

// answered is what an ask and the result of a wait have in common.
type answered interface {
	Approved() bool
	ApprovedWith(question, option string) bool
	ApprovedFor(runs, where string) bool
	ApprovedForWith(runs, where, question, option string) bool
}

func answeredIn(a args) answered {
	if a.Result != nil {
		return &beepy.WaitResult{Ask: *readAsk(a.Result.Ask), End: a.Result.End}
	}
	return readAsk(a.Ask)
}

func approvedFor(a args) bool {
	from := answeredIn(a)
	if a.Question == nil && a.Option == nil {
		return from.ApprovedFor(a.Runs, a.Where)
	}
	return from.ApprovedForWith(a.Runs, a.Where, *a.Question, *a.Option)
}

func approved(a args) bool {
	from := answeredIn(a)
	if a.Question == nil && a.Option == nil {
		return from.Approved()
	}
	return from.ApprovedWith(*a.Question, *a.Option)
}

func readAsk(data json.RawMessage) *beepy.Ask {
	ask, err := hooks.ReadAsk(data)
	if err != nil {
		panic(err)
	}
	return ask.(*beepy.Ask)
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
	answer := outcomeOf(result, err)
	answer["id"], answer["retries"] = m.ID, retries
	return answer
}

// outcomeOf writes what a call returned.
func outcomeOf(result any, err error) object {
	outcome := object{"ok": err == nil}
	if err != nil {
		outcome["error"], outcome["extra_keys"] = errorObject(err)
		return outcome
	}
	outcome["result"], outcome["extra_keys"] = written(reflect.ValueOf(result)), extraKeys(result)
	if v := reflect.Indirect(reflect.ValueOf(result)); v.Kind() == reflect.Struct && v.FieldByName("Replayed").IsValid() {
		outcome["replayed"] = v.FieldByName("Replayed").Bool()
	}
	return outcome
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
		options = append(options, beepy.WithTimeout(seconds(*s)))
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
	a.hooks = kitHooks(m)
	hooks.Install(client, a.hooks)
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
	var details *beepy.DetailsError
	var network *beepy.NetworkError
	var config *beepy.ConfigError
	var webhook *beepy.WebhookError
	e := object{"message": err.Error()}
	switch {
	case errors.As(err, &api):
		e["type"], e["status"], e["code"] = "api", api.Status, api.Code
		e["problem"] = written(reflect.ValueOf(api.Problem))
		e["request_id"], e["retry_after_s"] = api.RequestID, api.RetryAfterS
		return e, extraKeys(api.Problem)
	case errors.As(err, &details):
		e["type"], e["status"], e["code"] = "details", details.Status, details.Code
		e["request_id"], e["ask"] = details.RequestID, written(reflect.ValueOf(details.Ask))
		return e, extraKeys(details.Ask)
	case errors.As(err, &network):
		e["type"], e["url"], e["reason"] = "network", network.URL, network.Reason
	case errors.As(err, &config):
		e["type"] = "config"
	case errors.As(err, &webhook):
		e["type"], e["reason"] = "webhook", webhook.Reason
	case isMistake(err):
		e["type"] = "mistake"
	default:
		e["type"] = "driver"
	}
	return e, []string{}
}

func extraKeys(value any) []string {
	if result, ok := value.(*beepy.WaitResult); ok && result != nil {
		value = result.Ask
	}
	v := reflect.Indirect(reflect.ValueOf(value))
	if v.Kind() == reflect.Struct && v.FieldByName("Extra").IsValid() {
		return slices.AppendSeq([]string{}, maps.Keys(v.FieldByName("Extra").Interface().(map[string]json.RawMessage)))
	}
	return []string{}
}

// written turns a value of the SDK back into the API's names, from its typed fields and its Extra.
func written(v reflect.Value) any {
	if v.IsValid() && v.Type() == reflect.TypeFor[http.Header]() {
		return writtenHeaders(v.Interface().(http.Header))
	}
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

func writtenHeaders(headers http.Header) object {
	names := object{}
	for name, values := range headers {
		names[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	return names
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
