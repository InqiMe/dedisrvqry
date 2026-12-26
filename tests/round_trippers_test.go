package tests

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(req *http.Request, status int, header http.Header, body []byte) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}
}

// fixtureTransport answers each request with the file in dir that is named like the URL's last path segment. A test can
// override a URL's status or body. The recording's replay mode points dir at the full recording of one source at a time.
type fixtureTransport struct {
	dir    string
	status map[string]int
	body   map[string][]byte

	mu       sync.Mutex
	requests map[string]int
}

func newFixtureTransport(dir string) *fixtureTransport {
	return &fixtureTransport{
		dir:      dir,
		status:   map[string]int{},
		body:     map[string][]byte{},
		requests: map[string]int{},
	}
}

func (f *fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	url := req.URL.String()
	f.mu.Lock()
	f.requests[url]++
	f.mu.Unlock()
	if status, ok := f.status[url]; ok {
		return response(req, status, nil, nil), nil
	}
	if body, ok := f.body[url]; ok {
		return response(req, http.StatusOK, nil, body), nil
	}
	file := filepath.Join(f.dir, path.Base(req.URL.Path))
	body, err := os.ReadFile(file)
	if err != nil {
		if status, ok := recordedStatus(file + ".headers"); ok {
			return response(req, status, nil, nil), nil
		}
		return nil, fmt.Errorf("no file for %s: %w", url, err)
	}
	return response(req, http.StatusOK, nil, body), nil
}

// recordedStatus reads the status code from a headers file that the recording saved for an answer without a body. Its
// second line reads like "HTTP/1.1 404 Not Found".
func recordedStatus(file string) (int, bool) {
	headers, err := os.ReadFile(file)
	if err != nil {
		return 0, false
	}
	lines := strings.SplitN(string(headers), "\n", 3)
	if len(lines) < 2 {
		return 0, false
	}
	for _, field := range strings.Fields(lines[1]) {
		if status, err := strconv.Atoi(field); err == nil {
			// A 2xx answer has a body file, so a missing one is a broken recording and not an answer to replay.
			return status, status < 200 || status > 299
		}
	}
	return 0, false
}

func (f *fixtureTransport) count(url string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[url]
}

// recordingTransport passes requests on and keeps every 2xx response's body by source and URL. When writeDir is set,
// it also saves each body and its headers under writeDir/<source>/<name>, named by the URL's last path segment. A
// response outside 2xx is saved as the headers file alone, with no body file, so that a replay can answer with its
// status. A redirect is an error, so a feed that has moved stops the recording. The headers file's first line says
// whether Go's transport decompressed the body, because the transport then removes Content-Encoding.
type recordingTransport struct {
	next     http.RoundTripper
	writeDir string

	mu     sync.Mutex
	source string
	// recorded holds the bodies by source name, then URL.
	recorded map[string]map[string][]byte
	// refused holds the URLs that answered with a status outside 2xx.
	refused map[string]bool
	// madeUp holds the URLs that notFoundForRecorded answered with a 404 of its own.
	madeUp map[string]bool
}

func newRecordingTransport(next http.RoundTripper, writeDir string) *recordingTransport {
	return &recordingTransport{next: next, writeDir: writeDir, recorded: map[string]map[string][]byte{}, refused: map[string]bool{},
		madeUp: map[string]bool{}}
}

func (r *recordingTransport) setSource(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.source = name
}

// has reports whether the recorder has seen url answered, with a 2xx status or without, so that no URL is requested
// twice.
func (r *recordingTransport) has(url string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refused[url] {
		return true
	}
	for _, bodies := range r.recorded {
		if _, ok := bodies[url]; ok {
			return true
		}
	}
	return false
}

// bodies returns a copy of the bodies recorded for one source.
func (r *recordingTransport) bodies(sourceName string) map[string][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.recorded[sourceName])
}

// markMadeUp remembers that notFoundForRecorded answered url with a 404 of its own.
func (r *recordingTransport) markMadeUp(url string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.madeUp[url] = true
}

// wasMadeUp reports whether notFoundForRecorded answered url with a 404 of its own, as opposed to the provider's 404.
func (r *recordingTransport) wasMadeUp(url string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.madeUp[url]
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.next.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %d redirect to %q; the feed has moved", req.URL, resp.StatusCode,
			resp.Header.Get("Location"))
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.refused[req.URL.String()] = true
		if err := r.writeHeaders(req, resp); err != nil {
			resp.Body.Close()
			return nil, err
		}
		return resp, nil
	}
	// The client's cap applies here too, so that a runaway response never fills the memory or the disk.
	body, err := io.ReadAll(io.LimitReader(resp.Body, httpclient.MaxBodyBytes+1))
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if len(body) > httpclient.MaxBodyBytes {
		return nil, fmt.Errorf("GET %s: %w", req.URL, httpclient.ErrBodyTooLarge)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recorded[r.source] == nil {
		r.recorded[r.source] = map[string][]byte{}
	}
	r.recorded[r.source][req.URL.String()] = body
	if r.writeDir == "" {
		return resp, nil
	}
	if err := r.writeHeaders(req, resp); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(r.writeDir, r.source, path.Base(req.URL.Path)), body, 0o644); err != nil {
		return nil, err
	}
	return resp, nil
}

// writeHeaders saves the response's headers under writeDir/<source>/<name>.headers. The caller holds the lock.
func (r *recordingTransport) writeHeaders(req *http.Request, resp *http.Response) error {
	if r.writeDir == "" {
		return nil
	}
	dir := filepath.Join(r.writeDir, r.source)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var headers bytes.Buffer
	fmt.Fprintf(&headers, "# transport decompressed gzip: %v\n%s %d %s\n", resp.Uncompressed, resp.Proto,
		resp.StatusCode, http.StatusText(resp.StatusCode))
	// Cookies are dropped so that no session identifier lands on disk.
	kept := resp.Header.Clone()
	kept.Del("Set-Cookie")
	if err := kept.Write(&headers); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, path.Base(req.URL.Path)+".headers"), headers.Bytes(), 0o644)
}

// notFoundForRecorded answers 404 for every URL the recorder has already seen answer and passes other requests on, so a
// source with a fallback fetches and records it. The 404 never reaches the recorder's files, and the recorder
// remembers the URLs it was made for, so that a 404 from the provider is told apart from it.
type notFoundForRecorded struct {
	recorder *recordingTransport
}

func (n notFoundForRecorded) RoundTrip(req *http.Request) (*http.Response, error) {
	if n.recorder.has(req.URL.String()) {
		n.recorder.markMadeUp(req.URL.String())
		return response(req, http.StatusNotFound, nil, nil), nil
	}
	return n.recorder.RoundTrip(req)
}
