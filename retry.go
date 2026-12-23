// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"math/rand/v2"
	"net/http"
	"time"
)

const (
	// maxWaitS is the longest wait before another try. A longer one is left to the caller.
	maxWaitS = 10

	codeRateLimited           = "rate_limited"
	codeIdempotencyInProgress = "idempotency_in_progress"
	codeFeaturePaused         = "feature_paused"
	codeInvalidAPIKey         = "invalid_api_key"
)

// waitBefore says whether another try can help after err, and how long to wait before it.
func waitBefore(nextTry int, err error) (time.Duration, bool) {
	switch e := err.(type) {
	case *NetworkError:
		return fallbackWait(nextTry), e.Reason != reasonRedirect
	case *APIError:
		switch {
		case !isWorthRetrying(e):
			return 0, false
		case e.RetryAfterS == nil:
			return fallbackWait(nextTry), true
		default:
			return time.Duration(min(*e.RetryAfterS, maxWaitS)) * time.Second, *e.RetryAfterS <= maxWaitS
		}
	default:
		return 0, false // the context of the caller ended
	}
}

func isWorthRetrying(e *APIError) bool {
	switch {
	case e.Status == http.StatusTooManyRequests:
		return e.Problem == nil || e.Code == codeRateLimited
	case e.Status == http.StatusConflict:
		return e.Code == codeIdempotencyInProgress
	default:
		return e.Status/100 == 5 && e.Code != codeFeaturePaused
	}
}

// fallbackWait is the wait when the API names none: 1 s before the second try and 2 s before later ones, each up to a
// quarter longer at random, so that many callers do not come back at the same moment.
func fallbackWait(nextTry int) time.Duration {
	wait := 2 * time.Second
	if nextTry == 2 {
		wait = time.Second
	}
	return wait + rand.N(wait/4)
}
