package tests

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// bubbleStart is the time at which the clock of a synctest bubble starts.
var bubbleStart = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// scriptedSource answers its n-th fetch, counted from 1, with fetch(ctx, n), and remembers when each fetch began.
type scriptedSource struct {
	name     string
	interval time.Duration
	fetch    func(ctx context.Context, n int) ([]offer.Offer, error)
	starts   []time.Duration
}

func (s *scriptedSource) Name() string            { return s.name }
func (s *scriptedSource) Provider() string        { return s.name + "-provider" }
func (s *scriptedSource) Interval() time.Duration { return s.interval }

func (s *scriptedSource) Fetch(ctx context.Context) ([]offer.Offer, error) {
	s.starts = append(s.starts, time.Since(bubbleStart))
	return s.fetch(ctx, len(s.starts))
}

// outcome is what one fetch of a scriptedSource does.
type outcome func(ctx context.Context) ([]offer.Offer, error)

func gives(offers ...offer.Offer) outcome {
	return func(context.Context) ([]offer.Offer, error) { return offers, nil }
}

func failsWith(err error) outcome {
	return func(context.Context) ([]offer.Offer, error) { return nil, err }
}

// hangs is a fetch that gets no answer, so only the end of its context ends it.
func hangs(ctx context.Context) ([]offer.Offer, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// takesAMinute is a fetch that comes to its outcome a minute after it began.
func takesAMinute(then outcome) outcome {
	return func(ctx context.Context) ([]offer.Offer, error) {
		time.Sleep(time.Minute)
		return then(ctx)
	}
}

// inOrder gives the outcomes one after another, and then the last one again and again.
func inOrder(outcomes ...outcome) func(context.Context, int) ([]offer.Offer, error) {
	return func(ctx context.Context, n int) ([]offer.Offer, error) {
		return outcomes[min(n, len(outcomes))-1](ctx)
	}
}

// listedOffer is a valid offer with a disk, whose CPU is in cpumatchTable.
func listedOffer(id string) offer.Offer {
	return offer.Offer{
		ID:       id,
		CPU:      offer.CPU{Name: "Intel Core i7-6700"},
		RAMGB:    64,
		Disks:    []offer.Disk{{Count: 2, SizeGB: 512, Kind: offer.NVMe}},
		Location: offer.Location{Country: "DE"},
		Price:    offer.Money{AmountMinor: 4000, Currency: offer.EUR},
	}
}

func withoutDisks(id string) offer.Offer {
	o := listedOffer(id)
	o.Disks = nil
	return o
}

func withoutRAM(id string) offer.Offer {
	o := listedOffer(id)
	o.RAMGB = 0
	return o
}

// withUnknownCPU is listedOffer with a processor that cpumatchTable lacks.
func withUnknownCPU(id string) offer.Offer {
	o := listedOffer(id)
	o.CPU.Name = "Intel Atom N2800"
	return o
}

// collectFor runs a collector over the sources for d of the bubble's clock and then stops it. Stopping must not wait for
// a fetch or a backoff, so the clock must not move until Run has returned.
func collectFor(t *testing.T, d time.Duration, logger *slog.Logger,
	sources ...*scriptedSource) (*collect.Collector, *store.Store) {
	t.Helper()
	offers := store.New(matchTable(t))
	collector := collect.New(sources, offers, logger)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		collector.Run(ctx)
	}()
	// The statuses are read while the collector runs, so that the race detector sees a reader beside it.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
				collector.Statuses()
			}
		}
	}()
	time.Sleep(d)
	synctest.Wait()
	select {
	case <-stopped:
		t.Error("Run returned before its context ended")
	default:
	}
	cancelled := time.Now()
	cancel()
	<-stopped
	if waited := time.Since(cancelled); waited != 0 {
		t.Errorf("Run returned %v after its context ended", waited)
	}
	return collector, offers
}

// logRecord holds the fields of the program's log lines that the tests look at.
type logRecord struct {
	Time                              time.Time
	Level, Msg, Source, Reason, Error string
	CPUName                           string    `json:"cpu_name"`
	CPUKey                            string    `json:"cpu_key"`
	NextAttempt                       time.Time `json:"next_attempt"`
	Stack, Panic                      string
	Dropped                           int
	LeftOut                           int `json:"left_out"`
}

// logRecords reads what a slog.JSONHandler has written.
func logRecords(t *testing.T, logged *bytes.Buffer) []logRecord {
	t.Helper()
	var records []logRecord
	for line := range strings.Lines(logged.String()) {
		var record logRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func atMinutes(minutes ...int) []time.Duration {
	at := make([]time.Duration, len(minutes))
	for i, m := range minutes {
		at[i] = time.Duration(m) * time.Minute
	}
	return at
}

// never stands for a zero time in a seenStatus.
const never time.Duration = -1

// seenStatus is what changes in a collect.Status, with its times counted from the start of the bubble, so that two can
// be compared.
type seenStatus struct {
	offers, failures       int
	attempt, success, next time.Duration
	lastError              string
}

func see(s collect.Status) seenStatus {
	since := func(at time.Time) time.Duration {
		if at.IsZero() {
			return never
		}
		return at.Sub(bubbleStart)
	}
	return seenStatus{
		offers:    s.Offers,
		failures:  s.ConsecutiveFailures,
		attempt:   since(s.LastAttempt),
		success:   since(s.LastSuccess),
		next:      since(s.NextAttempt),
		lastError: s.LastError,
	}
}

func TestCollectorWaits(t *testing.T) {
	works := gives(listedOffer("a"))
	broken := failsWith(errors.New("broken"))
	refused := func(status int, retryAfter time.Duration) outcome {
		return failsWith(&httpclient.StatusError{
			URL: "https://example.test/feed", StatusCode: status, RetryAfter: retryAfter,
		})
	}
	cases := []struct {
		name     string
		interval time.Duration
		outcomes []outcome // The last one repeats.
		runsFor  time.Duration
		starts   []time.Duration
	}{
		{"healthy", 10 * time.Minute, []outcome{works}, 30 * time.Minute, atMinutes(0, 10, 20, 30)},
		{"always failing", 10 * time.Minute, []outcome{broken}, 23 * time.Hour,
			atMinutes(0, 10, 30, 70, 150, 310, 630, 990, 1350)},
		{"failing, interval above six hours", 8 * time.Hour, []outcome{broken}, 17 * time.Hour, atMinutes(0, 480, 960)},
		{"a success starts over", 10 * time.Minute, []outcome{broken, broken, works, broken, broken, works},
			70 * time.Minute, atMinutes(0, 10, 30, 40, 50, 70)},
		{"429 with Retry-After of 5 minutes", 10 * time.Minute,
			[]outcome{refused(429, 5*time.Minute)}, 20 * time.Minute, atMinutes(0, 10, 20)},
		{"429 without Retry-After", 10 * time.Minute, []outcome{refused(429, 0)}, 30 * time.Minute, atMinutes(0, 10, 30)},
		{"503 inside another error", 10 * time.Minute, []outcome{failsWith(fmt.Errorf("Markdown twin: %w",
			&httpclient.StatusError{StatusCode: 503, RetryAfter: 2 * time.Hour})), works}, 2 * time.Hour, atMinutes(0, 120)},
		{"a success that takes a minute", 10 * time.Minute, []outcome{takesAMinute(works)}, 13 * time.Minute,
			atMinutes(0, 11)},
		{"503 with Retry-After of 2 hours", 10 * time.Minute,
			[]outcome{broken, broken, refused(503, 2*time.Hour), broken, broken, works}, 180 * time.Minute,
			atMinutes(0, 10, 30, 150, 160, 180)},
		{"404 with Retry-After of 2 hours", 10 * time.Minute, []outcome{refused(404, 2*time.Hour), works},
			10 * time.Minute, atMinutes(0, 10)},
		{"a fetch that never answers", 10 * time.Minute, []outcome{hangs, works}, 12 * time.Minute, atMinutes(0, 12)},
		{"stopped while a fetch hangs", 10 * time.Minute, []outcome{hangs}, time.Minute, atMinutes(0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := &scriptedSource{name: "feed", interval: c.interval, fetch: inOrder(c.outcomes...)}
				collectFor(t, c.runsFor, slog.New(slog.DiscardHandler), source)
				if !slices.Equal(source.starts, c.starts) {
					t.Errorf("fetches began after %v, want %v", source.starts, c.starts)
				}
			})
		})
	}
}

func TestCollectorKeepsLastGoodOffers(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp",
		Source: net.TCPAddrFromAddrPort(netip.MustParseAddrPort("192.0.2.1:50000")),
		Addr:   net.TCPAddrFromAddrPort(netip.MustParseAddrPort("192.0.2.2:443")),
		Err:    errors.New("connection reset by peer"),
	}
	cases := []struct {
		name      string
		second    outcome
		lastError string
		panicked  string // The panic's value, which the log holds beside the stack and LastError doesn't say.
		logged    string // The cause in the log, where it differs from lastError.
	}{
		{name: "an error", second: failsWith(errors.New("broken")), lastError: "broken"},
		{name: "no offers", second: gives(), lastError: "the fetch gave no offers"},
		{name: "no valid offer", second: gives(withoutRAM("x"), withoutRAM("y")),
			lastError: "none of the 2 offers is valid; the first: offer x has no RAM"},
		{name: "a repeated ID", second: gives(listedOffer("a"), listedOffer("a")),
			lastError: `two offers share the ID "a"`},
		{name: "no offer with a disk", second: gives(withoutDisks("x"), withoutDisks("y")),
			lastError: "not one of the 2 offers has a disk"},
		// The only disk is on an offer that isn't served, so it doesn't count.
		{name: "a disk on a dropped offer alone", second: gives(withoutDisks("x"), withoutDisks("y"), withoutRAM("z")),
			lastError: "not one of the 2 offers has a disk"},
		{name: "no processor that the table knows", second: gives(withUnknownCPU("x"), withUnknownCPU("y")),
			lastError: "not one of the 2 offers has a processor that the CPU table knows"},
		{name: "a panic", second: func(context.Context) ([]offer.Offer, error) {
			empty := []offer.Offer{}
			return []offer.Offer{empty[3]}, nil
		}, lastError: "the program failed while it read the feed",
			panicked: "runtime error: index out of range [3] with length 0"},
		{name: "a broken connection", second: failsWith(fmt.Errorf("GET https://example.test/feed: %w", reset)),
			lastError: "the request to the provider failed",
			logged: "GET https://example.test/feed: " +
				"read tcp 192.0.2.1:50000->192.0.2.2:443: connection reset by peer"},
		{name: "a failed request", second: failsWith(&url.Error{Op: "Get",
			URL: "https://example.test/check?token=secret", Err: errors.New("refused")}),
			lastError: "the request to the provider failed",
			logged:    `Get "https://example.test/check?token=secret": refused`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The third fetch gets no answer, so the status stays the one after the second. The collector is stopped a
				// minute into that fetch, so a source that had to wait for it would show.
				flaky := &scriptedSource{name: "flaky", interval: 10 * time.Minute,
					fetch: inOrder(gives(listedOffer("first")), c.second, hangs)}
				steady := &scriptedSource{name: "steady", interval: 10 * time.Minute,
					fetch: inOrder(gives(listedOffer("only")))}
				var logged bytes.Buffer
				collector, offers := collectFor(t, 21*time.Minute, slog.New(slog.NewJSONHandler(&logged, nil)), flaky, steady)

				// The status may say less than the cause, so the log has to hold all of it.
				var warnings, panics []string
				for _, record := range logRecords(t, &logged) {
					if record.Msg == "fetch failed" {
						warnings = append(warnings, fmt.Sprintf("%s %q %v", record.Source, record.Error,
							record.NextAttempt.Sub(bubbleStart)))
					}
					if record.Stack != "" {
						panics = append(panics, record.Panic)
					}
				}
				wantWarning := fmt.Sprintf("flaky %q 20m0s", cmp.Or(c.logged, c.lastError))
				if !slices.Equal(warnings, []string{wantWarning}) {
					t.Errorf("warnings = %q, want %q", warnings, wantWarning)
				}
				var wantPanics []string
				if c.panicked != "" {
					wantPanics = []string{c.panicked}
				}
				if !slices.Equal(panics, wantPanics) {
					t.Errorf("the log lines with a stack name the panics %q, want %q", panics, wantPanics)
				}

				var stored []string
				for _, l := range offers.Query(store.Query{Limit: 10}).Listings {
					stored = append(stored, fmt.Sprintf("%s %s %v", l.Source, l.ID, l.FetchedAt.Sub(bubbleStart)))
				}
				if want := []string{"flaky first 0s", "steady only 20m0s"}; !slices.Equal(stored, want) {
					t.Errorf("the store holds %q, want %q", stored, want)
				}
				want := seenStatus{offers: 1, failures: 1, attempt: 20 * time.Minute, success: 0, next: never,
					lastError: c.lastError}
				if got := see(collector.Statuses()[0]); got != want {
					t.Errorf("status of flaky = %+v, want %+v", got, want)
				}
				// flaky was fetched a third time, and steady kept its schedule beside it.
				for _, source := range []*scriptedSource{flaky, steady} {
					if want := atMinutes(0, 10, 20); !slices.Equal(source.starts, want) {
						t.Errorf("%s was fetched after %v, want %v", source.name, source.starts, want)
					}
				}
			})
		})
	}
}

// TestCollectorStatuses checks what a caller reads from Statuses: every source is there before Run, in the order given,
// a success wipes the failures before it, and the next attempt is named.
func TestCollectorStatuses(t *testing.T) {
	works := gives(listedOffer("a"))
	broken := failsWith(errors.New("broken"))
	busy := failsWith(&httpclient.StatusError{
		URL: "https://example.test/feed", StatusCode: 429, RetryAfter: 30 * time.Minute,
	})
	cases := []struct {
		name     string
		outcomes []outcome
		runsFor  time.Duration // 0 stands for a collector that was never run.
		want     seenStatus
	}{
		{"before Run", []outcome{works}, 0, seenStatus{attempt: never, success: never, next: never}},
		// A feed is refused only when not one of its offers has a detail. In these two, the only offer that has it is on
		// neither end.
		{"one offer of several with a disk", []outcome{gives(withoutDisks("a"), listedOffer("b"), withoutDisks("c"))},
			time.Minute, seenStatus{offers: 3, attempt: 0, success: 0, next: 10 * time.Minute}},
		{"one offer of several with a known processor",
			[]outcome{gives(withUnknownCPU("a"), listedOffer("b"), withUnknownCPU("c"))},
			time.Minute, seenStatus{offers: 3, attempt: 0, success: 0, next: 10 * time.Minute}},
		{"a success after a failure", []outcome{broken, works}, 10 * time.Minute, seenStatus{
			offers: 1, attempt: 10 * time.Minute, success: 10 * time.Minute, next: 20 * time.Minute}},
		{"a success that takes a minute", []outcome{takesAMinute(works)}, 5 * time.Minute, seenStatus{
			offers: 1, attempt: 0, success: time.Minute, next: 11 * time.Minute}},
		{"a failure after a success", []outcome{works, broken}, 10 * time.Minute, seenStatus{
			offers: 1, failures: 1, attempt: 10 * time.Minute, success: 0, next: 20 * time.Minute, lastError: "broken"}},
		{"a delay that the provider asks for", []outcome{busy}, time.Minute, seenStatus{
			failures: 1, attempt: 0, success: never, next: 30 * time.Minute,
			lastError: "GET https://example.test/feed: 429 Too Many Requests"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := &scriptedSource{name: "zeta", interval: 10 * time.Minute, fetch: inOrder(c.outcomes...)}
				second := &scriptedSource{name: "alpha", interval: time.Hour, fetch: inOrder(works)}
				var collector *collect.Collector
				if c.runsFor == 0 {
					collector = collect.New([]*scriptedSource{first, second}, store.New(matchTable(t)),
						slog.New(slog.DiscardHandler))
				} else {
					collector, _ = collectFor(t, c.runsFor, slog.New(slog.DiscardHandler), first, second)
				}
				statuses := collector.Statuses()
				var named []string
				for _, s := range statuses {
					named = append(named, fmt.Sprintf("%s %s %v", s.Source, s.Provider, s.Interval))
				}
				want := []string{"zeta zeta-provider 10m0s", "alpha alpha-provider 1h0m0s"}
				if !slices.Equal(named, want) {
					t.Fatalf("statuses are of %q, want %q", named, want)
				}
				if got := see(statuses[0]); got != c.want {
					t.Errorf("status = %+v, want %+v", got, c.want)
				}
			})
		})
	}
}

// TestCollectorWarnsAboutDroppedOffers guards that a fetch which serves fewer offers than the feed has says so in the
// log, and why. A provider's new site code would otherwise take offers away while the health status stays "ok".
func TestCollectorWarnsAboutDroppedOffers(t *testing.T) {
	withoutCountry := listedOffer("y")
	withoutCountry.Location.Country = ""
	cases := []struct {
		name     string
		offers   []offer.Offer
		warnings []string // The source, the number of dropped offers and the reason of each warning.
	}{
		{"none dropped", []offer.Offer{listedOffer("a")}, nil},
		{"two of three dropped", []offer.Offer{withoutRAM("x"), listedOffer("a"), withoutCountry},
			[]string{`feed 2 "offer x has no RAM"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := &scriptedSource{name: "feed", interval: 10 * time.Minute, fetch: inOrder(gives(c.offers...))}
				var logged bytes.Buffer
				collectFor(t, time.Minute, slog.New(slog.NewJSONHandler(&logged, nil)), source)
				var warnings []string
				for _, record := range logRecords(t, &logged) {
					if record.Level == "WARN" {
						warnings = append(warnings, fmt.Sprintf("%s %d %q", record.Source, record.Dropped, record.Reason))
					}
				}
				if !slices.Equal(warnings, c.warnings) {
					t.Errorf("warnings = %q, want %q", warnings, c.warnings)
				}
			})
		})
	}
}

func TestCollectorMatchesCPUs(t *testing.T) {
	cases := []struct {
		id, cpu string
		stated  int
		ramGB   int
		sockets int // 0 stands for an offer that the store must not hold.
		entry   string
	}{
		{"paired", "2x Intel Xeon E5-2680v4", 0, 64, 2, "xeon-e5-2680v4"},
		{"stated", "E5-2680v4", 2, 64, 2, "xeon-e5-2680v4"},
		{"ryzen", "AMD Ryzen 9 9950X", 0, 64, 1, ""},
		{"atom", "Intel Atom N2800", 0, 64, 1, ""},
		{"without-ram", "AMD Ryzen 9 5950X", 0, 0, 0, ""},
	}
	synctest.Test(t, func(t *testing.T) {
		var given []offer.Offer
		for _, c := range cases {
			o := listedOffer(c.id)
			o.CPU, o.RAMGB = offer.CPU{Name: c.cpu, Sockets: c.stated}, c.ramGB
			given = append(given, o)
		}
		var sources []*scriptedSource
		for _, name := range []string{"alpha", "beta"} {
			sources = append(sources, &scriptedSource{name: name, interval: 10 * time.Minute,
				fetch: inOrder(gives(given...))})
		}
		var logged bytes.Buffer
		_, offers := collectFor(t, 10*time.Minute, slog.New(slog.NewJSONHandler(&logged, nil)), sources...)

		stored := map[string]store.Listing{}
		for _, l := range offers.Query(store.Query{Limit: 100}).Listings {
			stored[l.Source+" "+l.ID] = l
		}
		for _, source := range sources {
			if len(source.starts) != 2 {
				t.Errorf("%s was fetched %d times, want 2", source.name, len(source.starts))
			}
			for _, c := range cases {
				l, held := stored[source.name+" "+c.id]
				entry := ""
				if l.Entry != nil {
					entry = l.Entry.Key
				}
				if held != (c.sockets != 0) || l.CPU.Sockets != c.sockets || entry != c.entry {
					t.Errorf("%s %s: stored %v with %d sockets and entry %q, want %d sockets and entry %q",
						source.name, c.id, held, l.CPU.Sockets, entry, c.sockets, c.entry)
				}
			}
		}

		var warnings []string
		fetchesWithADrop := 0
		for _, record := range logRecords(t, &logged) {
			if record.Msg == "fetched" && record.Dropped == 1 {
				fetchesWithADrop++
			}
			if record.Msg != "unmatched CPU" {
				continue
			}
			// Both sources are fetched at the same time, so either may be the one that meets a name first.
			if record.Source != "alpha" && record.Source != "beta" {
				t.Errorf("warning about %q with source %q", record.CPUName, record.Source)
			}
			warnings = append(warnings, fmt.Sprintf("%q %q %q", record.CPUName, record.CPUKey, record.Reason))
		}
		slices.Sort(warnings)
		want := []string{
			`"AMD Ryzen 9 9950X" "ryzen-9950x" "the CPU table has no entry for the key"`,
			`"Intel Atom N2800" "" "no family rule applies to the name"`,
		}
		if !slices.Equal(warnings, want) {
			t.Errorf("warnings = %q, want %q", warnings, want)
		}
		if fetchesWithADrop != 4 {
			t.Errorf("%d fetches logged one dropped offer, want 4:\n%s", fetchesWithADrop, logged.String())
		}
	})
}

// TestCollectorUsesNewTable guards that the collector looks every fetch up in the store's table of that moment. With
// the table that it started with, it would refuse a feed whose only known processors are new ones, and warn about them.
func TestCollectorUsesNewTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offers := store.New(matchTable(t))
		source := &scriptedSource{name: "feed", interval: 10 * time.Minute,
			fetch: func(context.Context, int) ([]offer.Offer, error) {
				offers.SetTable(readCPUTable(t, cputableHeader+
					"ryzen-9950x,amd,Ryzen 9,Ryzen 9 9950X,2024,16,32,test page,1\n"))
				listed := listedOffer("a")
				listed.CPU.Name = "AMD Ryzen 9 9950X"
				return []offer.Offer{listed}, nil
			}}
		var logged bytes.Buffer
		collector := collect.New([]*scriptedSource{source}, offers, slog.New(slog.NewJSONHandler(&logged, nil)))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		collector.Run(ctx)
		if status := collector.Statuses()[0]; status.Offers != 1 || status.LastError != "" {
			t.Errorf("the status has %d offers and the error %q, want one offer and no error", status.Offers, status.LastError)
		}
		for _, record := range logRecords(t, &logged) {
			if record.Level == "WARN" {
				t.Errorf("the collector warns %q %q", record.Msg, record.CPUName)
			}
		}
	})
}
