// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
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

// A connection that other calls still wait on is never idle, so closing the idle ones does not end it.
func TestAConnectionThatWentSilentIsLeftWhileOtherCallsWaitOnIt(t *testing.T) {
	server, _ := httpsServer(t)
	way := wayTo(t, server.Listener.Addr().String())
	client, err := New(testKey, WithBaseURL("https://"+way.address), WithHTTPClient(server.Client()), WithTimeout(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	client.core.hooks.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	if _, err := client.Key.Get(t.Context()); err != nil {
		t.Fatal(err)
	}
	for round := range 3 {
		way.fade()
		waiting, stop := context.WithCancel(t.Context())
		var others sync.WaitGroup
		for range 3 {
			others.Go(func() { client.Asks.Wait(waiting, "an-ask") }) // each for 35 s
		}
		time.Sleep(50 * time.Millisecond)
		_, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"})
		stop()
		others.Wait()
		if err != nil {
			t.Fatalf("round %d: the post is lost: %v", round, err)
		}
		if got := way.connections(); got != round+2 {
			t.Errorf("round %d: %d connections, want %d", round, got, round+2)
		}
	}
}

// A connection that let a time limit pass may be only slow. What runs on it must go on.
func TestOtherCallsOnASlowConnectionGoOn(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/wait") {
			<-release
			io.WriteString(w, `{"id":"a","status":"answered"}`)
			return
		}
		<-r.Context().Done()
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	way := wayTo(t, server.Listener.Addr().String())
	client, err := New(testKey, WithBaseURL("https://"+way.address), WithHTTPClient(server.Client()),
		WithTimeout(300*time.Millisecond), WithMaxTries(1))
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan error)
	go func() {
		_, err := client.Asks.Wait(t.Context(), "a")
		waited <- err
	}()
	time.Sleep(100 * time.Millisecond)
	const calls = 20
	var others sync.WaitGroup
	for range calls { // all on the connection of the wait, and all end at about the same time
		others.Go(func() { client.Posts.Get(t.Context(), "p") })
	}
	others.Wait()
	client.Posts.Get(t.Context(), "p")
	if got := way.connections(); got != 2 {
		t.Errorf("%d connections, want 2: one for all calls that failed on the first", got)
	}
	close(release)
	if err := <-waited; err != nil {
		t.Errorf("the wait was cut off: %v", err)
	}
}

// A call that fails late, on the connection that was left before, says nothing of the new one.
func TestALateFailureOnTheOldConnectionKeepsTheNewOne(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/key" {
			io.WriteString(w, `{"id":"k"}`)
			return
		}
		<-r.Context().Done()
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	way := wayTo(t, server.Listener.Addr().String())
	client, err := New(testKey, WithBaseURL("https://"+way.address), WithHTTPClient(server.Client()), WithMaxTries(1))
	if err != nil {
		t.Fatal(err)
	}
	key := func() {
		t.Helper()
		if _, err := client.Key.Get(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	key()
	late := make(chan error)
	go func() {
		_, err := client.Asks.wait(t.Context(), "a", 900*time.Millisecond)
		late <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := client.Asks.wait(t.Context(), "a", 200*time.Millisecond); err == nil {
		t.Fatal("the first call has an answer")
	}
	key() // on the new connection
	if err := <-late; err == nil {
		t.Fatal("the late call has an answer")
	}
	key()
	if got := way.connections(); got != 2 {
		t.Errorf("%d connections, want 2", got)
	}
}
