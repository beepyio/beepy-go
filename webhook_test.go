// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testSecretText = "a-made-up-secret-of-the-tests"
	testEvent      = `{"type":"post.confirmed","timestamp":"2026-12-03T04:22:40Z","data":{"recipients":4}}`
)

var (
	testSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte(testSecretText))
	testNow    = time.Unix(1796271790, 0)
)

// signed returns the headers of an event signed with a key.
func signed(key, id, timestamp, payload string) http.Header {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(id + "." + timestamp + "." + payload))
	return http.Header{
		webhookIDHeader:        {id},
		webhookTimestampHeader: {timestamp},
		webhookSignatureHeader: {"v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))},
	}
}

func signedNow(payload string) http.Header {
	return signed(testSecretText, "msg_1", strconv.FormatInt(testNow.Unix(), 10), payload)
}

func webhookOf(t *testing.T, opts ...WebhookOption) *Webhook {
	t.Helper()
	webhook, err := NewWebhook(testSecret, opts...)
	if err != nil {
		t.Fatal(err)
	}
	webhook.now = func() time.Time { return testNow }
	return webhook
}

func wantWebhookError(t *testing.T, event *WebhookEvent, err error, reason string) {
	t.Helper()
	if e, ok := errors.AsType[*WebhookError](err); !ok || e.Reason != reason || event != nil {
		t.Errorf("got %v, %v, want no event and a WebhookError with the reason %q", event, err, reason)
	}
}

// The error of NewWebhook is easy to overlook, and a check with an empty secret would let everybody sign.
func TestAWebhookWithoutASecretRefusesEverything(t *testing.T) {
	none, err := NewWebhook("")
	wantWebhookError(t, nil, err, "bad_secret")
	headers := signed("", "msg_1", strconv.FormatInt(time.Now().Unix(), 10), testEvent)
	for name, webhook := range map[string]*Webhook{"nil": none, "zero": {}, "zero with a tolerance": {tolerance: time.Hour, now: time.Now}} {
		t.Run(name, func(t *testing.T) {
			event, err := webhook.Verify([]byte(testEvent), headers)
			wantWebhookError(t, event, err, "bad_secret")
		})
	}
}

func TestNewWebhookRefusesWhatIsNoSecret(t *testing.T) {
	for _, secret := range []string{"", "whsec_", "\n", "whsec_====", "bpy_test_example_key", "whsec_whsec_YWJj", " \t\r\n", " whsec_ ", "whsec_ YWJj"} {
		webhook, err := NewWebhook(secret)
		if webhook != nil {
			t.Errorf("%q made a Webhook", secret)
		}
		wantWebhookError(t, nil, err, "bad_secret")
		if key := strings.TrimSpace(secret); len(key) > 6 && strings.Contains(err.Error(), key) {
			t.Errorf("the error quotes the secret: %v", err)
		}
	}
}

func TestWhiteSpaceAroundTheSecretIsCut(t *testing.T) {
	for _, secret := range []string{testSecret + "\n", "\r\n\t " + testSecret + " ", " " + testSecret[6:] + " "} {
		webhook, err := NewWebhook(secret)
		if err != nil {
			t.Errorf("%q: %v", secret, err)
			continue
		}
		webhook.now = func() time.Time { return testNow }
		if _, err := webhook.Verify([]byte(testEvent), signedNow(testEvent)); err != nil {
			t.Errorf("%q: %v", secret, err)
		}
	}
}

func TestPrintedWebhookHoldsNoSecret(t *testing.T) {
	webhook := webhookOf(t)
	if _, err := webhook.Verify([]byte(testEvent), signedNow(testEvent)); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%x"} {
		for _, value := range []any{webhook, *webhook} {
			text := fmt.Sprintf(format, value)
			for _, secret := range []string{testSecretText, testSecret[6:], fmt.Sprintf("%x", testSecretText), fmt.Sprint([]byte(testSecretText))} {
				if strings.Contains(text, secret) {
					t.Errorf("%s of %T holds the secret", format, value)
				}
			}
		}
	}
}

func TestTheToleranceNeverSwitchesTheCheckOff(t *testing.T) {
	for _, c := range []struct {
		tolerance, age time.Duration
		ok             bool
	}{
		{time.Minute, time.Minute, true},
		{time.Minute, -time.Minute, true},
		{time.Minute, 61 * time.Second, false},
		{time.Minute, -61 * time.Second, false},
	} {
		webhook := webhookOf(t, WithTolerance(c.tolerance))
		headers := signed(testSecretText, "msg_1", strconv.FormatInt(testNow.Add(-c.age).Unix(), 10), testEvent)
		event, err := webhook.Verify([]byte(testEvent), headers)
		if c.ok && err != nil {
			t.Errorf("tolerance %v, age %v: %v", c.tolerance, c.age, err)
		} else if !c.ok {
			wantWebhookError(t, event, err, "timestamp_out_of_tolerance")
		}
	}
}

func TestAToleranceMustBeAboveZero(t *testing.T) {
	for _, tolerance := range []time.Duration{0, -1, -time.Hour} {
		webhook, err := NewWebhook(testSecret, WithTolerance(tolerance))
		if _, ok := err.(*ConfigError); !ok || webhook != nil {
			t.Errorf("tolerance %v: got %v, %T %v; want a ConfigError", tolerance, webhook, err, err)
		}
	}
}

func TestATimeFarAwayIsOutOfTolerance(t *testing.T) {
	for _, timestamp := range []string{"0", "999999999999999"} {
		event, err := webhookOf(t).Verify([]byte(testEvent), signed(testSecretText, "msg_1", timestamp, testEvent))
		wantWebhookError(t, event, err, "timestamp_out_of_tolerance")
	}
	for _, timestamp := range []string{"-1", "１７９６", " 1796271790", "0x6b"} {
		event, err := webhookOf(t).Verify([]byte(testEvent), signed(testSecretText, "msg_1", timestamp, testEvent))
		wantWebhookError(t, event, err, "bad_timestamp")
	}
}

func TestOnlyAWholeSignatureMatches(t *testing.T) {
	good := signedNow(testEvent).Get(webhookSignatureHeader)
	for _, signature := range []string{
		"v1,", "v1", ",", " ", good[3:], good[:len(good)-4], "V1," + good[3:], "v1, " + good[3:], "v1a," + good[3:], "v1," + good, good + ",",
	} {
		headers := signedNow(testEvent)
		headers.Set(webhookSignatureHeader, signature)
		event, err := webhookOf(t).Verify([]byte(testEvent), headers)
		wantWebhookError(t, event, err, "no_matching_signature")
	}
	for _, signature := range []string{"  " + good, "v1, v1,AAAA  " + good + " v2,x"} {
		headers := signedNow(testEvent)
		headers.Set(webhookSignatureHeader, signature)
		if _, err := webhookOf(t).Verify([]byte(testEvent), headers); err != nil {
			t.Errorf("%q: %v", signature, err)
		}
	}
}

func TestTheIDAndTheTimeAreSigned(t *testing.T) {
	for name, value := range map[string]string{webhookIDHeader: "msg_2", webhookTimestampHeader: strconv.FormatInt(testNow.Unix()+1, 10)} {
		headers := signedNow(testEvent)
		headers.Set(name, value)
		event, err := webhookOf(t).Verify([]byte(testEvent), headers)
		wantWebhookError(t, event, err, "no_matching_signature")
	}
	event, err := webhookOf(t).Verify(nil, signedNow(testEvent))
	wantWebhookError(t, event, err, "no_matching_signature")
	event, err = webhookOf(t).Verify([]byte(testEvent), nil)
	wantWebhookError(t, event, err, "missing_header")
}

func TestReadingAnEvent(t *testing.T) {
	verify := func(payload string) (*WebhookEvent, error) {
		return webhookOf(t).Verify([]byte(payload), signedNow(payload))
	}
	for _, payload := range []string{``, `null`, `"x"`, `{"type":null}`, `{"Type":"x"}`, `{"type":["x"]}`, testEvent + `{}`} {
		event, err := verify(payload)
		wantWebhookError(t, event, err, "bad_payload")
	}
	for _, payload := range []string{
		`{"type":"x"}`,
		`{"type":"x","timestamp":7,"data":[1]}`,
		`{"type":"x","data":null,"ask":{"id":"not in data"}}`,
	} {
		event, err := verify(payload)
		if err != nil || event.ID != "msg_1" || event.Type != "x" || event.Timestamp != "" || event.Data != nil || event.Ask != nil || event.Run != nil {
			t.Errorf("%s: got %+v, %v", payload, event, err)
		}
	}
	event, err := verify(`{"type":"x","data":{"ask":{"id":7},"run":{"id":"r","new":1}}}`)
	if err != nil || event.Ask != nil || event.Data["ask"] == nil || event.Run == nil || event.Run.ID != "r" || string(event.Run.Extra["new"]) != "1" {
		t.Errorf("got %+v, %v", event, err)
	}
	if event.Ask.Approved() {
		t.Error("an ask that is not there approves")
	}
}

func TestOneWebhookServesManyGoroutines(t *testing.T) {
	webhook := webhookOf(t)
	var group sync.WaitGroup
	for i := range 50 {
		group.Go(func() {
			payload := fmt.Sprintf(`{"type":"x","data":{"n":%d}}`, i)
			if event, err := webhook.Verify([]byte(payload), signedNow(payload)); err != nil || event.Data["n"] != json.Number(strconv.Itoa(i)) {
				t.Errorf("got %+v, %v", event, err)
			}
		})
	}
	group.Wait()
}
