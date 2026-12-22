// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// httpsServer has a certificate for 127.0.0.1, signed by nobody this machine trusts.
func httpsServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	requests := new(atomic.Int32)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.TLS == nil || r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Error("the request came without TLS or without the key")
		}
		io.WriteString(w, `{"id":"p"}`)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0) // it would print each refused handshake
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, requests
}

func TestHTTPSWithATrustedCertificate(t *testing.T) {
	server, requests := httpsServer(t)
	client, err := New(testKey, WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if post, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"}); err != nil || post.ID != "p" || requests.Load() != 1 {
		t.Errorf("got %v, %v after %d requests", post, err, requests.Load())
	}
}

func TestHTTPSWithACertificateThatIsNotGood(t *testing.T) {
	server, requests := httpsServer(t)
	for name, opts := range map[string][]ClientOption{
		"of an unknown authority": {WithBaseURL(server.URL)},
		"for another host": {
			WithBaseURL(strings.Replace(server.URL, "127.0.0.1", "localhost", 1)),
			WithHTTPClient(server.Client()),
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, err := New(testKey, append(opts, WithMaxTries(1))...)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Posts.Get(t.Context(), "p")
			e, ok := err.(*NetworkError)
			if !ok || !strings.HasPrefix(e.Reason, "x509: ") {
				t.Errorf("got %T %v, want a NetworkError about the certificate", err, err)
			}
			t.Log(err)
		})
	}
	if requests.Load() != 0 {
		t.Errorf("%d requests reached the server", requests.Load())
	}
}
