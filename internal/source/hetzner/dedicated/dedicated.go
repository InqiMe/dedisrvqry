// Package dedicated reads Hetzner's regular dedicated line-up from its Markdown table.
package dedicated

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner"
)

const URL = "https://www.hetzner.com/_resources/app/data/app/live_data_finder.md"

type Source struct {
	client *httpclient.Client
}

func New(client *httpclient.Client) *Source {
	return &Source{client: client}
}

func (*Source) Name() string { return "hetzner-dedicated" }

func (*Source) Provider() string { return "hetzner" }

// Interval returns six hours. The regular line-up changes rarely.
func (*Source) Interval() time.Duration { return 6 * time.Hour }

// Fetch reads the line-up.
func (s *Source) Fetch(ctx context.Context) ([]offer.Offer, error) {
	body, err := s.client.Get(ctx, URL, "text/markdown")
	if err != nil {
		return nil, err
	}
	return ParseMarkdown(body)
}

var (
	annotation = regexp.MustCompile(`\s*\([^)]*\)$`)
	// counts matches the annotation "(8 cores / 16 threads)", or "(20 cores)" for some processors. Its numbers are short
	// enough that strconv.Atoi can't fail on them.
	counts = regexp.MustCompile(`\((\d{1,4}) cores(?: / (\d{1,4}) threads)?\)$`)
)

// statedCounts returns the cores and threads that the annotation of a CPU cell gives, or nil when it gives none.
func statedCounts(cell string) *offer.CPUCounts {
	parts := counts.FindStringSubmatch(cell)
	if parts == nil {
		return nil
	}
	cores, _ := strconv.Atoi(parts[1])
	threads, _ := strconv.Atoi(parts[2]) // An annotation without threads gives 0.
	return &offer.CPUCounts{Cores: cores, Threads: threads}
}

// ParseMarkdown reads the line-up. The table lists countries, not sites, so each server becomes one offer per country,
// with the country's name as the site and an ID such as "MA11@Germany". The CPU column's "(8 cores / 16 threads)" is
// Hetzner's annotation. It is cut from the CPU name and read as the stated counts, which are missing when it reads
// otherwise. A price marked "from" depends on the configuration and is read as the base price. The prices are per month
// and include the IPv4 address. A RAM, price or location cell that does not convert stays at zero, so offer.Validate
// rejects the offer. A storage cell that can't be read leaves the offer without any disk, and Validate doesn't look at
// disks. A setup fee that does not convert leaves the offer without one.
func ParseMarkdown(body []byte) ([]offer.Offer, error) {
	rows, err := hetzner.ReadTable(body,
		"Server", "CPU", "RAM", "Storage", "Locations", "EUR/month", "Setup fee EUR / USD")
	if err != nil {
		return nil, fmt.Errorf("line-up Markdown: %w", err)
	}
	var offers []offer.Offer
	for _, row := range rows {
		cpu := annotation.ReplaceAllString(row["CPU"], "")
		ram, _ := hetzner.ParseRAM(row["RAM"])
		disks, _ := hetzner.ParseDisks(row["Storage"])
		price, _ := offer.ParseEuros(strings.TrimPrefix(row["EUR/month"], "from "))
		setupText, _, _ := strings.Cut(row["Setup fee EUR / USD"], " / ")
		setup, setupErr := offer.ParseEuros(strings.TrimPrefix(setupText, "from "))
		for _, site := range strings.Split(row["Locations"], ",") {
			site = strings.TrimSpace(site)
			country, _ := hetzner.CountryCode(site)
			o := offer.Offer{
				ID:           row["Server"] + "@" + site,
				CPU:          offer.CPU{Name: cpu, Stated: statedCounts(row["CPU"])},
				RAMGB:        ram,
				Disks:        slices.Clone(disks),
				Location:     offer.Location{Country: country, Site: site},
				Price:        price,
				Availability: offer.Availability{Available: true},
			}
			if setupErr == nil {
				fee := setup
				o.SetupFee = &fee
			}
			offers = append(offers, o)
		}
	}
	return offers, nil
}

var rowServer = regexp.MustCompile(`^\|\s*\[([^\]]+)\]`)

// Trim keeps the rows of the servers behind the given offer IDs. A server keeps all its locations, because one row
// holds them all. It refuses to return an empty line-up.
func (*Source) Trim(recorded map[string][]byte, keep map[string]bool) (map[string][]byte, error) {
	if !slices.Contains(slices.Collect(maps.Values(keep)), true) {
		return nil, errors.New("trim hetzner-dedicated: no server is left to keep")
	}
	body, ok := recorded[URL]
	if !ok {
		return nil, fmt.Errorf("trim hetzner-dedicated: %s is not in the recording", URL)
	}
	servers := map[string]bool{}
	for id, kept := range keep {
		if server, _, _ := strings.Cut(id, "@"); kept {
			servers[server] = true
		}
	}
	matched := false
	trimmed := hetzner.TrimRows(body, rowServer, func(server string) bool {
		matched = matched || servers[server]
		return servers[server]
	})
	if !matched {
		return nil, errors.New("trim hetzner-dedicated: no recorded server is in the keep set")
	}
	return map[string][]byte{URL: trimmed}, nil
}
