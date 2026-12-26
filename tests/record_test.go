package tests

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/cpumatch"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/auction"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/dedicated"
)

var (
	record = flag.Bool("record", false,
		"fetch every source once, live, and derive the fixtures and CPU name lists; deletes the source's files under "+
			"testdata/raw first, and deletes files in testdata/<source> that the trim does not produce")
	retrim = flag.Bool("retrim", false,
		"derive the fixtures and CPU name lists again from testdata/raw, without fetching; deletes files in "+
			"testdata/<source> that the trim does not produce")
)

// sourceNamePattern limits source names to what is safe to use as a directory name, because the recording deletes
// files under testdata/raw/<source> and testdata/<source>.
var sourceNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// validSourceName reports whether name can be a source's directory name. The names "raw" and "cpu-names" are taken
// by the recording's own directories under testdata.
func validSourceName(name string) bool {
	return sourceNamePattern.MatchString(name) && name != "raw" && name != "cpu-names"
}

// TestRecord runs every source in source.All, and right after each, the same source again with every recorded URL
// answering 404, so a fallback is fetched a moment after the feed it stands in for, without the recording knowing which
// source has one. A source without a fallback ends that pass with the recorded URL's 404; any other error there, such
// as a failed fetch of the auction's Markdown twin, fails the recording, and so does a fallback without a valid offer.
// From the valid offers of each source's first pass it writes the CPU name list and the trimmed fixtures. With -record
// the requests go to the network and the full responses are saved; with -retrim they are answered from those saved
// responses, so a parser or trim fix never needs a second fetch.
//
// The recording owns the directories it writes. -record deletes a source's files under testdata/raw before it fetches
// the source, so a failed recording leaves no old raw files for that source. In both modes, the files in
// testdata/<source> that the trim does not produce are deleted, so nothing else may live there.
//
// The committed files in testdata/<source> are made up. What a run writes over them is the providers' own lists, so it
// is not committed.
func TestRecord(t *testing.T) {
	if !*record && !*retrim {
		t.Skip("run with -record, which asks the providers once, or with -retrim to derive again from testdata/raw")
	}
	if *record && *retrim {
		t.Fatal("-record and -retrim exclude each other: one fetches, the other replays")
	}
	sources := source.All(nil, slog.New(slog.DiscardHandler))
	for _, s := range sources {
		if !validSourceName(s.Name()) {
			t.Fatalf("source name %q cannot be a directory name", s.Name())
		}
	}
	// The full responses are git-ignored: they are large, and only the trimmed fixtures belong in the repository.
	raw := filepath.Join("testdata", "raw")
	var next http.RoundTripper = http.DefaultTransport
	writeDir := raw
	var replay *fixtureTransport
	if !*record {
		replay = newFixtureTransport(raw)
		next = replay
		writeDir = ""
	}
	capture := newRecordingTransport(next, writeDir)
	firstSources := source.All(httpclient.New(capture), slog.New(slog.DiscardHandler))
	fallbackSources := source.All(httpclient.New(notFoundForRecorded{recorder: capture}), slog.New(slog.DiscardHandler))
	for i, s := range sources {
		if *record && i > 0 {
			time.Sleep(2 * time.Second)
		}
		capture.setSource(s.Name())
		if replay != nil {
			replay.dir = filepath.Join(raw, s.Name())
		} else if err := os.RemoveAll(filepath.Join(raw, s.Name())); err != nil {
			t.Fatal(err)
		}
		result := runPasses(context.Background(), firstSources[i], fallbackSources[i], capture)
		// A replayed 429 or 5xx asks nothing of any host, so only a live recording stops.
		if *record && result.Overload != nil {
			t.Fatalf("%s: %d from %s, Retry-After %v; stopping so that the host is left alone",
				s.Name(), result.Overload.StatusCode, result.Overload.URL, result.Overload.RetryAfter)
		}
		switch result.Outcome {
		case outcomeUnset:
			t.Fatalf("%s: the passes gave no outcome", s.Name())
		case firstPassFailed:
			t.Errorf("%s: %v", s.Name(), result.Err)
			continue
		case fallbackPassFailed:
			t.Errorf("%s, fallback pass: %v", s.Name(), result.Err)
			continue
		case withoutFallback:
			t.Logf("%s: no fallback", s.Name())
		}
		valid := validOffers(t, s.Name(), result.Offers)
		if !offer.AnyValid(result.Offers) {
			t.Errorf("%s: no recorded offer passes offer.Validate", s.Name())
			continue
		}
		trimmed, err := s.Trim(capture.bodies(s.Name()), keepByShape(valid, 20))
		if err != nil {
			t.Errorf("%s: trim: %v", s.Name(), err)
			continue
		}
		writeCPUNameList(t, s.Name(), valid)
		writeFixtures(t, s.Name(), trimmed)
	}
	fixtureTotal := 0
	for _, s := range sources {
		fixtureTotal += fixtureBytes(t, s.Name())
	}
	if fixtureTotal > maxFixtureTotalBytes {
		t.Errorf("the fixtures of all sources hold %d bytes, over the limit of %d", fixtureTotal, maxFixtureTotalBytes)
	}
}

const (
	maxFixtureBytes      = 20 << 10
	maxFixtureTotalBytes = 200 << 10
)

// passOutcome says how a source's two passes ended.
type passOutcome int

const (
	// outcomeUnset is the zero value, so that a result nobody filled in cannot pass for a success.
	outcomeUnset passOutcome = iota
	// fallbackRecorded means that both passes succeeded, so the source has a fallback and it works.
	fallbackRecorded
	// withoutFallback means that the first pass succeeded and the second ended on the 404 that was made up for it.
	withoutFallback
	firstPassFailed
	// fallbackPassFailed means that the second pass failed for a reason other than the made-up 404.
	fallbackPassFailed
)

// passResult is what the two passes of one source gave. Overload is set when a pass failed with a status that asks
// for the host to be left alone, whatever the outcome says.
type passResult struct {
	Offers   []offer.Offer
	Outcome  passOutcome
	Err      error
	Overload *httpclient.StatusError
}

// runPasses fetches the source, then fetches it again through fallback, whose client answers 404 for every URL that
// the recorder has seen.
func runPasses(ctx context.Context, first, fallback source.Source, capture *recordingTransport) passResult {
	offers, err := first.Fetch(ctx)
	if err != nil {
		return passResult{Outcome: firstPassFailed, Err: err, Overload: overloadStatus(err)}
	}
	// A source returns its fallback's offers also when none of them is valid, since the collector is what refuses them.
	fallbackOffers, err := fallback.Fetch(ctx)
	if err == nil && !offer.AnyValid(fallbackOffers) {
		err = errors.New("the fallback has no valid offer")
	}
	if err != nil {
		if isRecordedNotFound(err, capture) {
			return passResult{Offers: offers, Outcome: withoutFallback}
		}
		return passResult{Offers: offers, Outcome: fallbackPassFailed, Err: err, Overload: overloadStatus(err)}
	}
	return passResult{Offers: offers, Outcome: fallbackRecorded}
}

// overloadStatus returns the status error in err when it is 429 or a 5xx status. Two sources share a host, so the
// recording stops there instead of going on to the next source.
func overloadStatus(err error) *httpclient.StatusError {
	var status *httpclient.StatusError
	if errors.As(err, &status) && (status.StatusCode == http.StatusTooManyRequests || status.StatusCode >= 500) {
		return status
	}
	return nil
}

// writeFixtures writes the trimmed responses of one source under testdata/<source>/ and removes the files there that
// the trim no longer produces, so that a fixture from an earlier recording cannot outlive its source's feed.
func writeFixtures(t *testing.T, sourceName string, trimmed map[string][]byte) {
	t.Helper()
	dir := filepath.Join("testdata", sourceName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	written := map[string]bool{}
	for url, body := range trimmed {
		name := path.Base(url)
		written[name] = true
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d bytes", filepath.Join(dir, name), len(body))
		if len(body) > maxFixtureBytes {
			t.Errorf("%s: the fixture holds %d bytes, over the limit of %d", filepath.Join(dir, name), len(body), maxFixtureBytes)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !written[e.Name()] {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: removed, the trim no longer produces it", filepath.Join(dir, e.Name()))
		}
	}
}

// fixtureBytes returns the size of all files under testdata/<source>/, or 0 when the directory does not exist.
func fixtureBytes(t *testing.T, sourceName string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("testdata", sourceName))
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += int(info.Size())
	}
	return total
}

// isRecordedNotFound reports whether err is the 404 that notFoundForRecorded made up for a URL the recorder had already
// seen answer, which is how a source without a fallback ends its fallback pass. A 404 from the provider is not.
func isRecordedNotFound(err error, recorder *recordingTransport) bool {
	var status *httpclient.StatusError
	return errors.As(err, &status) && status.StatusCode == http.StatusNotFound && recorder.wasMadeUp(status.URL)
}

// validOffers returns the offers that pass offer.Validate, and logs how many of the source's offers fail it, with the
// first five reasons. The collector drops invalid offers, so the CPU name lists and the fixtures keep only valid ones:
// a fixture that kept an invalid offer would fail its tests for a reason that is not a parser's.
func validOffers(t *testing.T, sourceName string, offers []offer.Offer) []offer.Offer {
	t.Helper()
	var valid []offer.Offer
	var reasons []string
	for _, o := range offers {
		if err := o.Validate(); err != nil {
			reasons = append(reasons, err.Error())
			continue
		}
		valid = append(valid, o)
	}
	t.Logf("%s: %d offers, %d fail offer.Validate", sourceName, len(offers), len(reasons))
	for _, reason := range reasons[:min(5, len(reasons))] {
		t.Logf("%s: invalid: %s", sourceName, reason)
	}
	return valid
}

// keepByShape picks the first offer of every distinct shape, up to limit offers, so that a fixture covers each kind of
// offer once. It expects only valid offers.
func keepByShape(offers []offer.Offer, limit int) map[string]bool {
	keep := map[string]bool{}
	seen := map[string]bool{}
	for _, o := range offers {
		if len(keep) == limit {
			break
		}
		shape := offerShape(o)
		if seen[shape] {
			continue
		}
		seen[shape] = true
		keep[o.ID] = true
	}
	return keep
}

// offerShape names the family rule that matches the CPU name, the sockets, the disk kinds, whether a setup fee is
// stated, and whether the offer is available.
func offerShape(o offer.Offer) string {
	r := cpumatch.Normalize(o.CPU.Name)
	family := r.Family
	if family == "" {
		family = "none"
	}
	sockets := collect.Sockets(o)
	var kinds []string
	for _, d := range o.Disks {
		kinds = append(kinds, string(d.Kind))
	}
	slices.Sort(kinds)
	kinds = slices.Compact(kinds)
	return fmt.Sprintf("%s|%d|%s|%v|%v", family, sockets, strings.Join(kinds, "+"),
		o.SetupFee != nil, o.Availability.Available)
}

// writeCPUNameList writes testdata/cpu-names/<source>.txt: one line per distinct CPU name and socket count, with the
// stated cores and threads where the source states them. It leaves out how many offers carry a name, because no test
// needs that and it is the provider's stock. Two offers with one CPU name and socket count that state different counts
// fail the test, since one line can hold only one pair.
func writeCPUNameList(t *testing.T, sourceName string, offers []offer.Offer) {
	t.Helper()
	type line struct {
		name    string
		sockets int
		stated  *offer.CPUCounts
	}
	lines := map[string]line{}
	for _, o := range offers {
		if strings.ContainsAny(o.CPU.Name, "\t\n\r") {
			t.Errorf("%s: the CPU name %q holds a tab or a line break, which the list format cannot carry", sourceName, o.CPU.Name)
		}
		sockets := collect.Sockets(o)
		key := fmt.Sprintf("%s\x00%d", o.CPU.Name, sockets)
		l, listed := lines[key]
		if !listed {
			lines[key] = line{name: o.CPU.Name, sockets: sockets, stated: o.CPU.Stated}
		} else if (l.stated == nil) != (o.CPU.Stated == nil) || (l.stated != nil && *l.stated != *o.CPU.Stated) {
			t.Errorf("%s: offers with CPU %q and %d sockets state different counts", sourceName, o.CPU.Name, sockets)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s: the distinct CPU names of the recording of %s.\n", sourceName, recordedOn(t, sourceName))
	b.WriteString("# Columns: sockets, CPU name, and the stated cores and threads where the source has them.\n")
	for _, key := range slices.Sorted(maps.Keys(lines)) {
		l := lines[key]
		fmt.Fprintf(&b, "%d\t%s", l.sockets, l.name)
		if l.stated != nil {
			fmt.Fprintf(&b, "\t%d\t%d", l.stated.Cores, l.stated.Threads)
		}
		b.WriteString("\n")
	}
	file := filepath.Join("testdata", "cpu-names", sourceName+".txt")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// recordedOn returns the date of the source's full recording, from the earliest modification time of its files under
// testdata/raw, so that a list derived again with -retrim carries the date of the recording, not of the replay.
func recordedOn(t *testing.T, sourceName string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("testdata", "raw", sourceName))
	if err != nil {
		t.Fatal(err)
	}
	var first time.Time
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if first.IsZero() || info.ModTime().Before(first) {
			first = info.ModTime()
		}
	}
	if first.IsZero() {
		t.Fatalf("no recording under testdata/raw/%s", sourceName)
	}
	return first.UTC().Format("2006-01-02")
}

func TestRecordingTransport(t *testing.T) {
	const url = "https://provider.example/feed/data.json"
	cases := []struct {
		name         string
		status       int
		header       http.Header
		body         func() io.Reader
		wantTooLarge bool
		wantRedirect bool
	}{
		{
			name:   "a small body with a cookie",
			status: http.StatusOK,
			header: http.Header{"Set-Cookie": {"session=secret"}, "X-Other": {"kept"}},
			body:   func() io.Reader { return strings.NewReader("body") },
		},
		{
			name:         "a body over the cap",
			status:       http.StatusOK,
			body:         func() io.Reader { return io.LimitReader(zeros{}, httpclient.MaxBodyBytes+1) },
			wantTooLarge: true,
		},
		{
			name:         "a redirect",
			status:       http.StatusMovedPermanently,
			header:       http.Header{"Location": {"https://provider.example/new/data.json"}},
			body:         func() io.Reader { return strings.NewReader("") },
			wantRedirect: true,
		},
		{
			name:   "a 404",
			status: http.StatusNotFound,
			header: http.Header{"X-Other": {"kept"}},
			body:   func() io.Reader { return strings.NewReader("") },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			next := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp := response(req, c.status, c.header, nil)
				resp.Body = io.NopCloser(c.body())
				return resp, nil
			})
			recorder := newRecordingTransport(next, dir)
			recorder.setSource("src")
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := recorder.RoundTrip(req)
			sourceDir := filepath.Join(dir, "src")
			switch {
			case c.wantTooLarge:
				if !errors.Is(err, httpclient.ErrBodyTooLarge) {
					t.Fatalf("error = %v, want ErrBodyTooLarge", err)
				}
				if _, err := os.Stat(sourceDir); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the source directory exists after an over-cap body: %v", err)
				}
			case c.wantRedirect:
				if err == nil || !strings.Contains(err.Error(), "https://provider.example/new/data.json") {
					t.Fatalf("error = %v, want one naming the Location", err)
				}
				if _, err := os.Stat(sourceDir); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the source directory exists after a redirect: %v", err)
				}
			case c.status == http.StatusOK:
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(resp.Body)
				file, _ := os.ReadFile(filepath.Join(sourceDir, "data.json"))
				if string(got) != "body" || string(file) != "body" {
					t.Errorf("client read %q and the file holds %q, want both \"body\"", got, file)
				}
				headers, _ := os.ReadFile(filepath.Join(sourceDir, "data.json.headers"))
				if !strings.Contains(string(headers), "X-Other") || strings.Contains(string(headers), "Set-Cookie") {
					t.Errorf("headers file %q must hold X-Other and no Set-Cookie", headers)
				}
				if resp.Header.Get("Set-Cookie") == "" {
					t.Error("the client no longer sees the Set-Cookie header")
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(sourceDir, "data.json")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("a body file was written for a %d answer: %v", c.status, err)
				}
				if status, ok := recordedStatus(filepath.Join(sourceDir, "data.json.headers")); !ok || status != c.status {
					t.Errorf("recorded status = %d, %v, want %d", status, ok, c.status)
				}
				if !recorder.has(url) || recorder.bodies("src") != nil {
					t.Error("the 404 must count as seen and leave no recorded body")
				}
			}
		})
	}
}

// newPassRecorder returns a recorder over next, with the source's first-pass and fallback-pass clients.
func newPassRecorder(next http.RoundTripper, writeDir string, index int) (first, fallback source.Source, capture *recordingTransport) {
	logger := slog.New(slog.DiscardHandler)
	capture = newRecordingTransport(next, writeDir)
	capture.setSource(source.All(nil, logger)[index].Name())
	first = source.All(httpclient.New(capture), logger)[index]
	fallback = source.All(httpclient.New(notFoundForRecorded{recorder: capture}), logger)[index]
	return first, fallback, capture
}

func TestRunPasses(t *testing.T) {
	const (
		auctionIndex = 0
		lineupIndex  = 1
	)
	cases := []struct {
		name     string
		index    int
		jsonCode int
		mdCode   int
		twinInMB bool // The auction's twin writes its memory in MB, so none of its offers is valid.
		want     passOutcome
		overload int
		counts   map[string]int
	}{
		{"both twins answer", auctionIndex, 0, 0, false, fallbackRecorded, 0,
			map[string]int{auction.JSONURL: 1, auction.MarkdownURL: 1}},
		{"the feed is gone and the twin answers", auctionIndex, 404, 0, false, withoutFallback, 0,
			map[string]int{auction.JSONURL: 1, auction.MarkdownURL: 1}},
		{"the twin is gone in the fallback pass", auctionIndex, 0, 404, false, fallbackPassFailed, 0,
			map[string]int{auction.JSONURL: 1, auction.MarkdownURL: 1}},
		{"the twin has no valid offer in the fallback pass", auctionIndex, 0, 0, true, fallbackPassFailed, 0,
			map[string]int{auction.JSONURL: 1, auction.MarkdownURL: 1}},
		{"the twin is overloaded", auctionIndex, 404, 503, false, firstPassFailed, 503,
			map[string]int{auction.JSONURL: 1, auction.MarkdownURL: 1}},
		{"a source without a fallback", lineupIndex, 0, 0, false, withoutFallback, 0, map[string]int{dedicated.URL: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := source.All(nil, slog.New(slog.DiscardHandler))[c.index].Name()
			transport := newFixtureTransport(filepath.Join("testdata", name))
			if c.jsonCode != 0 {
				transport.status[auction.JSONURL] = c.jsonCode
			}
			if c.mdCode != 0 {
				transport.status[auction.MarkdownURL] = c.mdCode
			}
			if c.twinInMB {
				twin := string(fixture(t, name, "live_data_sb.md"))
				transport.body[auction.MarkdownURL] = []byte(strings.ReplaceAll(twin, " GB DDR", " MB DDR"))
			}
			first, fallback, capture := newPassRecorder(transport, "", c.index)
			result := runPasses(context.Background(), first, fallback, capture)
			if result.Outcome != c.want {
				t.Errorf("outcome = %d (%v), want %d", result.Outcome, result.Err, c.want)
			}
			gotOverload := 0
			if result.Overload != nil {
				gotOverload = result.Overload.StatusCode
			}
			if gotOverload != c.overload {
				t.Errorf("overload status = %d, want %d", gotOverload, c.overload)
			}
			for url, want := range c.counts {
				if got := transport.count(url); got != want {
					t.Errorf("%s was requested %d times, want %d", url, got, want)
				}
			}
		})
	}
}

func TestRunPassesReplaysARefusedAnswer(t *testing.T) {
	dir := t.TempDir()
	live := newFixtureTransport(filepath.Join("testdata", "hetzner-auction"))
	live.status[auction.JSONURL] = http.StatusNotFound
	first, fallback, capture := newPassRecorder(live, dir, 0)
	recorded := runPasses(context.Background(), first, fallback, capture)
	if recorded.Outcome != withoutFallback {
		t.Fatalf("recording outcome = %d (%v), want withoutFallback", recorded.Outcome, recorded.Err)
	}
	replay := newFixtureTransport(filepath.Join(dir, "hetzner-auction"))
	first, fallback, capture = newPassRecorder(replay, "", 0)
	replayed := runPasses(context.Background(), first, fallback, capture)
	if replayed.Outcome != withoutFallback || len(replayed.Offers) != len(recorded.Offers) {
		t.Errorf("replay gave outcome %d with %d offers (%v), want withoutFallback with %d",
			replayed.Outcome, len(replayed.Offers), replayed.Err, len(recorded.Offers))
	}
}

func TestOverloadStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"429", &httpclient.StatusError{StatusCode: 429}, true},
		{"500", &httpclient.StatusError{StatusCode: 500}, true},
		{"503 wrapped", fmt.Errorf("twin: %w", &httpclient.StatusError{StatusCode: 503}), true},
		{"404", &httpclient.StatusError{StatusCode: 404}, false},
		{"410", &httpclient.StatusError{StatusCode: 410}, false},
		{"a transport error", errors.New("connection reset"), false},
	}
	for _, c := range cases {
		if got := overloadStatus(c.err) != nil; got != c.want {
			t.Errorf("%s: overload = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWriteFixturesRemovesOnlyStaleFilesOfItsSource(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, file := range []string{"testdata/s/stale", "testdata/other/keep"} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFixtures(t, "s", map[string][]byte{"https://provider.example/feed/new.json": []byte("new")})
	if _, err := os.Stat("testdata/s/stale"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stale file is still there: %v", err)
	}
	if got, err := os.ReadFile("testdata/s/new.json"); err != nil || string(got) != "new" {
		t.Errorf("new fixture = %q, %v", got, err)
	}
	if got, err := os.ReadFile("testdata/other/keep"); err != nil || string(got) != "old" {
		t.Errorf("another source's file = %q, %v, want it untouched", got, err)
	}
}

func TestSourceNames(t *testing.T) {
	for _, s := range source.All(nil, slog.New(slog.DiscardHandler)) {
		if !validSourceName(s.Name()) {
			t.Errorf("source name %q is refused", s.Name())
		}
	}
	for _, name := range []string{"", ".", "..", "../x", "a/b", "A", "a--b", "-a", "raw", "cpu-names"} {
		if validSourceName(name) {
			t.Errorf("name %q is accepted", name)
		}
	}
}

func TestRecordedStatus(t *testing.T) {
	cases := []struct {
		headers string
		want    int
		wantOK  bool
	}{
		{"# transport decompressed gzip: false\nHTTP/1.1 404 Not Found\n", 404, true},
		{"# transport decompressed gzip: false\nHTTP/1.1 503 Service Unavailable\n", 503, true},
		{"# transport decompressed gzip: false\nHTTP/1.1 200 OK\n", 200, false},
		{"# transport decompressed gzip: false\n", 0, false},
	}
	for _, c := range cases {
		file := filepath.Join(t.TempDir(), "x.headers")
		if err := os.WriteFile(file, []byte(c.headers), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, ok := recordedStatus(file); ok != c.wantOK || (ok && got != c.want) {
			t.Errorf("recordedStatus(%q) = %d, %v, want %d, %v", c.headers, got, ok, c.want, c.wantOK)
		}
	}
}
