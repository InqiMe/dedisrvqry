// Package source defines what a source of offers is, and lists the sources this build collects.
package source

import (
	"context"
	"log/slog"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/auction"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/dedicated"
)

// Source is one feed of offers.
type Source interface {
	// Name returns the source's identifier, such as "hetzner-auction".
	Name() string
	// Provider returns the provider's identifier, such as "hetzner".
	Provider() string
	// Interval returns the time to wait after a successful fetch.
	Interval() time.Duration
	// Fetch may return offers that fail offer.Validate, even all of them. The caller drops those, and decides what a
	// fetch with none left means.
	Fetch(ctx context.Context) ([]offer.Offer, error)
	// Trim cuts recorded responses down to the entries behind the offers with the given IDs. What it keeps stays
	// parseable by the source's own parsers, because the trimmed responses become the test fixtures.
	Trim(recorded Responses, keep map[string]bool) (Responses, error)
}

// Responses holds response bodies by request URL. It is an alias, so a source can write map[string][]byte in its
// Trim without importing this package, which imports the sources that All returns.
type Responses = map[string][]byte

// All returns the sources this build collects, each using client for its HTTP requests. The auction writes its warning
// to logger. Cherry Servers is missing because https://api.cherryservers.com/robots.txt forbids every address but
// /doc/, and the provider hasn't agreed to be asked yet.
func All(client *httpclient.Client, logger *slog.Logger) []Source {
	return []Source{
		auction.New(client, logger),
		dedicated.New(client),
	}
}
