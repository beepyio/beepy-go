// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

// Package hooks replaces the sleep and the clock of the SDK, so that a test does not wait for real.
package hooks

import (
	"context"
	"time"
)

// Hooks are the places where the SDK meets time. The time limit of a request is not one of them: it is always real.
type Hooks struct {
	// Sleep returns after d, or with ctx.Err() as soon as ctx ends.
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
}

// Install replaces the hooks of a *beepy.Client, or the clock of a *beepy.Webhook. Package beepy sets it, because this package cannot import it.
var Install func(target any, h Hooks)

// ReadAsk reads a *beepy.Ask the way the SDK reads an answer of the API. Package beepy sets it, as it does Install.
var ReadAsk func(data []byte) (any, error)

type tryKey struct{}

// WithTry notes in the context of a request which try of its call it is, from 1. A transport cannot tell else: two
// calls may be alike.
func WithTry(ctx context.Context, try int) context.Context {
	return context.WithValue(ctx, tryKey{}, try)
}

// TryOf reads what WithTry noted; 0 when there is nothing.
func TryOf(ctx context.Context) int {
	try, _ := ctx.Value(tryKey{}).(int)
	return try
}

// Real is what the SDK uses outside of tests.
func Real() Hooks {
	return Hooks{Sleep: sleep, Now: time.Now}
}

func sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil || d <= 0 {
		return err
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
