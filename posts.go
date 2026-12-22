// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"net/http"
)

// PostsService sends and reads posts. It is the field Posts of a [Client].
type PostsService struct{ core *core }

// Create sends a post. It takes [WithIdempotencyKey].
func (s *PostsService) Create(ctx context.Context, post *PostCreate, opts ...CallOption) (*PostWriteResult, error) {
	if post == nil {
		return nil, configError("the post is nil")
	}
	key, err := idempotencyKeyOf(opts)
	if err != nil {
		return nil, err
	}
	got, _, err := s.core.send(ctx, call{method: http.MethodPost, path: "/v1/posts", body: post, idempotencyKey: key})
	if err != nil {
		return nil, err
	}
	result, err := read[PostWriteResult](got)
	if err != nil {
		return nil, err
	}
	result.Replayed = got.isReplayed()
	return result, nil
}

// Get reads a post.
func (s *PostsService) Get(ctx context.Context, postID string) (*Post, error) {
	path, err := postPath(postID, "")
	if err != nil {
		return nil, err
	}
	return fetch[Post](ctx, s.core, call{method: http.MethodGet, path: path})
}

// List reads one page of posts. Nil params mean no filter.
func (s *PostsService) List(ctx context.Context, params *PostListParams) (*Page[Post], error) {
	return fetch[Page[Post]](ctx, s.core, call{method: http.MethodGet, path: "/v1/posts", query: params.query()})
}

// Resolve closes a post as handled.
func (s *PostsService) Resolve(ctx context.Context, postID string) (*Post, error) {
	path, err := postPath(postID, "/resolve")
	if err != nil {
		return nil, err
	}
	return fetch[Post](ctx, s.core, call{method: http.MethodPost, path: path})
}

// Retract takes a post back.
func (s *PostsService) Retract(ctx context.Context, postID string) error {
	path, err := postPath(postID, "")
	if err != nil {
		return err
	}
	_, _, err = s.core.send(ctx, call{method: http.MethodDelete, path: path})
	return err
}

func postPath(postID, after string) (string, error) {
	return inPath("/v1/posts/", "post ID", postID, after)
}
