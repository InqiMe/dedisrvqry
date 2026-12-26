package httpclient

import (
	"log/slog"
	"net/http"
	"time"
)

// LogRequests returns a transport that passes each request on to next and then writes one line about it to logger. The
// line holds the address, the User-Agent, the status or the error, and the time until the response headers, or until
// the error when there are none, so a request went out that long before the line was written.
//
// No other header and no body is logged, because either can hold a token. A password in the address is masked, but a
// key in its query is logged as it is.
func LogRequests(next http.RoundTripper, logger *slog.Logger) http.RoundTripper {
	return requestLog{next: next, logger: logger}
}

type requestLog struct {
	next   http.RoundTripper
	logger *slog.Logger
}

func (l requestLog) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := l.next.RoundTrip(req)
	outcome := slog.Any("error", err)
	if err == nil {
		outcome = slog.Int("status", resp.StatusCode)
	}
	l.logger.LogAttrs(req.Context(), slog.LevelInfo, "request",
		slog.String("url", req.URL.Redacted()),
		slog.String("user_agent", req.Header.Get("User-Agent")),
		outcome,
		slog.Duration("duration", time.Since(start)))
	return resp, err
}
