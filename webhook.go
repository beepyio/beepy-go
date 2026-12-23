// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"hash"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTolerance = 5 * time.Minute

	webhookSecretPrefix  = "whsec_"
	webhookVersionPrefix = "v1,"

	webhookIDHeader        = "Webhook-Id"
	webhookTimestampHeader = "Webhook-Timestamp"
	webhookSignatureHeader = "Webhook-Signature"

	reasonMissingHeader = "missing_header"
	reasonBadTimestamp  = "bad_timestamp"
	reasonOutOfTime     = "timestamp_out_of_tolerance"
	reasonNoMatch       = "no_matching_signature"
	reasonBadSecret     = "bad_secret"
	reasonBadPayload    = "bad_payload"
)

// Webhook checks that a webhook event comes from Beepy. Make it with [NewWebhook] and keep it: it may be used by
// several goroutines at the same time. It needs no API key and sends nothing.
type Webhook struct {
	// newMAC is a function so that no printed form of a Webhook holds the secret. It is nil in a Webhook that
	// NewWebhook did not make.
	newMAC    func() hash.Hash
	tolerance time.Duration
	now       func() time.Time
}

// WebhookOption is an option of [NewWebhook].
type WebhookOption func(*Webhook)

// WithTolerance sets how far the time of an event may be from the clock of this machine, earlier or later. The default
// is 5 minutes, and it must be above 0. An event that somebody caught and sends again later is refused by this check.
func WithTolerance(tolerance time.Duration) WebhookOption {
	return func(w *Webhook) { w.tolerance = tolerance }
}

// NewWebhook makes a [Webhook] with the signing secret of an endpoint, with or without "whsec_" in front. White space at
// both ends of the secret is cut. A secret that is empty or not base64 is a [*WebhookError], a tolerance that is not
// above 0 or an option that is nil is a [*ConfigError]. The Webhook is nil then, and refuses every event.
func NewWebhook(secret string, opts ...WebhookOption) (*Webhook, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(secret), webhookSecretPrefix))
	if err != nil || len(key) == 0 {
		return nil, &WebhookError{Reason: reasonBadSecret}
	}
	w := &Webhook{
		newMAC:    func() hash.Hash { return hmac.New(sha256.New, key) },
		tolerance: defaultTolerance,
		now:       time.Now,
	}
	for _, opt := range opts {
		if opt == nil {
			return nil, configError("an option of NewWebhook is nil")
		}
		opt(w)
	}
	if w.tolerance <= 0 {
		return nil, configError("WithTolerance: the tolerance must be above 0")
	}
	return w, nil
}

// WebhookEvent is an event whose signature is good.
type WebhookEvent struct {
	// ID is the same each time Beepy sends the event again. Skip an event whose ID you have handled.
	ID string `json:"id"`
	// Type says what happened, such as "ask.answered". New types may come at any time.
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"` // when it happened
	// Data is what the event is about, read as [encoding/json.Unmarshal] reads into a map, but with each number as an
	// [encoding/json.Number]: a float64 would change a large one.
	Data map[string]any `json:"data"`
	// Ask is the ask in Data, or nil when there is none.
	Ask *Ask `json:"ask"`
	// Run is the run in Data, or nil when there is none.
	Run *Run `json:"run"`
}

// Verify checks the signature and the time of a webhook request and returns its event. The payload is the body as it
// was received, byte for byte: JSON that was parsed and written again does not match. Every error is a [*WebhookError],
// and then nothing of the request can be trusted.
//
// Beepy may send an event more than once. Verify keeps no list of them; see the ID of [WebhookEvent].
func (w *Webhook) Verify(payload []byte, headers http.Header) (*WebhookEvent, error) {
	if w == nil || w.newMAC == nil {
		return nil, &WebhookError{Reason: reasonBadSecret} // else an empty secret would pass
	}
	id := headerOf(headers, webhookIDHeader)
	timestamp := headerOf(headers, webhookTimestampHeader)
	signatures := headerOf(headers, webhookSignatureHeader)
	if id == "" || timestamp == "" || signatures == "" {
		return nil, &WebhookError{Reason: reasonMissingHeader}
	}
	if len(timestamp) > 15 || strings.Trim(timestamp, "0123456789") != "" {
		return nil, &WebhookError{Reason: reasonBadTimestamp}
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return nil, &WebhookError{Reason: reasonBadTimestamp}
	}
	if w.now().Sub(time.Unix(seconds, 0)).Abs() > w.tolerance {
		return nil, &WebhookError{Reason: reasonOutOfTime}
	}
	mac := w.newMAC()
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(payload)
	if !hasSignature(signatures, mac.Sum(nil)) {
		return nil, &WebhookError{Reason: reasonNoMatch}
	}
	return readEvent(id, payload)
}

// headerOf finds a header whatever the case of its name: a map that net/http did not fill may hold any.
func headerOf(headers http.Header, name string) string {
	if value := headers.Get(name); value != "" {
		return value
	}
	for other, values := range headers {
		if strings.EqualFold(other, name) && len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return ""
}

// hasSignature looks for the expected signature. While a secret is rolled, the header holds one for each secret.
func hasSignature(signatures string, expected []byte) bool {
	for entry := range strings.SplitSeq(signatures, " ") {
		text, ok := strings.CutPrefix(entry, webhookVersionPrefix)
		if !ok {
			continue
		}
		if signature, err := base64.StdEncoding.DecodeString(text); err == nil && hmac.Equal(signature, expected) {
			return true
		}
	}
	return false
}

// readEvent reads a payload whose signature is good. Only a missing type makes it no event: any other field of another
// type than expected is left empty.
func readEvent(id string, payload []byte) (*WebhookEvent, error) {
	var fields, data map[string]json.RawMessage
	var eventType *string
	if json.Unmarshal(payload, &fields) != nil || json.Unmarshal(fields["type"], &eventType) != nil || eventType == nil {
		return nil, &WebhookError{Reason: reasonBadPayload}
	}
	event := &WebhookEvent{ID: id, Type: *eventType}
	_ = json.Unmarshal(fields["timestamp"], &event.Timestamp)
	_ = readFree(fields["data"], &event.Data)
	_ = json.Unmarshal(fields["data"], &data)
	event.Ask = readPart[Ask](data["ask"])
	event.Run = readPart[Run](data["run"])
	return event, nil
}

// readPart reads an object inside an event, or returns nil when it is missing or does not have the form of a T.
func readPart[T any](data json.RawMessage) *T {
	value := new(T)
	if data == nil || readObject(data, reflect.ValueOf(value).Elem()) != nil {
		return nil
	}
	return value
}
