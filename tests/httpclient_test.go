package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
)

func TestGetSendsUserAgentAndAccept(t *testing.T) {
	var got http.Header
	client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req.Header.Clone()
		return response(req, http.StatusOK, nil, []byte("ok")), nil
	}))
	body, err := client.Get(context.Background(), "https://example.test/feed", "application/json")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(body) != "ok" {
		t.Errorf("body = %q, want %q", body, "ok")
	}
	if ua := got.Get("User-Agent"); ua != "dedisrvqry (https://github.com/InqiMe/dedisrvqry)" {
		t.Errorf("User-Agent = %q", ua)
	}
	if accept := got.Get("Accept"); accept != "application/json" {
		t.Errorf("Accept = %q", accept)
	}
}

func TestGetStatusErrors(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		retryAfter string
		want       time.Duration
	}{
		{"not found, no Retry-After", http.StatusNotFound, "", 0},
		{"too many requests, seconds", http.StatusTooManyRequests, "120", 2 * time.Minute},
		{"unavailable, HTTP date", http.StatusServiceUnavailable, "Sat, 01 Jan 2000 00:02:00 GMT", 2 * time.Minute},
		{"unavailable, date in the past", http.StatusServiceUnavailable, "Fri, 31 Dec 1999 23:00:00 GMT", 0},
		{"seconds too large for a duration", http.StatusTooManyRequests, "9999999999999", 0},
		{"malformed Retry-After", http.StatusTooManyRequests, "soon", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Inside the bubble the clock starts at 2000-01-01 00:00:00 UTC, so an HTTP date has a known distance.
			synctest.Test(t, func(t *testing.T) {
				client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					header := http.Header{}
					if c.retryAfter != "" {
						header.Set("Retry-After", c.retryAfter)
					}
					return response(req, c.status, header, nil), nil
				}))
				_, err := client.Get(context.Background(), "https://example.test/feed", "application/json")
				var statusErr *httpclient.StatusError
				if !errors.As(err, &statusErr) {
					t.Fatalf("error = %v, want a *httpclient.StatusError", err)
				}
				if statusErr.StatusCode != c.status {
					t.Errorf("StatusCode = %d, want %d", statusErr.StatusCode, c.status)
				}
				if statusErr.RetryAfter != c.want {
					t.Errorf("RetryAfter = %v, want %v", statusErr.RetryAfter, c.want)
				}
			})
		})
	}
}

// TestGetRedirects answers the first request with a redirect and counts the requests that go out. The error is compared
// whole, so it holds nothing of the Location, which a server wrote.
func TestGetRedirects(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		location  string
		wantError string
	}{
		{"moved within the host", http.StatusMovedPermanently, "/moved",
			"GET https://example.test/feed: 301 Moved Permanently"},
		{"to another host", http.StatusFound, "https://other.test/feed",
			"GET https://example.test/feed: 302 Found"},
		{"with a query and a password", http.StatusPermanentRedirect, "https://bob:secret@example.test/check?token=secret",
			"GET https://example.test/feed: 308 Permanent Redirect"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent := 0
			client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				sent++
				if sent > 1 {
					return response(req, http.StatusOK, nil, []byte("ok")), nil
				}
				return response(req, c.status, http.Header{"Location": {c.location}}, nil), nil
			}))
			_, err := client.Get(context.Background(), "https://example.test/feed", "application/json")
			var statusErr *httpclient.StatusError
			if !errors.As(err, &statusErr) || statusErr.StatusCode != c.status || err.Error() != c.wantError {
				t.Errorf("error = %v, want the *httpclient.StatusError %q", err, c.wantError)
			}
			if sent != 1 {
				t.Errorf("%d requests went out, want 1", sent)
			}
		})
	}
}

// zeros is an endless reader of zero bytes, so a large body costs the test no memory of its own.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestGetBodyCap(t *testing.T) {
	cases := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{"exactly the cap", httpclient.MaxBodyBytes, false},
		{"one byte over the cap", httpclient.MaxBodyBytes + 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp := response(req, http.StatusOK, nil, nil)
				resp.Body = io.NopCloser(io.LimitReader(zeros{}, c.size))
				return resp, nil
			}))
			body, err := client.Get(context.Background(), "https://reader:secret@example.test/feed", "application/json")
			if c.wantErr {
				if !errors.Is(err, httpclient.ErrBodyTooLarge) {
					t.Fatalf("error = %v, want ErrBodyTooLarge", err)
				}
				if strings.Contains(err.Error(), "secret") {
					t.Errorf("error = %v, want the password masked", err)
				}
				return
			}
			if err != nil || int64(len(body)) != c.size {
				t.Fatalf("got %d bytes and error %v, want %d bytes", len(body), err, c.size)
			}
		})
	}
}

// The texts of Get's errors end up in the log and in the health answer, which anybody can read.
func TestGetErrorsMaskThePassword(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   io.Reader
	}{
		{"a status error", http.StatusNotFound, strings.NewReader("")},
		{"a body that is cut off", http.StatusOK, iotest.ErrReader(io.ErrUnexpectedEOF)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp := response(req, c.status, nil, nil)
				resp.Body = io.NopCloser(c.body)
				return resp, nil
			}))
			_, err := client.Get(context.Background(), "https://reader:secret@example.test/feed", "application/json")
			if err == nil || !strings.Contains(err.Error(), "https://reader:xxxxx@example.test/feed") {
				t.Errorf("error = %v, want one with the address and its password masked", err)
			}
		})
	}
}

// TestLogRequests compares the whole line that a request leaves, so that a header or a body that somebody adds to it
// later fails the test. The fake answers after two seconds, which a line written before the answer can't know.
func TestLogRequests(t *testing.T) {
	const (
		feed  = "https://example.test/feed?page=2"
		agent = "dedisrvqry (https://github.com/InqiMe/dedisrvqry)"
	)
	reset := errors.New("connection reset")
	cases := []struct {
		name      string
		url       string
		sentAs    string // When not empty, it replaces the client's User-Agent before the request reaches the log.
		status    int    // The status that the fake answers, or 0 when it returns an error.
		wantURL   string
		wantAgent string
	}{
		{name: "answered", url: feed, status: http.StatusOK, wantURL: feed, wantAgent: agent},
		{name: "unavailable", url: feed, status: http.StatusServiceUnavailable, wantURL: feed, wantAgent: agent},
		{name: "no answer", url: feed, wantURL: feed, wantAgent: agent},
		{name: "sent under another name", url: feed, sentAs: "another-program/1.0", status: http.StatusOK,
			wantURL: feed, wantAgent: "another-program/1.0"},
		{name: "a password in the address", url: "https://reader:secret@example.test/feed", status: http.StatusOK,
			wantURL: "https://reader:xxxxx@example.test/feed", wantAgent: agent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log bytes.Buffer
				logged := httpclient.LogRequests(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					time.Sleep(2 * time.Second)
					if c.status == 0 {
						return nil, reset
					}
					return response(req, c.status, nil, []byte("ok")), nil
				}), slog.New(slog.NewJSONHandler(&log, nil)))
				client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					if c.sentAs != "" {
						req = req.Clone(req.Context())
						req.Header.Set("User-Agent", c.sentAs)
					}
					return logged.RoundTrip(req)
				}))
				body, err := client.Get(context.Background(), c.url, "application/json")
				switch {
				case c.status == http.StatusOK && (err != nil || string(body) != "ok"):
					t.Errorf("the caller got %q and the error %v, want the answer", body, err)
				case c.status == 0 && !errors.Is(err, reset):
					t.Errorf("the caller got the error %v, want %v", err, reset)
				}

				want := map[string]any{"level": "INFO", "msg": "request", "url": c.wantURL, "user_agent": c.wantAgent,
					"duration": float64(2 * time.Second)}
				if c.status == 0 {
					want["error"] = reset.Error()
				} else {
					want["status"] = float64(c.status)
				}
				// Unmarshal also fails on no line and on two.
				var line map[string]any
				if err := json.Unmarshal(log.Bytes(), &line); err != nil {
					t.Fatalf("the log %q is not one line: %v", log.String(), err)
				}
				delete(line, "time")
				if !maps.Equal(line, want) {
					t.Errorf("the line holds %v, want %v", line, want)
				}
			})
		})
	}
}
