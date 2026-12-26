package tests

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/dedicated"
)

// dedicatedSample holds three made-up rows in the form of the line-up: two locations, one location with a GPU, and two
// disk groups; a fourth row has a "from" price.
const dedicatedSample = "# Made-up line-up\n\n" +
	"| Server | CPU | RAM | Storage | GPU | Locations | EUR/month | USD/month | Setup fee EUR / USD |\n" +
	"|---|---|---|---|---|---|---:|---:|---:|\n" +
	"| [MA11](https://example.test/servers/ma11/) | AMD Ryzen 7 PRO 1700X (8 cores / 16 threads) | 48 GB DDR5 | 2x 800 GB NVMe |  | Finland, Germany | 83.00 | 97.00 | 27.00 / 31.00 |\n" +
	"| [MG33](https://example.test/servers/mg33/) | Intel Core i9-13900 (24 cores / 32 threads) | 48 GB DDR4 | 2x 800 GB NVMe | Example GPU 100 | Finland | 157.00 | 183.00 | 111.00 / 129.00 |\n" +
	"| [MS44](https://example.test/servers/ms44/) | AMD Ryzen 9 7900 (12 cores / 24 threads) | 48 GB DDR4 ECC | 2x 3 TB NVMe, 6x 14 TB HDD |  | Finland, Germany | 233.00 | 271.00 | 121.00 / 141.00 |\n" +
	"| [MB22](https://example.test/servers/mb22/) | Intel Core Ultra 5 235 (14 cores) | 48 GB DDR5 | 2x 3 TB NVMe |  | Germany | from 91.00 | from 107.00 | 33.00 / 39.00 |\n"

func dedicatedOffer(server, cpu string, stated offer.CPUCounts, ramGB int, disks []offer.Disk, site, country string, cents, setup int64) offer.Offer {
	return offer.Offer{
		ID:           server + "@" + site,
		CPU:          offer.CPU{Name: cpu, Stated: &stated},
		RAMGB:        ramGB,
		Disks:        disks,
		Location:     offer.Location{Country: country, Site: site},
		Price:        offer.Money{AmountMinor: cents, Currency: offer.EUR},
		SetupFee:     &offer.Money{AmountMinor: setup, Currency: offer.EUR},
		Availability: offer.Availability{Available: true},
	}
}

func TestDedicatedParseMarkdown(t *testing.T) {
	got, err := dedicated.ParseMarkdown([]byte(dedicatedSample))
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	nvme := []offer.Disk{{Count: 2, SizeGB: 800, Kind: offer.NVMe}}
	ms44 := []offer.Disk{{Count: 2, SizeGB: 3000, Kind: offer.NVMe}, {Count: 6, SizeGB: 14000, Kind: offer.HDD}}
	mb22 := []offer.Disk{{Count: 2, SizeGB: 3000, Kind: offer.NVMe}}
	checkOffers(t, got, []offer.Offer{
		dedicatedOffer("MA11", "AMD Ryzen 7 PRO 1700X", offer.CPUCounts{Cores: 8, Threads: 16}, 48, nvme, "Finland", "FI", 8300, 2700),
		dedicatedOffer("MA11", "AMD Ryzen 7 PRO 1700X", offer.CPUCounts{Cores: 8, Threads: 16}, 48, nvme, "Germany", "DE", 8300, 2700),
		dedicatedOffer("MG33", "Intel Core i9-13900", offer.CPUCounts{Cores: 24, Threads: 32}, 48, nvme, "Finland", "FI", 15700, 11100),
		dedicatedOffer("MS44", "AMD Ryzen 9 7900", offer.CPUCounts{Cores: 12, Threads: 24}, 48, ms44, "Finland", "FI", 23300, 12100),
		dedicatedOffer("MS44", "AMD Ryzen 9 7900", offer.CPUCounts{Cores: 12, Threads: 24}, 48, ms44, "Germany", "DE", 23300, 12100),
		dedicatedOffer("MB22", "Intel Core Ultra 5 235", offer.CPUCounts{Cores: 14}, 48, mb22, "Germany", "DE", 9100, 3300),
	})
}

func TestDedicatedParseMarkdownRejectsAnEmptyTable(t *testing.T) {
	empty := "| Server | CPU | RAM | Storage | GPU | Locations | EUR/month | USD/month | Setup fee EUR / USD |\n" +
		"|---|---|---|---|---|---|---:|---:|---:|\n"
	if _, err := dedicated.ParseMarkdown([]byte(empty)); err == nil {
		t.Error("ParseMarkdown accepted a table without servers")
	}
}

func TestDedicatedFixture(t *testing.T) {
	transport := newFixtureTransport(filepath.Join("testdata", "hetzner-dedicated"))
	offers, err := dedicated.New(httpclient.New(transport)).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	checkFixtureOffers(t, offers)
}

func TestDedicatedTrimKeepsWholeRows(t *testing.T) {
	recorded := map[string][]byte{dedicated.URL: []byte(dedicatedSample)}
	trimmed, err := dedicated.New(nil).Trim(recorded, map[string]bool{"MS44@Germany": true})
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	offers, err := dedicated.ParseMarkdown(trimmed[dedicated.URL])
	if err != nil {
		t.Fatalf("ParseMarkdown of the trimmed line-up: %v", err)
	}
	if got, want := sortedIDs(offers), []string{"MS44@Finland", "MS44@Germany"}; !slices.Equal(got, want) {
		t.Errorf("trimmed line-up holds %v, want %v", got, want)
	}
}

func TestDedicatedTrimRefusesAnEmptyKeep(t *testing.T) {
	recorded := map[string][]byte{dedicated.URL: []byte(dedicatedSample)}
	if _, err := dedicated.New(nil).Trim(recorded, map[string]bool{"MS44@Germany": false}); err == nil {
		t.Error("Trim accepted a keep set with no server in it")
	}
}

func TestDedicatedTrimRefusesUnrecordedServers(t *testing.T) {
	recorded := map[string][]byte{dedicated.URL: []byte(dedicatedSample)}
	if _, err := dedicated.New(nil).Trim(recorded, map[string]bool{"MG99@Finland": true}); err == nil {
		t.Error("Trim accepted a keep set with no server in the recorded table")
	}
}

// dedicatedRow builds a one-row table in which the named cell is replaced, so each case changes exactly one cell.
func dedicatedRow(cell, value string) []byte {
	cells := map[string]string{
		"CPU": "AMD Ryzen 7 PRO 1700X (8 cores / 16 threads)", "RAM": "48 GB DDR5", "Storage": "2x 800 GB NVMe",
		"Locations": "Germany", "EUR/month": "83.00", "Setup": "27.00 / 31.00",
	}
	cells[cell] = value
	return []byte("| Server | CPU | RAM | Storage | GPU | Locations | EUR/month | USD/month | Setup fee EUR / USD |\n" +
		"|---|---|---|---|---|---|---:|---:|---:|\n" +
		"| [MA11](https://example.test/servers/ma11/) | " + cells["CPU"] + " | " + cells["RAM"] + " | " +
		cells["Storage"] + " |  | " + cells["Locations"] + " | " + cells["EUR/month"] + " | 97.00 | " + cells["Setup"] + " |\n")
}

func TestDedicatedParseMarkdownCellsThatDoNotConvert(t *testing.T) {
	cases := []struct {
		name, cell, value string
		check             func(t *testing.T, o offer.Offer)
	}{
		{name: "RAM not in GB", cell: "RAM", value: "48 MB DDR5"},
		{name: "price in dollars", cell: "EUR/month", value: "$83.00"},
		{name: "malformed price", cell: "EUR/month", value: "83,00"},
		{name: "unknown country", cell: "Locations", value: "Narnia", check: func(t *testing.T, o offer.Offer) {
			if o.Location.Country != "" {
				t.Errorf("Country = %q, want empty", o.Location.Country)
			}
		}},
		{name: "storage does not parse", cell: "Storage", value: "plenty", check: func(t *testing.T, o offer.Offer) {
			if len(o.Disks) != 0 {
				t.Errorf("Disks = %v, want none", o.Disks)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			offers, err := dedicated.ParseMarkdown(dedicatedRow(c.cell, c.value))
			if err != nil || len(offers) != 1 {
				t.Fatalf("ParseMarkdown = %v, %v; want one offer", offers, err)
			}
			if c.check != nil {
				c.check(t, offers[0])
			}
			if c.cell != "Storage" && offers[0].Validate() == nil {
				t.Errorf("offer %s passes Validate", describe(offers[0]))
			}
		})
	}
}

func TestDedicatedTrimRefusesAnEmptyRecording(t *testing.T) {
	if _, err := dedicated.New(nil).Trim(map[string][]byte{}, map[string]bool{"MS44@Germany": true}); err == nil {
		t.Error("Trim accepted a recording without the line-up")
	}
}
