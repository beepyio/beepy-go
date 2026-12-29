// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	beepy "github.com/beepyio/beepy-go"
)

// The examples of the README, word for word; readme_test.go compares them. They run against a mock of the API, which
// main_test.go starts.

func ExampleNewFromEnv() {
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(client != nil)
	// Output: true
}

func ExamplePostsService_Create() {
	ctx := context.Background()
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	post, err := client.Posts.Create(ctx, &beepy.PostCreate{Title: "Deploy finished", Text: "api v2.4.1 is live"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(post.Status, post.Title)
	// Output: open Deploy finished
}

func ExampleAsksService_CreateAndWait() {
	ctx := context.Background()
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.Asks.CreateAndWait(ctx, &beepy.AskCreate{
		Title: "Ship v2.4.1 to production?", Kind: "deploy", ExpiresIn: 600,
		Questions: []beepy.AskQuestion{{Key: "confirm", Options: []beepy.AskOption{
			{Key: "approve", Label: "Approve", Recommended: true},
			{Key: "deny", Label: "Deny"},
		}}},
	}, beepy.WithWaitTimeout(10*time.Minute))
	if err == nil && result.Approved() { /* deploy */
	}

	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.End, result.Approved())
	// Output: answered true
}

func ExampleWaitResult_ApprovedFor() {
	ctx := context.Background()
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	options := []beepy.AskOption{{Key: "approve", Label: "Approve", Recommended: true}, {Key: "deny", Label: "Deny"}}
	command, where := "./deploy.sh --env production", "api-prod · /srv/api"

	result, err := client.Asks.CreateAndWait(ctx, &beepy.AskCreate{
		Title: "Deploy to production?", Kind: "deploy", ExpiresIn: 600,
		Questions: []beepy.AskQuestion{{Key: "confirm", Options: options}},
		Details: beepy.AskDetailsInput{
			Runs: command, RunsKind: "command", Where: where, Changes: "2 tables", Tied: true, HiddenParts: beepy.Ptr(0),
		},
	})
	if err == nil && result.ApprovedFor(command, where) { /* start exactly this command, once */
	}

	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.ApprovedFor(command, where), result.ApprovedFor(command+" --force", where))
	// Output: true false
}

func ExampleRunsService_Start() {
	ctx := context.Background()
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	backup := func() error {
		run, err := client.Runs.Start(ctx, &beepy.RunStart{RunKey: "backup:2026-12-22", Title: "Nightly backup", StepCount: 3})
		if err != nil {
			return err
		}
		err = client.Runs.Update(ctx, run.ID, &beepy.RunUpdate{StepIndex: 2, StepLabel: "Upload"})
		run, err = client.Runs.End(ctx, run.ID, &beepy.RunEnd{Result: beepy.RunResultSucceeded})

		if err == nil {
			fmt.Println(run.Status)
		}
		return err
	}
	if err := backup(); err != nil {
		log.Fatal(err)
	}
	// Output: succeeded
}

func ExampleWebhook_Verify() {
	handle := func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "the body cannot be read", http.StatusBadRequest)
			return
		}

		wh, err := beepy.NewWebhook(os.Getenv("BEEPY_WEBHOOK_SECRET"))
		event, err := wh.Verify(rawBody, r.Header) // err is a *beepy.WebhookError

		if err != nil {
			http.Error(w, "not an event of Beepy", http.StatusBadRequest)
			return
		}
		fmt.Println(event.Type, event.Ask.Approved())
	}

	handle(httptest.NewRecorder(), signedRequest(`{"type":"ask.answered","data":{"ask":{"status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}}}}}`))
	// Output: ask.answered true
}

func ExampleAPIError() {
	ctx := context.Background()
	client, err := beepy.NewFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	post, err := client.Posts.Create(ctx, &beepy.PostCreate{Title: "Deploy finished"})
	var apiErr *beepy.APIError
	if errors.As(err, &apiErr) && apiErr.Code == "validation_failed" && apiErr.Problem != nil {
		fmt.Println(apiErr.Problem.Errors)
	}

	if err == nil {
		fmt.Println(post.ID)
	}
	// Output: [{title too_long The title is too long.}]
}
