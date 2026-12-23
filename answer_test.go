// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Joystery Ltd

package beepy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// askX is a small ask, and fieldsOfAskX is how the API gives it back.
func askX() *AskCreate { return &AskCreate{Title: "x", Questions: []AskQuestion{{Key: "confirm"}}} }

const fieldsOfAskX = `"title":"x","questions":[{"key":"confirm"}]`

func wantAPIError(t *testing.T, err error, code string) {
	t.Helper()
	if e, ok := errors.AsType[*APIError](err); !ok || e.Code != code {
		t.Errorf("got %T %v, want an APIError with the code %q", err, err, code)
	}
}

// rawClient is a client of a server that writes its answers byte by byte. The server keeps each connection open until
// the client closes it, unless the answer ends with an empty text. It also returns the number of requests.
func rawClient(t *testing.T, answer []string, opts ...ClientOption) (*Client, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	requests := new(atomic.Int32)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				if _, err := http.ReadRequest(bufio.NewReader(connection)); err != nil {
					return
				}
				requests.Add(1)
				for _, part := range answer {
					if part == "" {
						return
					}
					io.WriteString(connection, part)
				}
				io.Copy(io.Discard, connection)
			}()
		}
	}()
	client := clientOf(t, nil, append([]ClientOption{WithBaseURL("http://" + listener.Addr().String())}, opts...)...)
	return client, requests
}

func packed(t *testing.T, text string) string {
	t.Helper()
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	io.WriteString(w, text)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A page of a proxy with the status 200 must not read as "the key is revoked".
func TestACallWithoutAResultNeedsItsOwnStatus(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		call   func(*Client) error
	}{
		"key.revoke":     {204, func(c *Client) error { return c.Key.Revoke(t.Context()) }},
		"posts.retract":  {204, func(c *Client) error { return c.Posts.Retract(t.Context(), "p") }},
		"runs.update":    {202, func(c *Client) error { return c.Runs.Update(t.Context(), "r", &RunUpdate{StepIndex: 1}) }},
		"runs.heartbeat": {202, func(c *Client) error { return c.Runs.Heartbeat(t.Context(), "r") }},
	} {
		for _, status := range []int{200, 201, 202, 203, 204, 206, 299} {
			t.Run(name+" "+strconv.Itoa(status), func(t *testing.T) {
				var requests int
				client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
					requests++
					w.WriteHeader(status)
					if status != http.StatusNoContent {
						io.WriteString(w, `{"run_id":"r","seq":2}`)
					}
				})
				err := c.call(client)
				if status == c.status && err != nil {
					t.Error(err)
				} else if status != c.status {
					wantAPIError(t, err, "http_"+strconv.Itoa(status))
				}
				if requests != 1 {
					t.Errorf("%d requests, want 1", requests)
				}
			})
		}
	}
}

func TestAWriteWithoutAnIDIsAnError(t *testing.T) {
	for name, call := range map[string]func(*Client) error{
		"posts.create":  func(c *Client) error { return second(c.Posts.Create(t.Context(), &PostCreate{Title: "x"})) },
		"posts.resolve": func(c *Client) error { return second(c.Posts.Resolve(t.Context(), "p")) },
		"asks.create":   func(c *Client) error { return second(c.Asks.Create(t.Context(), askX())) },
		"asks.create_and_wait": func(c *Client) error {
			return second(c.Asks.CreateAndWait(t.Context(), askX()))
		},
		"runs.start": func(c *Client) error { return second(c.Runs.Start(t.Context(), &RunStart{RunKey: "r"})) },
		"runs.end":   func(c *Client) error { return second(c.Runs.End(t.Context(), "r", &RunEnd{Result: RunResultFailed})) },
	} {
		for _, body := range []string{
			`{}`, `{"id":null}`, `{"id":""}`, `{"message":"Service is starting"}`,
			`{"title":"x","questions":[{"key":"confirm"}],"status":"answered","answer":{"answers":{"confirm":{"options":["approve"]}}}}`,
		} {
			t.Run(name+" "+body, func(t *testing.T) {
				var requests int
				client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
					requests++
					io.WriteString(w, body)
				})
				wantAPIError(t, call(client), "http_200")
				if requests != 1 {
					t.Errorf("%d requests, want 1", requests)
				}
			})
		}
	}
}

// The answer of another ask must never count for a new one, also when it comes back in the place of the new one.
func TestANewAskMustBeTheOneThatWasSent(t *testing.T) {
	const (
		title     = "Ship v2.4.1 to production?"
		sameTitle = `"title":"Ship v2.4.1 to production?"`
		confirm   = `{"key":"confirm","options":[{"key":"approve","label":"Yes"},{"key":"deny"}]}`
		note      = `{"key":"note","allow_text":true}`
		same      = `"questions":[` + confirm + `,` + note + `]`
	)
	type test struct {
		sent, fields string
		ok           bool
	}
	tests := map[string]test{
		"the same":                 {title, sameTitle + `,` + same, true},
		"an empty list of options": {title, sameTitle + `,"questions":[` + confirm + `,{"key":"note","options":[]}]`, true},
		"null for no options":      {title, sameTitle + `,"questions":[` + confirm + `,{"key":"note","options":null}]`, true},

		"another title":              {title, `"title":"Order lunch?",` + same, false},
		"another number in it":       {title, `"title":"Ship v2.4.2 to production?",` + same, false},
		"another case":               {title, `"title":"ship v2.4.1 to production?",` + same, false},
		"a longer title":             {title, `"title":"Ship v2.4.1 to production? No",` + same, false},
		"no title":                   {title, same, false},
		"title null":                 {title, `"title":null,` + same, false},
		"title empty":                {title, `"title":"",` + same, false},
		"no title was sent":          {"", `"title":"",` + same, false},
		"only spaces were sent":      {" \u200b", `"title":" ",` + same, false},
		"no questions":               {title, sameTitle, false},
		"questions null":             {title, sameTitle + `,"questions":null`, false},
		"questions empty":            {title, sameTitle + `,"questions":[]`, false},
		"a question less":            {title, sameTitle + `,"questions":[` + confirm + `]`, false},
		"a question more":            {title, sameTitle + `,"questions":[` + confirm + `,` + note + `,{"key":"more"}]`, false},
		"another order of questions": {title, sameTitle + `,"questions":[` + note + `,` + confirm + `]`, false},
		"another question":           {title, sameTitle + `,"questions":[` + confirm + `,{"key":"Note"}]`, false},
		"another option":             {title, sameTitle + `,"questions":[{"key":"confirm","options":[{"key":"approve"},{"key":"later"}]},` + note + `]`, false},
		"another order of options":   {title, sameTitle + `,"questions":[{"key":"confirm","options":[{"key":"deny"},{"key":"approve"}]},` + note + `]`, false},
		"an option less":             {title, sameTitle + `,"questions":[{"key":"confirm","options":[{"key":"approve"}]},` + note + `]`, false},
		"an option more":             {title, sameTitle + `,"questions":[` + confirm + `,{"key":"note","options":[{"key":"a"}]}]`, false},
		"a key with a space":         {title, sameTitle + `,"questions":[{"key":"confirm ","options":[{"key":"approve"},{"key":"deny"}]},` + note + `]`, false},

		"another title without a Latin letter": {"\u53d1\u5e03\u5417\uff1f", `"title":"\u5403\u996d\u5417\uff1f",` + same, false},
		"the same without a Latin letter":      {"\u53d1\u5e03\u5417\uff1f", `"title":"\u53d1\u5e03\u5417\uff1f",` + same, true},
		"a byte that is no text":               {"Ship \xff\xfe?", `"title":"Ship \ufffd\ufffd?",` + same, true},
	}
	// The API takes these out of a title or cuts them at its ends; the characters next to them count.
	for _, r := range []rune{0, '\n', 0x1F, ' ', 0x7F, 0x85, 0xA0, 0x2000, 0x200F, 0x2028, 0x202F, 0x205F, 0x206F, 0x3000, 0xFEFF} {
		tests[fmt.Sprintf("%U was sent", r)] = test{string(r) + "Ship" + string(r) + "it?" + string(r), `"title":"Shipit?",` + same, true}
		tests[fmt.Sprintf("%U came back", r)] = test{"Shipit?", fmt.Sprintf(`"title":"Ship\u%04xit?",`, r) + same, true}
	}
	for _, r := range []rune{'!', '~', 0xA1, 0xAD, 0x1FFF, 0x2010, 0x2027, 0x2030, 0x205E, 0x2070, 0x2FFF, 0x3001, 0xFEFE, 0xFF00} {
		tests[fmt.Sprintf("%U was sent", r)] = test{"Ship" + string(r) + "it?", `"title":"Shipit?",` + same, false}
		tests[fmt.Sprintf("%U came back", r)] = test{"Shipit?", fmt.Sprintf(`"title":"Ship\u%04xit?",`, r) + same, false}
	}
	calls := map[string]func(*Client, *AskCreate) (*Ask, error){
		"asks.create": func(c *Client, ask *AskCreate) (*Ask, error) { return c.Asks.Create(t.Context(), ask) },
		"asks.create_and_wait": func(c *Client, ask *AskCreate) (*Ask, error) {
			result, err := c.Asks.CreateAndWait(t.Context(), ask)
			if err != nil {
				return nil, err
			}
			return &result.Ask, nil
		},
	}
	for name, test := range tests {
		for op, call := range calls {
			for _, status := range []string{"answered", "pending"} {
				t.Run(op+" "+status+" "+name, func(t *testing.T) {
					const approved = `"answer":{"answers":{"confirm":{"options":["approve"]}}}}`
					var requests []string
					client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
						requests = append(requests, r.Method)
						if r.Method == http.MethodPost {
							w.WriteHeader(http.StatusCreated)
							io.WriteString(w, `{"id":"a","status":"`+status+`",`+test.fields+`,`+approved)
							return
						}
						io.WriteString(w, `{"id":"a","status":"answered",`+approved)
					})
					ask, err := call(client, &AskCreate{Title: test.sent, Questions: []AskQuestion{
						{Key: "confirm", Options: []AskOption{{Key: "approve", Label: "Approve"}, {Key: "deny", Label: "Deny"}}},
						{Key: "note", AllowText: true},
					}})
					if test.ok {
						if err != nil || ask.ID != "a" {
							t.Errorf("got %+v, %v, want the ask", ask, err)
						}
						return
					}
					wantAPIError(t, err, "http_201")
					if ask.Approved() || len(requests) != 1 {
						t.Errorf("approved: %v, after the requests %v, want no approval after one", ask.Approved(), requests)
					}
				})
			}
		}
	}
}

// Without questions there is nothing to compare, also when none were sent.
func TestANewAskWithoutQuestionsIsAnError(t *testing.T) {
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"id":"a","title":"x","status":"answered"}`)
	})
	wantAPIError(t, second(client.Asks.Create(t.Context(), &AskCreate{Title: "x"})), "http_200")
	wantAPIError(t, second(client.Asks.CreateAndWait(t.Context(), &AskCreate{Title: "x"})), "http_200")
}

// With a key the SDK made, only its own earlier try can have been there before.
func TestReplayedTellsOfAnEarlierCall(t *testing.T) {
	calls := map[string]func(*Client, ...CallOption) (bool, error){
		"posts.create": func(c *Client, opts ...CallOption) (bool, error) {
			post, err := c.Posts.Create(t.Context(), &PostCreate{Title: "x"}, opts...)
			return err == nil && post.Replayed, err
		},
		"asks.create": func(c *Client, opts ...CallOption) (bool, error) {
			ask, err := c.Asks.Create(t.Context(), askX(), opts...)
			return err == nil && ask.Replayed, err
		},
		"asks.create_and_wait": func(c *Client, opts ...CallOption) (bool, error) {
			result, err := c.Asks.CreateAndWait(t.Context(), askX(), opts...)
			return err == nil && result.Replayed, err
		},
		"runs.start": func(c *Client, opts ...CallOption) (bool, error) {
			run, err := c.Runs.Start(t.Context(), &RunStart{RunKey: "r"}, opts...)
			return err == nil && run.Replayed, err
		},
		"runs.end": func(c *Client, opts ...CallOption) (bool, error) {
			run, err := c.Runs.End(t.Context(), "r", &RunEnd{Result: RunResultFailed}, opts...)
			return err == nil && run.Replayed, err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var tries int
			client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
				if tries++; tries == 1 {
					panic(http.ErrAbortHandler) // the work is done, but its answer is lost
				}
				w.Header().Set("Idempotent-Replayed", "true")
				w.WriteHeader(http.StatusCreated)
				io.WriteString(w, `{"id":"x",`+fieldsOfAskX+`,"status":"answered"}`)
			})
			if replayed, err := call(client); err != nil || replayed || tries != 2 {
				t.Errorf("a key of the SDK: got %v, %v after %d tries, want false after 2", replayed, err, tries)
			}
			if replayed, err := call(client, WithIdempotencyKey("mine")); err != nil || !replayed {
				t.Errorf("a key of the caller: got %v, %v, want true", replayed, err)
			}
		})
	}
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"r"}`) })
	if replayed, err := calls["runs.start"](client); err != nil || !replayed {
		t.Errorf("a run that was running: got %v, %v, want true", replayed, err)
	}
}

func TestASwitchOfTheProtocolEndsTheCall(t *testing.T) {
	for name, head := range map[string]string{
		"to another protocol": "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n",
		"to nothing":          "HTTP/1.1 101 Switching Protocols\r\n\r\n",
		"with a body":         "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n{\"id\":",
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := rawClient(t, []string{head}, WithTimeout(500*time.Millisecond), WithMaxTries(1))
			done := make(chan error, 1)
			go func() { done <- second(client.Posts.Get(t.Context(), "p")) }()
			select {
			case err := <-done:
				wantAPIError(t, err, "http_101")
			case <-time.After(3 * time.Second):
				t.Error("the call goes on after its time limit")
			}
		})
	}
}

func TestAnInterimAnswerIsSkipped(t *testing.T) {
	const real = "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n{\"id\":\"p\"}"
	for _, interim := range []string{"100 Continue", "102 Processing", "103 Early Hints", "199 Whatever"} {
		client, requests := rawClient(t, []string{"HTTP/1.1 " + interim + "\r\n\r\n", real})
		post, err := client.Posts.Create(t.Context(), &PostCreate{Title: "x"})
		if err != nil || post.ID != "p" || requests.Load() != 1 {
			t.Errorf("%s: got %v, %v after %d requests, want the answer behind it", interim, post, err, requests.Load())
		}
	}
}

func TestARedirectWithACutBodyIsStillARedirect(t *testing.T) {
	client, requests := rawClient(t, []string{"HTTP/1.1 302 Found\r\nContent-Encoding: gzip\r\nContent-Length: 100\r\n\r\nx", ""})
	_, err := client.Posts.Get(t.Context(), "p")
	wantNetworkError(t, err, "redirect")
	if requests.Load() != 1 {
		t.Errorf("%d requests, want 1", requests.Load())
	}
}

func TestAnAnswerHasALargestSize(t *testing.T) {
	const largest = 32 << 20
	object := func(size int) string { return `{"id":"p","title":"` + strings.Repeat("a", size-21) + `"}` }
	for name, c := range map[string]struct {
		status, size int
		packed       bool
	}{
		"as large as allowed":          {200, largest, false},
		"as large as allowed, packed":  {200, largest, true},
		"one byte too large":           {200, largest + 1, false},
		"one byte too large, packed":   {200, largest + 1, true},
		"too large, and worth a retry": {503, largest + 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := object(c.size)
			if c.packed {
				body = packed(t, body)
			}
			var requests atomic.Int32
			client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				if c.packed {
					w.Header().Set("Content-Encoding", "gzip")
				}
				w.WriteHeader(c.status)
				io.WriteString(w, body)
			})
			post, err := client.Posts.Get(t.Context(), "p")
			if c.size > largest {
				wantAPIError(t, err, "http_"+strconv.Itoa(c.status))
			} else if err != nil || len(post.Title) != largest-21 {
				t.Errorf("got the error %v", err)
			}
			if requests.Load() != 1 {
				t.Errorf("%d requests, want 1", requests.Load())
			}
		})
	}
}

func TestAnAnswerThatCannotBeUnpackedIsFinal(t *testing.T) {
	good := packed(t, `{"id":"p"}`)
	for name, c := range map[string]struct{ encoding, body string }{
		"no gzip at all":       {"gzip", `{"id":"p"}`},
		"a cut end":            {"gzip", good[:len(good)-6]},
		"a wrong sum":          {"gzip", good[:len(good)-8] + "\x00\x00\x00\x00" + good[len(good)-4:]},
		"more behind it":       {"gzip", good + "more"},
		"a way nobody knows":   {"br", "\x0b\x04\x80"},
		"packed twice":         {"gzip, gzip", packed(t, good)},
		"another way, but not": {"deflate", `{"id":"p"}`},
	} {
		for _, status := range []int{200, 422, 503} {
			t.Run(name+" "+strconv.Itoa(status), func(t *testing.T) {
				var requests atomic.Int32
				client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
					requests.Add(1)
					w.Header().Set("Content-Encoding", c.encoding)
					w.Header().Set("Content-Length", strconv.Itoa(len(c.body)))
					w.WriteHeader(status)
					io.WriteString(w, c.body)
				})
				_, err := client.Posts.Get(t.Context(), "p")
				wantAPIError(t, err, "http_"+strconv.Itoa(status))
				if requests.Load() != 1 {
					t.Errorf("%d requests, want 1", requests.Load())
				}
			})
		}
	}
}

func TestAPackedAnswerIsRead(t *testing.T) {
	for _, encoding := range []string{"gzip", "GZIP", "identity", ""} {
		client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Accept-Encoding"); got != "gzip" {
				t.Errorf("the request accepts %q, want gzip", got)
			}
			w.Header().Set("Content-Encoding", encoding)
			body := `{"id":"p"}`
			if strings.EqualFold(encoding, "gzip") {
				body = packed(t, body)
			}
			io.WriteString(w, body)
		})
		response, err := client.Request(t.Context(), http.MethodGet, "/v1/posts/p", nil)
		if err != nil || !reflect.DeepEqual(response.JSON, map[string]any{"id": "p"}) {
			t.Errorf("%q: got %+v, %v", encoding, response, err)
		} else if strings.EqualFold(encoding, "gzip") && (response.Headers.Get("Content-Encoding") != "" || response.Headers.Get("Content-Length") != "") {
			t.Errorf("%q: the headers are those of the packed body: %v", encoding, response.Headers)
		}
	}

	// An answer without a body may still name an encoding.
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusNoContent)
	})
	if err := client.Posts.Retract(t.Context(), "p"); err != nil {
		t.Error(err)
	}
	if _, err := client.Request(t.Context(), http.MethodHead, "/v1/posts/p", nil); err != nil {
		t.Error(err)
	}
}

func TestATransportThatUnpacksNothingAsksForNothingPacked(t *testing.T) {
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := clientOf(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept-Encoding"); got != "" {
			t.Errorf("the request accepts %q, want nothing", got)
		}
		io.WriteString(w, `{"id":"p"}`)
	}, WithHTTPClient(&http.Client{Transport: transport}))
	if _, err := client.Posts.Get(t.Context(), "p"); err != nil {
		t.Error(err)
	}
}

// A lost connection is worth another try, also inside a packed body.
func TestAPackedAnswerThatIsCutOffIsTriedAgain(t *testing.T) {
	body := packed(t, `{"id":"p"}`)
	client, requests := rawClient(t, []string{
		fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Encoding: gzip\r\nContent-Length: %d\r\n\r\n%s", len(body), body[:len(body)-6]), "",
	})
	_, err := client.Posts.Get(t.Context(), "p")
	wantNetworkError(t, err, "unexpected EOF")
	if requests.Load() != 3 {
		t.Errorf("%d requests, want 3", requests.Load())
	}
}

func TestAProblemWithoutACodeIsNone(t *testing.T) {
	for _, body := range []string{
		`{"code":"","title":"No."}`,
		`{"Code":"x","Title":"No."}`,
		`{"code":"x","Title":"No."}`,
		`{"CODE":"x","title":"No."}`,
		`{"code":null,"title":"No."}`,
	} {
		for status, tries := range map[int]int{422: 1, 429: 3, 503: 3} {
			var requests atomic.Int32
			client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(status)
				io.WriteString(w, body)
			})
			err := second(client.Posts.Get(t.Context(), "p"))
			wantAPIError(t, err, "http_"+strconv.Itoa(status))
			if e, _ := errors.AsType[*APIError](err); e != nil && e.Problem != nil || int(requests.Load()) != tries {
				t.Errorf("%s with %d: got the problem %+v after %d requests, want none after %d", body, status, e.Problem, requests.Load(), tries)
			}
		}
	}
}

func TestAWholeNumberMayBeWrittenInOtherWays(t *testing.T) {
	for text, want := range map[string]int{
		"3.0": 3, "3e0": 3, "30E-1": 3, "0.3e+1": 3, "3.000000000000000000000000": 3, "-3.0": -3, "0.0": 0, "-0": 0, "0e999999999999": 0,
		"9007199254740993.0": 9007199254740993, "9223372036854775807": 9223372036854775807, "9223372036854775807.0": 9223372036854775807,
	} {
		var run Run
		if err := readObject([]byte(`{"seq":`+text+`,"progress":`+text+`}`), reflect.ValueOf(&run).Elem()); err != nil || run.Seq != want || *run.Progress != want {
			t.Errorf("%s: got %+v, %v, want %d", text, run, err, want)
		}
	}
	for _, text := range []string{"3.5", "0.1", "3e-1", "1e19", "9223372036854775808.0", "1e999999999", "1e99999999999999999999", "1e-99999999999999999999", `"3"`, `"3.0"`, "true", "[]"} {
		var run Run
		if err := readObject([]byte(`{"seq":`+text+`}`), reflect.ValueOf(&run).Elem()); err == nil {
			t.Errorf("%s: got %d, want an error", text, run.Seq)
		}
	}
}

// An ID of another system may be larger than a float64 can hold.
func TestNumbersInFreeDataStayAsTheyAre(t *testing.T) {
	const free = `{"big":9223372036854775807,"low":-9223372036854775808,"deep":[{"id":9007199254740993}],"part":1.10,"text":"1"}`
	check := func(name string, got map[string]any) {
		t.Helper()
		text, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var a, b map[string]json.RawMessage
		if json.Unmarshal(text, &a) != nil || json.Unmarshal([]byte(free), &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%s: got %s, want %s", name, text, free)
		}
		if number, ok := got["big"].(json.Number); !ok || number.String() != "9223372036854775807" {
			t.Errorf("%s: got a %T", name, got["big"])
		}
	}
	client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"id":"a","metadata":`+free+`}`) })
	ask, err := client.Asks.Get(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	check("metadata", ask.Metadata)

	payload := `{"type":"x","data":` + strings.TrimSuffix(free, "}") + `,"ask":{"id":"a","metadata":` + free + `}}}`
	event, err := webhookOf(t).Verify([]byte(payload), signedNow(payload))
	if err != nil {
		t.Fatal(err)
	}
	check("metadata of an event", event.Ask.Metadata)
	delete(event.Data, "ask")
	check("data of an event", event.Data)
}

// A raw answer keeps its numbers too, and is still an error when it is no JSON, also when it only starts like some.
func TestNumbersInARawAnswerStayAsTheyAre(t *testing.T) {
	for body, want := range map[string]any{
		`{"big":9223372036854775807,"list":[1.10]}`: map[string]any{"big": json.Number("9223372036854775807"), "list": []any{json.Number("1.10")}},
		`9007199254740993`:                          json.Number("9007199254740993"),
		`null`:                                      nil,
	} {
		client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
		response, err := client.Request(t.Context(), http.MethodGet, "/v1/posts/p", nil)
		if err != nil || !reflect.DeepEqual(response.JSON, want) {
			t.Errorf("%s: got %+v, %v", body, response, err)
		}
	}
	for _, body := range []string{`{"id":"p"} and more`, `{"id":"p"}{}`, `{"id":`, `<html>`} {
		client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
		_, err := client.Request(t.Context(), http.MethodGet, "/v1/posts/p", nil)
		wantAPIError(t, err, "http_200")
	}
}

func TestALongRetryAfterIsLeftToTheCaller(t *testing.T) {
	for _, digits := range []string{"11", "9999999999999999", strings.Repeat("9", 400)} {
		var requests atomic.Int32
		client := clientOf(t, func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.Header().Set("Retry-After", digits)
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		err := second(client.Posts.Get(t.Context(), "p"))
		wantAPIError(t, err, "http_503")
		if requests.Load() != 1 {
			t.Errorf("%.20s: %d requests, want 1", digits, requests.Load())
		}
	}
}
