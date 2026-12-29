// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"
)

// fadingWay passes connections on to a server. After fade, those that are open then swallow every byte and never end,
// as after a change of the network; new ones work.
type fadingWay struct {
	address string
	mu      sync.Mutex
	open    []*atomic.Bool // whether each has faded
	living  atomic.Int32   // how many the client has not closed yet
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
			way.living.Add(1)
			go func() {
				pass(far, near, faded)
				way.living.Add(-1)
			}()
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

// wantLiving waits until no more than so many connections are open.
func (w *fadingWay) wantLiving(t *testing.T, most int32) {
	t.Helper()
	for range 200 {
		if w.living.Load() <= most {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("%d of %d connections are still open, want at most %d", w.living.Load(), w.connections(), most)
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

// quietServer answers GET /v1/key while isQuiet is false, and nothing else until release is closed. Its transport keeps
// an idle connection for as long as it is not told to close it.
func quietServer(t *testing.T, isHTTP2 bool) (way *fadingWay, transport *http.Transport, isQuiet *atomic.Bool, release chan struct{}) {
	t.Helper()
	isQuiet, release = new(atomic.Bool), make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/key" || isQuiet.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		io.WriteString(w, `{"id":"a","status":"answered"}`)
	}))
	server.EnableHTTP2 = isHTTP2
	server.StartTLS()
	t.Cleanup(func() {
		server.CloseClientConnections() // else Close waits for a request on a silent connection
		server.Close()
	})
	transport = server.Client().Transport.(*http.Transport).Clone()
	if transport.IdleConnTimeout != 0 {
		t.Fatal("the transport ends idle connections by itself")
	}
	return wayTo(t, server.Listener.Addr().String()), transport, isQuiet, release
}

func clientOver(t *testing.T, way *fadingWay, transport http.RoundTripper, opts ...ClientOption) *Client {
	t.Helper()
	client, err := New(testKey, append([]ClientOption{WithBaseURL("https://" + way.address),
		WithHTTPClient(&http.Client{Transport: transport}), WithTimeout(300 * time.Millisecond)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	client.core.hooks.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return client
}

func TestAClientForEachCallLeavesNoConnectionsBehind(t *testing.T) {
	for name, isHTTP2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		t.Run(name, func(t *testing.T) {
			way, transport, isQuiet, _ := quietServer(t, isHTTP2)
			isQuiet.Store(true)
			for range 5 {
				if _, err := clientOver(t, way, transport, WithMaxTries(2)).Key.Get(t.Context()); err == nil {
					t.Fatal("a call has an answer")
				}
			}
			var together sync.WaitGroup
			for range 10 {
				together.Go(func() { clientOver(t, way, transport).Key.Get(t.Context()) })
			}
			together.Wait()
			isQuiet.Store(false)
			if _, err := clientOver(t, way, transport, WithTimeout(10*time.Second)).Key.Get(t.Context()); err != nil {
				t.Fatal(err)
			}
			way.wantLiving(t, 1)
		})
	}
}

// The calls that wait on connections that were left end long after them, and nothing is sent after that.
func TestConnectionsThatWereLeftEndWithTheirLastCall(t *testing.T) {
	way, transport, isQuiet, release := quietServer(t, true)
	client := clientOver(t, way, transport, WithMaxTries(1))
	const rounds = 4
	waited := make(chan error, rounds)
	for range rounds {
		if _, err := client.Key.Get(t.Context()); err != nil {
			t.Fatal(err)
		}
		go func() {
			_, err := client.Asks.Wait(t.Context(), "a")
			waited <- err
		}()
		time.Sleep(100 * time.Millisecond)
		isQuiet.Store(true)
		if _, err := client.Key.Get(t.Context()); err == nil {
			t.Fatal("a call has an answer")
		}
		isQuiet.Store(false)
	}
	time.Sleep(time.Second) // a connection that is closed too early would cut off its call
	if got := way.living.Load(); got != rounds {
		t.Errorf("%d connections are open, want the %d that carry a call", got, rounds)
	}
	close(release)
	for range rounds {
		if err := <-waited; err != nil {
			t.Errorf("a wait was cut off: %v", err)
		}
	}
	way.wantLiving(t, 1)
}

// What one client learned of a connection, the others over the same transport know too.
func TestAnotherClientDoesNotUseTheSilentConnection(t *testing.T) {
	way, transport, _, _ := quietServer(t, true)
	first, second := clientOver(t, way, transport, WithMaxTries(1)), clientOver(t, way, transport, WithMaxTries(1))
	if _, err := first.Key.Get(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithCancel(t.Context())
	var other sync.WaitGroup
	other.Go(func() { second.Asks.Wait(waiting, "a") })
	defer other.Wait()
	defer stop()
	time.Sleep(100 * time.Millisecond)
	way.fade()
	if _, err := first.Key.Get(t.Context()); err == nil {
		t.Fatal("a call has an answer on the silent connection")
	}
	if _, err := second.Key.Get(t.Context()); err != nil {
		t.Errorf("the call of the other client is lost: %v", err)
	}
}

func TestNothingHoldsATransportThatIsNoLongerUsed(t *testing.T) {
	way, transport, isQuiet, _ := quietServer(t, true)
	client := clientOver(t, way, transport, WithMaxTries(1))
	isQuiet.Store(true)
	client.Key.Get(t.Context())
	isQuiet.Store(false)
	if _, err := client.Key.Get(t.Context()); err != nil { // on a connection that nobody can close any more
		t.Fatal(err)
	}
	given := weak.Make(transport)
	client, transport = nil, nil
	for range 200 {
		runtime.GC()
		if given.Value() == nil && way.living.Load() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("the transport is held: %t, and %d connections are open", given.Value() != nil, way.living.Load())
}

// The function that a program sets for HTTP/2, as golang.org/x/net/http2 does, keeps the connections itself. A copy of the
// transport has the same function, so it would get the silent connection again, and could not close it.
func TestATransportWithItsOwnHTTP2StaysInUse(t *testing.T) {
	way, transport, _, _ := quietServer(t, true)
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{
		"h2": func(_ string, connection *tls.Conn) http.RoundTripper {
			return transportFunc(func(r *http.Request) (*http.Response, error) {
				httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{Conn: connection})
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
		},
	}
	client := clientOver(t, way, transport, WithMaxTries(1), WithTimeout(2*time.Second))
	if _, err := client.Key.Get(t.Context()); err == nil {
		t.Fatal("a call has an answer")
	}
	if way.connections() != 1 {
		t.Fatal("no connection was made in time")
	}
	if now := client.core.connections().now; now.transport != http.RoundTripper(transport) || !now.isSilent {
		t.Errorf("the next request goes through a copy: %t, and closes the silent connection: %t", now.transport != http.RoundTripper(transport), now.isSilent)
	}
}

// A program may put another transport in the place of the default one, as the mocks of tests do.
func TestALaterDefaultTransportIsUsed(t *testing.T) {
	before := http.DefaultTransport
	defer func() { http.DefaultTransport = before }()
	client, err := New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		http.DefaultTransport = transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"` + id + `"}`))}, nil
		})
		if key, err := client.Key.Get(t.Context()); err != nil || key.ID != id {
			t.Errorf("got %+v, %v; want the answer of transport %s", key, err, id)
		}
	}
}
