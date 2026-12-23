// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// RunsService reports the progress of runs. It is the field Runs of a [Client]. Its methods take the ID of a run or
// its run key. A key that reaches several channels cannot use the run key; there only the ID works.
type RunsService struct{ core *core }

// Start starts a run. When a run with the same run key is running already, it returns that one, with Replayed true. It
// takes [WithIdempotencyKey].
func (s *RunsService) Start(ctx context.Context, run *RunStart, opts ...CallOption) (*Run, error) {
	if run == nil {
		return nil, configError("the run is nil")
	}
	started, status, err := s.write(ctx, "/v1/runs", run, opts)
	if err != nil {
		return nil, err
	}
	started.Replayed = started.Replayed || status == http.StatusOK
	return started, nil
}

// Get reads a run.
func (s *RunsService) Get(ctx context.Context, run string) (*Run, error) {
	path, err := runPath(run, "")
	if err != nil {
		return nil, err
	}
	return fetch[Run](ctx, s.core, call{method: http.MethodGet, path: path})
}

// Update reports the progress of a run.
func (s *RunsService) Update(ctx context.Context, run string, update *RunUpdate) error {
	if update == nil {
		return configError("the update is nil")
	}
	path, err := runPath(run, "")
	if err != nil {
		return err
	}
	_, _, err = s.core.send(ctx, call{method: http.MethodPatch, path: path, body: update, status: http.StatusAccepted})
	return err
}

// Heartbeat says that a run is still at work.
func (s *RunsService) Heartbeat(ctx context.Context, run string) error {
	return s.Update(ctx, run, &RunUpdate{})
}

// End ends a run with its result. It takes [WithIdempotencyKey].
func (s *RunsService) End(ctx context.Context, run string, end *RunEnd, opts ...CallOption) (*Run, error) {
	if end == nil {
		return nil, configError("the end of the run is nil")
	}
	if err := checkNoBytes("RunEnd.Body", end.Body); err != nil {
		return nil, err
	}
	path, err := runPath(run, "/end")
	if err != nil {
		return nil, err
	}
	ended, _, err := s.write(ctx, path, end, opts)
	return ended, err
}

// write makes a call with an idempotency key. It also returns the HTTP status.
func (s *RunsService) write(ctx context.Context, path string, body any, opts []CallOption) (*Run, int, error) {
	key, err := optionsOfWrite(opts)
	if err != nil {
		return nil, 0, err
	}
	got, _, err := s.core.send(ctx, call{method: http.MethodPost, path: path, body: body, idempotencyKey: key.text})
	if err != nil {
		return nil, 0, err
	}
	run, err := readWritten[Run](got)
	if err != nil {
		return nil, 0, err
	}
	run.Replayed = got.isReplayed(key)
	return run, got.status, nil
}

func runPath(run, after string) (string, error) {
	return inPath("/v1/runs/", "run ID or run key", run, after)
}
