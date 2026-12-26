// Package collect fetches each source of offers on its own schedule and keeps the store's snapshot of it up to date.
package collect

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v7"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

const (
	// A fetch can take several requests, and a source needn't use this project's client, so the fetch has a limit of its
	// own.
	fetchTimeout = 2 * time.Minute
	// The waits after failures stop growing here, except for a source whose interval is longer still.
	longestWait = 6 * time.Hour
)

// Source is what the collector needs of a source of offers.
type Source interface {
	Name() string
	Provider() string
	Interval() time.Duration
	Fetch(ctx context.Context) ([]offer.Offer, error)
}

// Status is what the collector knows about one source. A zero time stands for something that hasn't happened.
type Status struct {
	Source, Provider    string
	Interval            time.Duration
	Offers              int       // The number of offers in the source's snapshot.
	LastAttempt         time.Time // When the last fetch began.
	LastSuccess         time.Time // When the last successful fetch ended. The snapshot's FetchedAt is the same time.
	ConsecutiveFailures int
	LastError           string    // Empty after a success.
	NextAttempt         time.Time // Zero while a fetch runs.
}

// Collector fetches each of its sources on a goroutine of its own, so that no source waits for another.
type Collector struct {
	sources []Source
	offers  *store.Store
	logger  *slog.Logger

	mu        sync.Mutex // It guards statuses and unmatched.
	statuses  []Status
	unmatched map[string]bool // The CPU names that a warning has been written for.
}

// New returns a collector that puts the offers of the sources into offers once it runs.
func New[S Source](sources []S, offers *store.Store, logger *slog.Logger) *Collector {
	c := &Collector{offers: offers, logger: logger, unmatched: map[string]bool{}}
	for _, s := range sources {
		c.sources = append(c.sources, s)
		c.statuses = append(c.statuses, Status{Source: s.Name(), Provider: s.Provider(), Interval: s.Interval()})
	}
	return c
}

// Run fetches every source on its schedule until ctx ends, and returns when no fetch is left running.
func (c *Collector) Run(ctx context.Context) {
	var running sync.WaitGroup
	for i, s := range c.sources {
		running.Go(func() { c.run(ctx, i, s) })
	}
	running.Wait()
}

// Statuses returns the status of every source in the order given to New, also before Run.
func (c *Collector) Statuses() []Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.statuses)
}

// run fetches one source until ctx ends. A failing source is never asked more often than a healthy one, because every
// wait is at least its interval.
func (c *Collector) run(ctx context.Context, i int, s Source) {
	for {
		snapshot, err := backoff.Retry(ctx,
			func() (store.Snapshot, error) {
				c.update(i, func(status *Status) { status.LastAttempt, status.NextAttempt = time.Now(), time.Time{} })
				snapshot, err := c.fetch(ctx, s)
				var refused *httpclient.StatusError
				if errors.As(err, &refused) && refused.RetryAfter > 0 &&
					(refused.StatusCode == http.StatusTooManyRequests || refused.StatusCode == http.StatusServiceUnavailable) {
					err = backoff.RetryAfter(max(refused.RetryAfter, s.Interval()), err)
				}
				return snapshot, err
			},
			backoff.WithBackOff(&backoff.ExponentialBackOff{
				InitialInterval: s.Interval(),
				Multiplier:      2,
				MaxInterval:     max(longestWait, s.Interval()),
			}),
			// The library gives up after 15 minutes unless it is told not to.
			backoff.WithMaxElapsedTime(0),
			backoff.WithNotify(func(err error, wait time.Duration) { c.failed(i, err, wait) }),
		)
		if err != nil {
			return // Without a limit on time or tries, only the end of ctx stops Retry.
		}
		c.succeeded(i, snapshot)
		select {
		case <-time.After(s.Interval()):
		case <-ctx.Done():
			return
		}
	}
}

// fetch asks the source for its offers and returns them as a snapshot. A panic counts as a failure like any other,
// because the parsers of outside formats are the likeliest place for an index out of range. A panic's text can hold
// anything, and the status is for anybody to read, so the text goes to the log alone.
func (c *Collector) fetch(ctx context.Context, s Source) (snapshot store.Snapshot, err error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			c.logger.Error("the fetch panicked", "source", s.Name(), "panic", recovered, "stack", string(debug.Stack()))
			err = errors.New("the program failed while it read the feed")
		}
	}()
	offers, err := s.Fetch(ctx)
	if err != nil {
		return store.Snapshot{}, err
	}
	valid, firstInvalid, err := check(offers)
	if err != nil {
		return store.Snapshot{}, err
	}
	if dropped := len(offers) - len(valid); dropped > 0 {
		c.logger.Warn("dropped invalid offers", "source", s.Name(), "dropped", dropped, "reason", firstInvalid)
	}
	matched := c.match(s.Name(), valid)
	if err := checkDetails(matched); err != nil {
		return store.Snapshot{}, err
	}
	snapshot = store.Snapshot{Source: s.Name(), Provider: s.Provider(), Offers: matched}
	snapshot.FetchedAt = time.Now()
	c.logger.Info("fetched", "source", s.Name(), "offers", len(valid), "dropped", len(offers)-len(valid),
		"duration", time.Since(started))
	return snapshot, nil
}

// match looks up the CPU of each offer and sets its socket count. The store looks the CPUs up again when it takes the
// offers. This look-up is for checkDetails and for the warnings about unmatched CPUs.
func (c *Collector) match(source string, offers []offer.Offer) []store.MatchedOffer {
	table := c.offers.Table()
	matched := make([]store.MatchedOffer, len(offers))
	for i, o := range offers {
		found := table.Match(o.CPU.Name)
		if found.Entry == nil {
			c.reportUnmatched(source, o.CPU.Name, found)
		}
		o.CPU.Sockets = Sockets(o)
		matched[i] = store.MatchedOffer{Offer: o, Entry: found.Entry}
	}
	return matched
}

// reportUnmatched writes a warning about a CPU name the first time that any source carries it. The log is where a person
// finds CPUs to add to the CPU table.
func (c *Collector) reportUnmatched(source, name string, found cpuwiki.Result) {
	c.mu.Lock()
	reported := c.unmatched[name]
	c.unmatched[name] = true
	c.mu.Unlock()
	if reported {
		return
	}
	attributes := []any{"source", source, "cpu_name", name}
	reason := "no family rule applies to the name"
	if found.Key != "" {
		reason = "the CPU table has no entry for the key"
		attributes = append(attributes, "cpu_key", found.Key)
	}
	c.logger.Warn("unmatched CPU", append(attributes, "reason", reason)...)
}

// succeeded replaces the snapshot before it updates the status, so that the status never promises offers that aren't
// there.
func (c *Collector) succeeded(i int, snapshot store.Snapshot) {
	c.offers.Replace(snapshot)
	c.update(i, func(status *Status) {
		status.Offers = len(snapshot.Offers)
		status.LastSuccess = snapshot.FetchedAt
		status.ConsecutiveFailures = 0
		status.LastError = ""
		status.NextAttempt = time.Now().Add(status.Interval)
	})
}

// failed records a failed fetch. The source's last good snapshot stays in the store.
func (c *Collector) failed(i int, err error, wait time.Duration) {
	// The library adds the wait to the error's text, and NextAttempt has it already.
	var delayed *backoff.RetryAfterError
	if errors.As(err, &delayed) {
		err = delayed.Unwrap()
	}
	// The status is for anybody to read, so it says less about two kinds of error, and the cause goes to the log. A
	// *net.OpError can name this machine's own address or that of its name server, and one from reading a body comes
	// without a *url.Error around it. A *url.Error, which is what Go's client returns, can quote the Location that a
	// server wrote.
	reason := err.Error()
	var network *net.OpError
	var request *url.Error
	if errors.As(err, &network) || errors.As(err, &request) {
		reason = "the request to the provider failed"
	}
	next := time.Now().Add(wait)
	c.update(i, func(status *Status) {
		status.ConsecutiveFailures++
		status.LastError = reason
		status.NextAttempt = next
	})
	c.logger.Warn("fetch failed", "source", c.sources[i].Name(), "error", err, "next_attempt", next)
}

func (c *Collector) update(i int, change func(*Status)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(&c.statuses[i])
}

// Sockets returns the socket count that the source states, or else the one in the CPU name.
func Sockets(o offer.Offer) int {
	if o.CPU.Sockets > 0 {
		return o.CPU.Sockets
	}
	return cpuwiki.Normalize(o.CPU.Name).Sockets
}

// check returns the offers that pass Validate, and why the first of the others doesn't. It returns an error when what
// the fetch gave can't stand for the source's offers, so that the last good ones stay.
func check(offers []offer.Offer) (valid []offer.Offer, firstInvalid, err error) {
	if len(offers) == 0 {
		return nil, nil, errors.New("the fetch gave no offers")
	}
	ids := map[string]bool{}
	for _, o := range offers {
		if err := o.Validate(); err != nil {
			firstInvalid = cmp.Or(firstInvalid, err)
			continue
		}
		if ids[o.ID] {
			return nil, nil, fmt.Errorf("two offers share the ID %q", o.ID)
		}
		ids[o.ID] = true
		valid = append(valid, o)
	}
	if len(valid) == 0 {
		return nil, nil, fmt.Errorf("none of the %d offers is valid; the first: %w", len(offers), firstInvalid)
	}
	return valid, firstInvalid, nil
}

// feedDetails are the details that a healthy feed has in one offer or another, although no single offer needs them. A
// feed that renames a field, or writes a value in a new way, would otherwise have every offer served without the detail.
// The setup fee is no such detail, because a provider may state none.
var feedDetails = []struct {
	name string
	has  func(store.MatchedOffer) bool
}{
	{"a disk", func(o store.MatchedOffer) bool { return len(o.Disks) > 0 }},
	{"a processor that the CPU table knows", func(o store.MatchedOffer) bool { return o.Entry != nil }},
}

// checkDetails returns an error when not one of the offers has one of the feedDetails, so that the last good offers
// stay. It takes matched offers, because only the matching tells whether the CPU table knows a processor.
func checkDetails(offers []store.MatchedOffer) error {
	for _, detail := range feedDetails {
		if !slices.ContainsFunc(offers, detail.has) {
			return fmt.Errorf("not one of the %d offers has %s", len(offers), detail.name)
		}
	}
	return nil
}
