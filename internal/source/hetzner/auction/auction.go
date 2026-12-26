// Package auction reads Hetzner's server auction: the JSON feed, with its Markdown twin as the fallback when the JSON
// feed is gone or has changed.
package auction

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner"
)

// The feed's URLs. Hetzner's llms.txt names the Markdown twin; the JSON feed is not advertised.
const (
	JSONURL     = "https://www.hetzner.com/_resources/app/data/app/live_data_sb.json"
	MarkdownURL = "https://www.hetzner.com/_resources/app/data/app/live_data_sb.md"
)

type feed struct {
	Server []server `json:"server"`
}

// server holds the fields of one feed entry that the offer needs. Numbers are json.Number, so that prices and sizes
// never pass through a float.
type server struct {
	ID       json.Number `json:"Id"`
	Hardware struct {
		CPU struct {
			Name string `json:"Name"`
		} `json:"CPU"`
		RAM struct {
			Size     int    `json:"Size"`
			SizeUnit string `json:"SizeUnit"`
		} `json:"RAM"`
		Storage struct {
			Details struct {
				NVMe []json.Number `json:"nvme"`
				SATA []json.Number `json:"sata"`
				HDD  []json.Number `json:"hdd"`
			} `json:"Details"`
		} `json:"Storage"`
	} `json:"Hardware"`
	Prices struct {
		Monthly euroPrice `json:"monthly"`
		Setup   euroPrice `json:"setup"`
	} `json:"Prices"`
	IPPrices struct {
		Monthly euroPrice `json:"monthly"`
		// Amount is a pointer because a missing number must not read as a server without an address.
		Amount *int `json:"Amount"`
	} `json:"IPPrices"`
	Details struct {
		Datacenter struct {
			Name string `json:"Name"`
		} `json:"Datacenter"`
	} `json:"Details"`
}

type euroPrice struct {
	EUR json.Number `json:"EUR"`
}

// ParseJSON reads the JSON feed. A price, datacenter or RAM unit that does not convert stays at its zero value, and so
// does a price whose number of IPv4 addresses is missing, so offer.Validate rejects the offer. A disk that can't be
// read is left out, a server that lacks one of the three lists of disks has none at all, and Validate doesn't look at
// disks. A number of the wrong JSON type, such as a fractional RAM size, fails the whole feed instead.
// Hardware.CPU.CoreCount is never read: it is 1 for every server, an i7-6700 included.
func ParseJSON(body []byte) ([]offer.Offer, error) {
	var f feed
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, fmt.Errorf("auction JSON: %w", err)
	}
	if len(f.Server) == 0 {
		return nil, errors.New("auction JSON: no servers")
	}
	offers := make([]offer.Offer, 0, len(f.Server))
	for _, s := range f.Server {
		offers = append(offers, s.offer())
	}
	return offers, nil
}

func (s server) offer() offer.Offer {
	o := offer.Offer{
		ID:           s.ID.String(),
		CPU:          offer.CPU{Name: s.Hardware.CPU.Name},
		Disks:        s.disks(),
		Location:     offer.Location{Site: s.Details.Datacenter.Name},
		Availability: offer.Availability{Available: true},
	}
	if s.Hardware.RAM.SizeUnit == "GB" {
		o.RAMGB = s.Hardware.RAM.Size
	}
	o.Location.Country, _ = hetzner.SiteCountry(o.Location.Site)
	// The JSON's monthly price leaves out the IPv4 address every server comes with. The Markdown twin and Hetzner's
	// page include it, so the offer does too.
	monthly, monthlyErr := offer.ParseEuros(s.Prices.Monthly.EUR.String())
	ip, ipErr := offer.ParseEuros(s.IPPrices.Monthly.EUR.String())
	if addresses := s.IPPrices.Amount; monthlyErr == nil && ipErr == nil && addresses != nil {
		o.Price = offer.Money{
			AmountMinor: monthly.AmountMinor + ip.AmountMinor*int64(*addresses),
			Currency:    offer.EUR,
		}
	}
	if setup, err := offer.ParseEuros(s.Prices.Setup.EUR.String()); err == nil {
		o.SetupFee = &setup
	}
	return o
}

// disks reads Details, not the Disks strings, because Details gives each size as a number. Hetzner's own Description
// lines write the sata list as "SSD SATA", so sata maps to SSD, and hdd maps to HDD.
func (s server) disks() []offer.Disk {
	details := s.Hardware.Storage.Details
	// Every server has the three lists, also when they are empty, so a missing one is a change of the format.
	if details.NVMe == nil || details.SATA == nil || details.HDD == nil {
		return nil
	}
	var disks []offer.Disk
	disks = append(disks, groupDisks(offer.NVMe, details.NVMe)...)
	disks = append(disks, groupDisks(offer.SSD, details.SATA)...)
	disks = append(disks, groupDisks(offer.HDD, details.HDD)...)
	return disks
}

// groupDisks turns the feed's flat list of disk sizes into groups of identical disks, as the Markdown twin writes them.
func groupDisks(kind offer.DiskKind, sizes []json.Number) []offer.Disk {
	var groups []offer.Disk
	for _, size := range sizes {
		gb, err := offer.ParseSizeGB(size.String(), "GB")
		if err != nil {
			continue
		}
		i := slices.IndexFunc(groups, func(d offer.Disk) bool { return d.SizeGB == gb })
		if i < 0 {
			groups = append(groups, offer.Disk{Count: 1, SizeGB: gb, Kind: kind})
		} else {
			groups[i].Count++
		}
	}
	return groups
}

// Source is the Hetzner server auction.
type Source struct {
	client *httpclient.Client
	logger *slog.Logger
}

func New(client *httpclient.Client, logger *slog.Logger) *Source {
	return &Source{client: client, logger: logger}
}

func (*Source) Name() string { return "hetzner-auction" }

func (*Source) Provider() string { return "hetzner" }

// Interval returns ten minutes. The feed changes every minute, but a demo needs no minute-fresh prices.
func (*Source) Interval() time.Duration { return 10 * time.Minute }

// Fetch reads the JSON feed. It falls back to the Markdown twin only when the JSON feed answers 404 or 410, does not
// parse, or yields no valid offer. Any other failure is returned, so the collector backs off and a host that has just
// signalled trouble gets no second request.
func (s *Source) Fetch(ctx context.Context) ([]offer.Offer, error) {
	body, err := s.client.Get(ctx, JSONURL, "application/json")
	if err != nil {
		var status *httpclient.StatusError
		if !errors.As(err, &status) ||
			(status.StatusCode != http.StatusNotFound && status.StatusCode != http.StatusGone) {
			return nil, err
		}
		return s.fetchMarkdown(ctx, err)
	}
	offers, err := ParseJSON(body)
	if err == nil && offer.AnyValid(offers) {
		return offers, nil
	}
	if err == nil {
		err = errors.New("JSON feed has no valid offer")
	}
	return s.fetchMarkdown(ctx, err)
}

func (s *Source) fetchMarkdown(ctx context.Context, cause error) ([]offer.Offer, error) {
	body, err := s.client.Get(ctx, MarkdownURL, "text/markdown")
	if err != nil {
		return nil, fmt.Errorf("JSON feed unusable (%v); Markdown twin: %w", cause, err)
	}
	offers, err := ParseMarkdown(body)
	if err != nil {
		return nil, fmt.Errorf("JSON feed unusable (%v); Markdown twin: %w", cause, err)
	}
	// The twin is worse than the JSON feed, since it writes NVMe drives as "SSD", so the log has to show when it stood in.
	s.logger.LogAttrs(ctx, slog.LevelWarn, "the auction was read from its Markdown twin", slog.Any("reason", cause))
	return offers, nil
}

var locationPattern = regexp.MustCompile(`^.+, ([A-Z]{2}) \(([^)]+)\)$`)

// ParseMarkdown reads the Markdown twin. Its notes say that the prices include the IPv4 address and that there is no
// setup fee, so every offer states a setup fee of zero. It writes NVMe drives as "SSD". A RAM, price or location cell
// that does not convert stays at zero, so offer.Validate rejects the offer. A storage cell that can't be read leaves
// the offer without any disk, and Validate doesn't look at disks.
func ParseMarkdown(body []byte) ([]offer.Offer, error) {
	rows, err := hetzner.ReadTable(body, "ID", "CPU", "RAM", "Storage", "Location", "EUR/month")
	if err != nil {
		return nil, fmt.Errorf("auction Markdown: %w", err)
	}
	offers := make([]offer.Offer, 0, len(rows))
	for _, row := range rows {
		o := offer.Offer{
			ID:           row["ID"],
			CPU:          offer.CPU{Name: row["CPU"]},
			SetupFee:     &offer.Money{AmountMinor: 0, Currency: offer.EUR},
			Availability: offer.Availability{Available: true},
		}
		o.RAMGB, _ = hetzner.ParseRAM(row["RAM"])
		o.Disks, _ = hetzner.ParseDisks(row["Storage"])
		if m := locationPattern.FindStringSubmatch(row["Location"]); m != nil {
			o.Location = offer.Location{Country: m[1], Site: m[2]}
		}
		o.Price, _ = offer.ParseEuros(row["EUR/month"])
		offers = append(offers, o)
	}
	return offers, nil
}

var markdownRow = regexp.MustCompile(`^\|\s*(\d+)\s*\|`)

// Trim keeps the servers with the given IDs in the JSON feed and in the Markdown twin. When both twins were recorded,
// it keeps only servers that both list at the same price: the recording fetches the twins a moment apart, and an
// auction price can drop in between. The JSON feed loses its "filter" field, which the parser never reads, keeps its
// other fields, and puts each server on a line of its own, so a fixture's diff shows which servers changed.
func (*Source) Trim(recorded map[string][]byte, keep map[string]bool) (map[string][]byte, error) {
	jsonBody, hasJSON := recorded[JSONURL]
	markdownBody, hasMarkdown := recorded[MarkdownURL]
	if !hasJSON && !hasMarkdown {
		return nil, errors.New("trim hetzner-auction: neither the JSON feed nor the Markdown twin is in the recording")
	}
	kept := keep
	if hasJSON && hasMarkdown {
		kept = samePrice(jsonBody, markdownBody, keep)
	}
	if !slices.Contains(slices.Collect(maps.Values(kept)), true) {
		return nil, errors.New("trim hetzner-auction: no server is left to keep")
	}
	out := map[string][]byte{}
	if hasJSON {
		trimmed, err := trimJSON(jsonBody, kept)
		if err != nil {
			return nil, err
		}
		out[JSONURL] = trimmed
	}
	if hasMarkdown {
		out[MarkdownURL] = hetzner.TrimRows(markdownBody, markdownRow, func(id string) bool { return kept[id] })
	}
	return out, nil
}

// samePrice returns the IDs of keep that both twins list at the same price. When either twin does not parse, it
// returns keep unchanged, and the parse tests report the twin.
func samePrice(jsonBody, markdownBody []byte, keep map[string]bool) map[string]bool {
	fromJSON, jsonErr := ParseJSON(jsonBody)
	fromMarkdown, markdownErr := ParseMarkdown(markdownBody)
	if jsonErr != nil || markdownErr != nil {
		return keep
	}
	prices := map[string]offer.Money{}
	for _, o := range fromMarkdown {
		prices[o.ID] = o.Price
	}
	agreed := map[string]bool{}
	for _, o := range fromJSON {
		if price, ok := prices[o.ID]; keep[o.ID] && ok && price == o.Price {
			agreed[o.ID] = true
		}
	}
	return agreed
}

func trimJSON(body []byte, keep map[string]bool) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, fmt.Errorf("trim auction JSON: %w", err)
	}
	var servers []json.RawMessage
	if err := json.Unmarshal(top["server"], &servers); err != nil {
		return nil, fmt.Errorf("trim auction JSON: %w", err)
	}
	var kept []json.RawMessage
	for _, raw := range servers {
		var s struct {
			ID json.Number `json:"Id"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("trim auction JSON: %w", err)
		}
		if keep[s.ID.String()] {
			kept = append(kept, raw)
		}
	}
	delete(top, "filter")
	top["serverCount"] = json.RawMessage(fmt.Sprint(len(kept)))
	var b bytes.Buffer
	b.WriteString("{\n")
	keys := slices.Sorted(maps.Keys(top))
	for i, key := range keys {
		fmt.Fprintf(&b, "%q:", key)
		if key == "server" {
			b.WriteString("[\n")
			for j, raw := range kept {
				if err := json.Compact(&b, raw); err != nil {
					return nil, fmt.Errorf("trim auction JSON: %w", err)
				}
				if j < len(kept)-1 {
					b.WriteString(",")
				}
				b.WriteString("\n")
			}
			b.WriteString("]")
		} else if err := json.Compact(&b, top[key]); err != nil {
			return nil, fmt.Errorf("trim auction JSON: %w", err)
		}
		if i < len(keys)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.Bytes(), nil
}
