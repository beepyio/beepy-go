// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy_test

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Both are made up.
const (
	exampleKey            = "bpy_test_example_key"
	exampleWebhookKeyText = "the-key-of-the-examples"
)

// TestMain gives the examples the environment they read: a made-up key and secret, and the address of a mock.
// BEEPY_EXAMPLES_URL names another mock. The variables a user of the SDK may have set are never used.
func TestMain(m *testing.M) {
	mock := httptest.NewServer(http.HandlerFunc(answerExample))
	for name, value := range map[string]string{
		"BEEPY_API_KEY":        exampleKey,
		"BEEPY_API_URL":        cmp.Or(os.Getenv("BEEPY_EXAMPLES_URL"), mock.URL),
		"BEEPY_WEBHOOK_SECRET": "whsec_" + base64.StdEncoding.EncodeToString([]byte(exampleWebhookKeyText)),
	} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	mock.Close()
	os.Exit(code)
}

const exampleDetails = `"details":{"runs":"./deploy.sh --env production","runs_kind":"command","where":"api-prod · /srv/api",
	"changes":"2 tables","tied":true,"hidden_parts":0}`

// exampleAnswers are the requests the examples may send, each with its answer.
var exampleAnswers = map[string]struct {
	body   string // empty: none
	status int
	answer string
}{
	"POST /v1/posts with text": {
		`{"title":"Deploy finished","text":"api v2.4.1 is live"}`,
		201, `{"id":"p1","title":"Deploy finished","status":"open","outcome":"created"}`,
	},
	"POST /v1/posts": {
		`{"title":"Deploy finished"}`,
		422, `{"code":"validation_failed","title":"The request is not valid.","status":422,"errors":[{"field":"title","code":"too_long","message":"The title is too long."}]}`,
	},
	"POST /v1/asks": {
		`{"title":"Ship v2.4.1 to production?","kind":"deploy","expires_in":600,"questions":[{"key":"confirm","options":[
			{"key":"approve","label":"Approve","recommended":true},{"key":"deny","label":"Deny"}]}]}`,
		201, `{"id":"a1","title":"Ship v2.4.1 to production?","status":"pending","questions":[{"key":"confirm","options":[
			{"key":"approve","label":"Approve","recommended":true},{"key":"deny","label":"Deny"}]}]}`,
	},
	"GET /v1/asks/a1/wait": {
		"", 200, `{"id":"a1","status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}}}`,
	},
	"POST /v1/asks with details": {
		`{"title":"Deploy to production?","kind":"deploy","expires_in":600,"questions":[{"key":"confirm","options":[
			{"key":"approve","label":"Approve","recommended":true},{"key":"deny","label":"Deny"}]}],` + exampleDetails + `}`,
		201, `{"id":"a2","title":"Deploy to production?","status":"pending","questions":[{"key":"confirm","options":[
			{"key":"approve","label":"Approve","recommended":true},{"key":"deny","label":"Deny"}]}],` + exampleDetails + `}`,
	},
	"GET /v1/asks/a2/wait": {
		"", 200, `{"id":"a2","status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}},` + exampleDetails + `}`,
	},
	"POST /v1/runs": {
		`{"run_key":"backup:2026-12-22","title":"Nightly backup","step_count":3}`,
		201, `{"id":"r1","status":"running"}`,
	},
	"PATCH /v1/runs/r1": {
		`{"step_index":2,"step_label":"Upload"}`, 202, `{"run_id":"r1","seq":2}`,
	},
	"POST /v1/runs/r1/end": {
		`{"result":"succeeded"}`, 200, `{"id":"r1","status":"succeeded"}`,
	},
}

func answerExample(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	name := r.Method + " " + r.URL.String()
	if bytes.Contains(body, []byte(`"text"`)) {
		name += " with text"
	}
	if bytes.Contains(body, []byte(`"details"`)) {
		name += " with details"
	}
	want, ok := exampleAnswers[name]
	if err != nil || !ok || !isSameJSON(string(body), want.body) || r.Header.Get("Authorization") != "Bearer "+exampleKey {
		http.Error(w, "not a request of the examples", http.StatusTeapot)
		return
	}
	w.WriteHeader(want.status)
	io.WriteString(w, want.answer)
}

func isSameJSON(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// signedRequest makes a request with an event, as Beepy sends it to an endpoint with the secret of the examples.
func signedRequest(payload string) *http.Request {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(exampleWebhookKeyText))
	fmt.Fprintf(mac, "msg_example.%s.%s", timestamp, payload)
	request := httptest.NewRequest(http.MethodPost, "/beepy", strings.NewReader(payload))
	request.Header.Set("Webhook-Id", "msg_example")
	request.Header.Set("Webhook-Timestamp", timestamp)
	request.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return request
}
