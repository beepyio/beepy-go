// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	// defaultWaitTimeout is the time limit of a whole wait.
	defaultWaitTimeout = 10 * time.Minute
	// waitCallTimeout is the time limit of one wait call, which the API holds open for a while.
	waitCallTimeout = 35 * time.Second
	// lastReadTimeout is the longest time limit of the read at the end of a wait.
	lastReadTimeout = 10 * time.Second

	pauseWhenPending = time.Second // when the API does not say how long
	pauseWhenBusy    = 5 * time.Second
)

// Wait makes one wait call: the API holds it open for a while and returns the ask, answered or still pending. Then
// RetryAfterS says when to call again. It is never tried again by itself; [AsksService.WaitForAnswer] does all of that.
func (s *AsksService) Wait(ctx context.Context, askID string) (*Ask, error) {
	return s.wait(ctx, askID, waitCallTimeout)
}

func (s *AsksService) wait(ctx context.Context, askID string, limit time.Duration) (*Ask, error) {
	path, err := askPath(askID, "/wait")
	if err != nil {
		return nil, err
	}
	got, _, err := s.core.send(ctx, call{method: http.MethodGet, path: path, timeout: limit, once: true})
	if err != nil {
		return nil, err
	}
	ask, err := readAsk(got, askID)
	if err != nil {
		return nil, err
	}
	if s, ok := wholeNumber(got.header.Get("Retry-After")); ok && s > 0 && ask.RetryAfterS == nil {
		ask.RetryAfterS = &s
	}
	return ask, nil
}

// WaitForAnswer waits until an ask is answered, expired or canceled, or until the time limit of the wait passes; then
// End is [WaitEndOpen] and the ask can still be answered. The ask is read once more at the end, so the wait may last up
// to 10 seconds longer. It takes [WithWaitTimeout].
func (s *AsksService) WaitForAnswer(ctx context.Context, askID string, opts ...CallOption) (*WaitResult, error) {
	limit, err := optionsOfWait(opts)
	if err != nil {
		return nil, err
	}
	return s.waitForAnswer(ctx, askID, limit)
}

// CreateAndWait sends an ask and waits for its answer, as [AsksService.Create] and [AsksService.WaitForAnswer] do. It
// takes [WithIdempotencyKey] and [WithWaitTimeout].
//
// When it returns an error, also that of a context that ended, the ask may have been sent and may still be open, and
// nothing here names it. Use [AsksService.Create] and then [AsksService.WaitForAnswer] to keep its ID, for example to
// wait again or to cancel it.
func (s *AsksService) CreateAndWait(ctx context.Context, ask *AskCreate, opts ...CallOption) (*WaitResult, error) {
	key, limit, err := optionsOfWriteAndWait(opts)
	if err != nil {
		return nil, err
	}
	created, err := s.create(ctx, ask, key)
	if err != nil {
		return nil, err
	}
	if created.Status != AskStatusPending {
		return &WaitResult{Ask: *created, End: WaitEnd(created.Status), Replayed: created.Replayed}, nil
	}
	result, err := s.waitForAnswer(ctx, created.ID, limit)
	if err != nil {
		return nil, err
	}
	result.Replayed = created.Replayed
	return result, nil
}

func (s *AsksService) waitForAnswer(ctx context.Context, askID string, limit time.Duration) (*WaitResult, error) {
	now := s.core.hooks.Now
	deadline := now().Add(limit)
	for left := limit; left > 0; left = deadline.Sub(now()) {
		ask, err := s.wait(ctx, askID, min(waitCallTimeout, left))
		var pause time.Duration
		switch {
		case err != nil && !isBusy(err):
			return nil, err
		case err != nil:
			pause = pauseWhenBusy
		case ask.Status != AskStatusPending:
			return &WaitResult{Ask: *ask, End: WaitEnd(ask.Status)}, nil
		default:
			pause = pauseOf(ask, limit)
		}
		if pause = min(pause, deadline.Sub(now())); pause > 0 {
			if err := s.core.hooks.Sleep(ctx, pause); err != nil {
				return nil, err
			}
		}
	}
	ask, err := s.one(ctx, askID, call{method: http.MethodGet, timeout: min(lastReadTimeout, s.core.timeout), once: true})
	if err != nil {
		return nil, err
	}
	end := WaitEnd(ask.Status)
	if ask.Status == AskStatusPending {
		end = WaitEndOpen
	}
	return &WaitResult{Ask: *ask, End: end}, nil
}

// pauseOf is how long the API asks to wait before the next wait call, at most the limit.
func pauseOf(ask *Ask, limit time.Duration) time.Duration {
	switch s := ask.RetryAfterS; {
	case s == nil || *s <= 0:
		return pauseWhenPending
	case int64(*s) > int64(limit/time.Second):
		return limit
	default:
		return time.Duration(*s) * time.Second
	}
}

// isBusy says whether a failed wait call means only that the API has no room or no connection now.
func isBusy(err error) bool {
	if e, ok := errors.AsType[*NetworkError](err); ok {
		return e.Reason != reasonRedirect
	}
	e, ok := errors.AsType[*APIError](err)
	return ok && (e.Status == http.StatusTooManyRequests || e.Status/100 == 5)
}

// The question and the option of a plain approval.
const (
	approvalQuestion = "confirm"
	approvalOption   = "approve"
)

// Approved says whether the ask is answered and the answer to its question "confirm" is the option "approve", and only
// that one. Everything else is false: no answer yet, another option, more than one option, a text, an ask that expired
// or was canceled.
//
// The answer of a stand-in or of a test key counts too; AnsweredAs and Source of the answer tell them apart.
func (a *Ask) Approved() bool { return a.ApprovedWith(approvalQuestion, approvalOption) }

// ApprovedWith is [Ask.Approved] for a question and an option with other keys.
func (a *Ask) ApprovedWith(question, option string) bool {
	if a == nil || a.Status != AskStatusAnswered || a.Answer == nil {
		return false
	}
	chosen := a.Answer.Answers[question].Options
	return len(chosen) == 1 && chosen[0] == option
}

// ApprovedFor says whether the ask is approved, see [Ask.Approved], and showed exactly what is about to start: the
// same runs and the same where as in its Details, letter for letter. An empty where means no place.
//
// Call it right before you start, with what you start then and not with what the ask holds. Every doubt is false: an ask
// without Details, one more space, a place that only one side names, an ask that a newer one has replaced. It does not
// know whether a yes was used before: start once for each yes.
func (a *Ask) ApprovedFor(runs, where string) bool {
	return a.ApprovedForWith(runs, where, approvalQuestion, approvalOption)
}

// ApprovedForWith is [Ask.ApprovedFor] for a question and an option with other keys.
func (a *Ask) ApprovedForWith(runs, where, question, option string) bool {
	return a.ApprovedWith(question, option) && a.Changed == nil && a.Details != nil &&
		runs != "" && runs == a.Details.Runs && isLine(a.Details.Where, where)
}

// Approved says whether the wait ended with an answer that approves. See [Ask.Approved].
func (r *WaitResult) Approved() bool { return r.ApprovedWith(approvalQuestion, approvalOption) }

// ApprovedWith is [WaitResult.Approved] for a question and an option with other keys.
func (r *WaitResult) ApprovedWith(question, option string) bool {
	return r != nil && r.End == WaitEndAnswered && r.Ask.ApprovedWith(question, option)
}

// ApprovedFor says whether the wait ended with a yes to exactly what is about to start. See [Ask.ApprovedFor].
func (r *WaitResult) ApprovedFor(runs, where string) bool {
	return r.ApprovedForWith(runs, where, approvalQuestion, approvalOption)
}

// ApprovedForWith is [WaitResult.ApprovedFor] for a question and an option with other keys.
func (r *WaitResult) ApprovedForWith(runs, where, question, option string) bool {
	return r != nil && r.End == WaitEndAnswered && r.Ask.ApprovedForWith(runs, where, question, option)
}
