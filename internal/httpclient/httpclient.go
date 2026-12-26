// Package httpclient asks a provider for a feed, or GitHub for the CPU table, with care: under a User-Agent of its own,
// with a limit on the time and on the size of the answer, and without following a redirect. It can write each request to
// a log.
package httpclient

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"time"
)

// The User-Agent names this project and its public repository, where a provider can find out what the program does and
// reach the people behind it.
const userAgent = "dedisrvqry (https://github.com/InqiMe/dedisrvqry)"

// The largest feed that was looked at is over 10 MB, and the cap leaves room above it.
const MaxBodyBytes = 32 << 20

// The client fails rather than truncate, because a silently truncated feed would look like a complete one.
var ErrBodyTooLarge = fmt.Errorf("response body larger than %d bytes", MaxBodyBytes)

type Client struct {
	http *http.Client
}

// New returns a client that sends its requests through transport. The service passes http.DefaultTransport wrapped in
// LogRequests, and that transport asks for gzip and decodes it on the way. Tests pass a fake.
func New(transport http.RoundTripper) *Client {
	return &Client{http: &http.Client{Transport: transport, Timeout: 2 * time.Minute, CheckRedirect: followNone}}
}

// followNone makes a redirect the last answer of a request, so that it is a StatusError like a 404. A feed that has
// moved is something a person should look at, and even an address on the same host can be one that the host's
// robots.txt forbids. The error then holds nothing of the server's Location. Only a Location that Go can't parse fails
// before this function is asked, and Go quotes it.
func followNone(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

type StatusError struct {
	URL        string
	StatusCode int
	RetryAfter time.Duration // The delay the server asked for in Retry-After, or 0 when it asked for none.
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("GET %s: %d %s", e.URL, e.StatusCode, http.StatusText(e.StatusCode))
}

func (c *Client) Get(ctx context.Context, url, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	// The errors end up in the log and in the health answer, which anybody can read, so they show the address as the log
	// of requests does.
	address := req.URL.Redacted()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &StatusError{
			URL:        address,
			StatusCode: resp.StatusCode,
			RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now()),
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", address, err)
	}
	if len(body) > MaxBodyBytes {
		return nil, fmt.Errorf("GET %s: %w", address, ErrBodyTooLarge)
	}
	return body, nil
}

// Larger numbers of seconds overflow time.Duration.
const maxRetryAfterSeconds = math.MaxInt64 / int64(time.Second)

// A Retry-After value is either seconds or an HTTP date. A missing, malformed, past or out-of-range value gives 0,
// which means the server asked for no delay.
func retryAfter(value string, now time.Time) time.Duration {
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 && seconds <= maxRetryAfterSeconds {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}
