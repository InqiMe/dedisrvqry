// Package cherryservers reads Cherry Servers' plans API.
package cherryservers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// URL is the plans API. It answers without a key, although the documentation says that most endpoints need
// authentication.
const URL = "https://api.cherryservers.com/v1/plans"

type Source struct {
	client *httpclient.Client
}

func New(client *httpclient.Client) *Source {
	return &Source{client: client}
}

func (*Source) Name() string { return "cherry-servers" }

func (*Source) Provider() string { return "cherry-servers" }

// Interval returns fifteen minutes, because stock quantities change. The documented limit is 4 requests a second.
func (*Source) Interval() time.Duration { return 15 * time.Minute }

// Fetch reads the plans.
func (s *Source) Fetch(ctx context.Context) ([]offer.Offer, error) {
	body, err := s.client.Get(ctx, URL, "application/json")
	if err != nil {
		return nil, err
	}
	return ParseJSON(body)
}

type plan struct {
	ID    json.Number `json:"id"`
	Type  string      `json:"type"`
	Specs struct {
		CPUs struct {
			Count   int    `json:"count"`
			Name    string `json:"name"`
			Cores   int    `json:"cores"`
			Threads int    `json:"threads"`
		} `json:"cpus"`
		Memory struct {
			Total json.Number `json:"total"`
			Unit  string      `json:"unit"`
		} `json:"memory"`
		Storage []struct {
			Count int         `json:"count"`
			Size  json.Number `json:"size"`
			Unit  string      `json:"unit"`
			Type  string      `json:"type"`
		} `json:"storage"`
	} `json:"specs"`
	Pricing []struct {
		Unit     string      `json:"unit"`
		Price    json.Number `json:"price"`
		Currency string      `json:"currency"`
	} `json:"pricing"`
	Regions []struct {
		Country  string `json:"region_iso_2"`
		Slug     string `json:"slug"`
		StockQty int    `json:"stock_qty"`
	} `json:"available_regions"`
}

// ParseJSON reads the plans and keeps the bare-metal ones, one offer per region, with the region's slug as the site and
// an ID such as "9001@XA-Northfield". Plans of other types, such as virtual servers, are not dedicated servers and are
// skipped. A region lists its plan even when the plan is sold out there, because stock_qty is the number of servers
// ready to deploy; a region with no stock gives an offer that is not available. Cherry Servers' own core and thread
// counts are totals over all CPUs; they become the stated CPU counts. A monthly price in another currency than EUR
// fails the whole parse. A RAM size or a monthly price that does not convert, or a plan without a monthly price, stays
// at zero, and a missing plan ID or region slug leaves the offer ID empty, so offer.Validate rejects the offer. A
// storage entry without a count, with a size that does not convert, or of an unknown type, is left out of the disks.
func ParseJSON(body []byte) ([]offer.Offer, error) {
	var plans []plan
	if err := json.Unmarshal(body, &plans); err != nil {
		return nil, fmt.Errorf("plans API: %w", err)
	}
	if len(plans) == 0 {
		return nil, errors.New("plans API: no plans")
	}
	var offers []offer.Offer
	for _, p := range plans {
		if p.Type != "baremetal" {
			continue
		}
		price, err := p.monthlyPrice()
		if err != nil {
			return nil, err
		}
		ram, _ := offer.ParseSizeGB(p.Specs.Memory.Total.String(), p.Specs.Memory.Unit)
		disks := p.disks()
		for _, r := range p.Regions {
			stock := r.StockQty
			id := ""
			if p.ID.String() != "" && r.Slug != "" {
				id = p.ID.String() + "@" + r.Slug
			}
			offers = append(offers, offer.Offer{
				ID: id,
				CPU: offer.CPU{
					Name:    p.Specs.CPUs.Name,
					Sockets: p.Specs.CPUs.Count,
					Stated:  &offer.CPUCounts{Cores: p.Specs.CPUs.Cores, Threads: p.Specs.CPUs.Threads},
				},
				RAMGB:        ram,
				Disks:        slices.Clone(disks),
				Location:     offer.Location{Country: r.Country, Site: r.Slug},
				Price:        price,
				Availability: offer.Availability{Available: stock > 0, Quantity: &stock},
			})
		}
	}
	return offers, nil
}

// monthlyPrice returns the plan's monthly price, the only one the offer needs; the hourly and spot prices are not read.
func (p plan) monthlyPrice() (offer.Money, error) {
	for _, pr := range p.Pricing {
		if pr.Unit != "Monthly" {
			continue
		}
		if pr.Currency != string(offer.EUR) {
			return offer.Money{},
				fmt.Errorf("plans API: plan %s has its monthly price in %s, not EUR", p.ID, pr.Currency)
		}
		money, _ := offer.ParseEuros(pr.Price.String())
		return money, nil
	}
	return offer.Money{}, nil
}

var diskKinds = map[string]offer.DiskKind{"NVME": offer.NVMe, "SSD": offer.SSD, "HDD": offer.HDD}

// disks returns the plan's drives. The type is matched in upper case because Cherry Servers writes it as "NVME".
func (p plan) disks() []offer.Disk {
	var disks []offer.Disk
	for _, s := range p.Specs.Storage {
		size, err := offer.ParseSizeGB(s.Size.String(), s.Unit)
		if err != nil {
			continue
		}
		kind, ok := diskKinds[strings.ToUpper(s.Type)]
		if !ok || s.Count < 1 {
			continue
		}
		disks = append(disks, offer.Disk{Count: s.Count, SizeGB: size, Kind: kind})
	}
	return disks
}

// Trim keeps the plans behind the given offer IDs, one plan per line. It drops each plan's "softwares" list and each
// region's "bgp" block: the parser reads neither, and they would make the fixture large and fill it with the
// provider's addresses. A plan keeps all its regions, because one entry holds them all. It refuses to return an empty
// list of plans.
func (*Source) Trim(recorded map[string][]byte, keep map[string]bool) (map[string][]byte, error) {
	if !slices.Contains(slices.Collect(maps.Values(keep)), true) {
		return nil, errors.New("trim cherry-servers: no plan is left to keep")
	}
	body, ok := recorded[URL]
	if !ok {
		return nil, fmt.Errorf("trim cherry-servers: %s is not in the recording", URL)
	}
	var plans []map[string]json.RawMessage
	if err := json.Unmarshal(body, &plans); err != nil {
		return nil, fmt.Errorf("trim plans API: %w", err)
	}
	kept := map[string]bool{}
	for id, wanted := range keep {
		if planID, _, _ := strings.Cut(id, "@"); wanted {
			kept[planID] = true
		}
	}
	var lines [][]byte
	for _, p := range plans {
		var id json.Number
		if err := json.Unmarshal(p["id"], &id); err != nil {
			return nil, fmt.Errorf("trim plans API: %w", err)
		}
		if !kept[id.String()] {
			continue
		}
		delete(p, "softwares")
		if err := dropBGP(p); err != nil {
			return nil, err
		}
		line, err := json.Marshal(p)
		if err != nil {
			return nil, fmt.Errorf("trim plans API: %w", err)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return nil, errors.New("trim cherry-servers: no recorded plan is in the keep set")
	}
	var b bytes.Buffer
	b.WriteString("[\n")
	b.Write(bytes.Join(lines, []byte(",\n")))
	b.WriteString("\n]\n")
	return map[string][]byte{URL: b.Bytes()}, nil
}

func dropBGP(p map[string]json.RawMessage) error {
	raw, ok := p["available_regions"]
	if !ok {
		return nil
	}
	var regions []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &regions); err != nil {
		return fmt.Errorf("trim plans API: %w", err)
	}
	for _, r := range regions {
		delete(r, "bgp")
	}
	out, err := json.Marshal(regions)
	if err != nil {
		return fmt.Errorf("trim plans API: %w", err)
	}
	p["available_regions"] = out
	return nil
}
