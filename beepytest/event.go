// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepytest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	beepy "github.com/beepyio/beepy-go"
)

// SignedEvent makes a webhook event as Beepy sends it: the body of the request and its headers, signed for this moment
// with the secret of your endpoint. [beepy.Webhook.Verify] accepts it. The data is what the event is about, such as
// {"ask": …} for "ask.answered".
//
// Each call makes an event with an ID of its own. Send the same one twice to see that your endpoint skips the second.
// A bad secret ends the test with the [*beepy.WebhookError].
func SignedEvent(t testing.TB, secret, eventType string, data map[string]any) (payload []byte, headers http.Header) {
	t.Helper()
	if _, err := beepy.NewWebhook(secret); err != nil {
		t.Fatal(err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(secret), "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	payload, err = json.Marshal(struct {
		Type      string         `json:"type"`
		Timestamp string         `json:"timestamp"`
		Data      map[string]any `json:"data"`
	}{eventType, now.UTC().Format(time.RFC3339), data})
	if err != nil {
		t.Fatal(err)
	}
	id, timestamp := "msg_"+rand.Text(), strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(payload)
	headers = http.Header{}
	headers.Set("Webhook-Id", id)
	headers.Set("Webhook-Timestamp", timestamp)
	headers.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return payload, headers
}
