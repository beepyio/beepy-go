// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

// connections is what the SDK knows of the connections of one transport. All clients over that transport share it, so
// that a program that makes a client for every call leaves none behind each time. Only the clients hold it: when the
// last one is gone, so is this.
type connections struct {
	given http.RoundTripper // the transport they are of
	mu    sync.Mutex
	now   *route                          // of the next request
	spare *atomic.Pointer[http.Transport] // that of now when it is a copy, else nil; apart, because forget needs it
}

// route is a transport that requests of the SDK go through: the given one, or a copy that took its place.
type route struct {
	transport http.RoundTripper
	running   int  // the requests on it
	isSilent  bool // it may hold idle connections that are dead
}

// known finds the connections of each transport that a client uses.
var known = struct {
	sync.Mutex
	of map[weak.Pointer[http.Transport]]weak.Pointer[connections]
}{of: map[weak.Pointer[http.Transport]]weak.Pointer[connections]{}}

// connectionsOf returns the connections of a transport. One that is not of net/http gets its own for each client: no
// copy ever takes its place, so nothing is left behind.
func connectionsOf(transport http.RoundTripper) *connections {
	platform, ok := transport.(*http.Transport)
	if !ok {
		return &connections{given: transport, now: &route{transport: transport}}
	}
	known.Lock()
	defer known.Unlock()
	of := weak.Make(platform)
	if shared := known.of[of].Value(); shared != nil {
		return shared
	}
	made := &connections{given: transport, now: &route{transport: transport}, spare: new(atomic.Pointer[http.Transport])}
	self := weak.Make(made)
	known.of[of] = self
	spare := made.spare
	runtime.AddCleanup(made, func(self weak.Pointer[connections]) { forget(of, self, spare) }, self)
	return made
}

// forget runs when no client uses a transport any more. Nobody else can close the connections of its copy.
func forget(of weak.Pointer[http.Transport], self weak.Pointer[connections], spare *atomic.Pointer[http.Transport]) {
	known.Lock()
	if known.of[of] == self { // else a new client has come in between
		delete(known.of, of)
	}
	known.Unlock()
	if last := spare.Load(); last != nil {
		last.CloseIdleConnections()
	}
}

// start returns the route of a new request, which must end with a call of end. An idle connection of it that may be dead
// is closed here and not right behind the failed request, which the connection still counts for a moment.
func (c *connections) start() *route {
	c.mu.Lock()
	over := c.now
	over.running++
	isSilent := over.isSilent
	over.isSilent = false
	c.mu.Unlock()
	if isSilent {
		closeIdleConnections(over.transport)
	}
	return over
}

// end tells that a request is over. When a time limit has passed on it, isSilent, its connection may be dead without a
// sign, as after a change of the network, and the next request must open a new one. Over HTTP/2, isShared, net/http
// would send it on the old one for as long as any other request waits there. So a copy of the transport takes the place
// of this one. The old connection may be only slow: what runs on it goes on, and the last request to end closes it.
func (c *connections) end(over *route, isSilent, isShared bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	over.running--
	if isSilent && over == c.now { // else another request has done this already
		over.isSilent = true
		if platform, ok := over.transport.(*http.Transport); ok && isShared {
			// With an HTTP/2 of the caller, which keeps the connections itself, a copy would get the old one again.
			if fresh := platform.Clone(); fresh.TLSNextProto["h2"] == nil {
				c.spare.Store(fresh)
				c.now = &route{transport: fresh}
			}
		}
	}
	if over != c.now && over.running == 0 {
		closeSoon(over.transport, 50*time.Millisecond)
	}
}

// closeSoon ends the connections of a transport that has no more requests. A connection still counts a request for a
// moment after its end, so this is done three times: on a busy machine, the moment can be a long one.
func closeSoon(transport http.RoundTripper, wait time.Duration) {
	time.AfterFunc(wait, func() {
		closeIdleConnections(transport)
		if wait < 5*time.Second {
			closeSoon(transport, 10*wait)
		}
	})
}

func closeIdleConnections(transport http.RoundTripper) {
	if transport, ok := transport.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

// connections returns those of the client's transport. The default transport is looked up each time, because a program
// may put another one in its place.
func (c *core) connections() *connections {
	used := c.used.Load()
	if c.transport == nil && !isSame(used.given, http.DefaultTransport) {
		used = connectionsOf(http.DefaultTransport)
		c.used.Store(used)
	}
	return used
}

// isSame says whether two transports are the same one. Some types, such as a function, cannot be compared.
func isSame(a, b http.RoundTripper) bool {
	return reflect.ValueOf(a).Comparable() && a == b
}

// withConnection notes whether the connection of a request is one of HTTP/2, which all requests share.
func withConnection(ctx context.Context, isShared *atomic.Bool) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) {
		connection, ok := got.Conn.(*tls.Conn)
		isShared.Store(ok && connection.ConnectionState().NegotiatedProtocol == "h2")
	}})
}
