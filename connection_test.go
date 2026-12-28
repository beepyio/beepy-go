// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fadingWay passes connections on to a server. After fade, those that are open then swallow every byte and never end,
// as after a change of the network; new ones work.
type fadingWay struct {
	address string
	mu      sync.Mutex
	open    []*atomic.Bool // whether each has faded
}

func wayTo(t *testing.T, server string) *fadingWay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	way := &fadingWay{address: listener.Addr().String()}
	go func() {
		for {
			near, err := listener.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", server)
			if err != nil {
				near.Close()
				return
			}
			faded := new(atomic.Bool)
			way.mu.Lock()
			way.open = append(way.open, faded)
			way.mu.Unlock()
			go pass(far, near, faded)
			go pass(near, far, faded)
		}
	}()
	return way
}

func pass(to, from net.Conn, faded *atomic.Bool) {
	defer to.Close()
	bytes := make([]byte, 32<<10)
	for {
		n, err := from.Read(bytes)
		if err != nil {
			return
		}
		if !faded.Load() {
			to.Write(bytes[:n])
		}
	}
}

func (w *fadingWay) fade() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, faded := range w.open {
		faded.Store(true)
	}
}

func (w *fadingWay) connections() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.open)
}

// Over HTTP/2 all calls share one connection, and net/http keeps it after a time limit has passed on it.
func TestAConnectionThatWentSilentCostsOneTry(t *testing.T) {
	server, requests := httpsServer(t)
	way := wayTo(t, server.Listener.Addr().String())
	var retries atomic.Int32
	client, err := New(testKey, WithBaseURL("https://"+way.address), WithHTTPClient(server.Client()),
		WithTimeout(300*time.Millisecond), WithOnRetry(func(error, time.Duration, int) { retries.Add(1) }))
	if err != nil {
		t.Fatal(err)
	}
	real := client.core.hooks.Sleep
	client.core.hooks.Sleep = func(ctx context.Context, _ time.Duration) error { return real(ctx, 50*time.Millisecond) }
	send := func() error {
		_, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"})
		return err
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	for round := range 5 {
		way.fade()
		if err := send(); err != nil {
			t.Fatalf("round %d: the post is lost: %v", round, err)
		}
		if err := send(); err != nil {
			t.Fatalf("round %d: the post after it is lost: %v", round, err)
		}
	}
	if retries.Load() != 5 || requests.Load() != 11 || way.connections() != 6 {
		t.Errorf("%d retries, %d requests, %d connections; want 5, 11 and 6", retries.Load(), requests.Load(), way.connections())
	}
}

func TestAConnectionThatWentSilentIsLeftWhenTheContextRunsOut(t *testing.T) {
	server, _ := httpsServer(t)
	way := wayTo(t, server.Listener.Addr().String())
	client, err := New(testKey, WithBaseURL("https://"+way.address), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	send := func(limit time.Duration) error {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		_, err := client.Posts.Create(ctx, &PostCreate{Title: "x"})
		return err
	}
	if err := send(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	way.fade()
	if err := send(300 * time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the end of the context", err)
	}
	time.Sleep(50 * time.Millisecond) // for net/http to end the request that was given up
	if err := send(10 * time.Second); err != nil || way.connections() != 2 {
		t.Errorf("got %v with %d connections, want no error with 2", err, way.connections())
	}
}
