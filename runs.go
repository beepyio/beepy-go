// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// RunsService reports the progress of runs. It is the field Runs of a [Client]. Its methods take the ID of a run or
// its run key.
type RunsService struct{ core *core }

// Get reads a run.
func (s *RunsService) Get(ctx context.Context, run string) (*Run, error) {
	path, err := runPath(run, "")
	if err != nil {
		return nil, err
	}
	return fetch[Run](ctx, s.core, call{method: http.MethodGet, path: path})
}

// Heartbeat says that a run is still at work.
func (s *RunsService) Heartbeat(ctx context.Context, run string) error {
	path, err := runPath(run, "")
	if err != nil {
		return err
	}
	_, _, err = s.core.send(ctx, call{method: http.MethodPatch, path: path, body: struct{}{}})
	return err
}

func runPath(run, after string) (string, error) {
	return inPath("/v1/runs/", "run ID or run key", run, after)
}
