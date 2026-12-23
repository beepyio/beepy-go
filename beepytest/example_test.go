// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepytest_test

import (
	"context"
	"testing"

	beepy "github.com/beepyio/beepy-go"
	"github.com/beepyio/beepy-go/beepytest"
)

// The example of the README, word for word; readme_test.go in the folder above compares them.

func deploy(ctx context.Context, client *beepy.Client, version string) bool {
	options := []beepy.AskOption{{Key: "approve", Label: "Approve"}, {Key: "deny", Label: "Deny"}}
	ask := &beepy.AskCreate{Title: "Ship " + version + "?", Questions: []beepy.AskQuestion{{Key: "confirm", Options: options}}}
	result, err := client.Asks.CreateAndWait(ctx, ask)
	return err == nil && result.Approved()
}

func TestApproved(t *testing.T) {
	fake := beepytest.New(t)
	fake.Approve()
	if !deploy(t.Context(), fake.Client, "v2.4.1") || fake.SentAsks()[0].Title != "Ship v2.4.1?" {
		t.Errorf("not deployed, or another ask: %+v", fake.SentAsks())
	}
}

func TestDenied(t *testing.T) {
	fake := beepytest.New(t)
	fake.Deny()
	if deploy(t.Context(), fake.Client, "v2.4.1") {
		t.Error("deployed without approval")
	}
}
