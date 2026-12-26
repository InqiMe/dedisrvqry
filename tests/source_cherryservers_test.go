package tests

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/cherryservers"
)

// cherrySample holds three made-up bare-metal plans and one VPS plan in the form of the plans API.
const cherrySample = `[
{"available_regions":[{"id":1,"location":"Exampleland, Northfield","name":"Northfield","region_iso_2":"XA","slug":"XA-Northfield","spot_qty":0,"stock_qty":3}],"category":"small","href":"/plans/example-9001","id":9001,"name":"E3-1275v6","pricing":[{"id":1,"unit":"Monthly","price":37.0,"currency":"EUR","taxed":false},{"id":2,"unit":"Quarterly","price":107.67,"currency":"EUR","taxed":false},{"id":3,"unit":"Semiannually","price":208.68,"currency":"EUR","taxed":false},{"id":4,"unit":"Annually","price":399.6,"currency":"EUR","taxed":false},{"id":5,"unit":"Hourly","price":0.059,"currency":"EUR","taxed":false},{"id":6,"unit":"Spot hourly","price":0.0472,"currency":"EUR","taxed":false}],"slug":"example-9001","specs":{"cpus":{"count":1,"name":"E3-1275v6","cores":4,"threads":8,"frequency":3.1,"unit":"GHz"},"memory":{"count":1,"total":24,"unit":"GB","name":"24GB ECC DDR4 "},"storage":[{"count":1,"name":"SSD 480GB","size":480,"unit":"GB","type":"SSD"}],"nics":{"name":"1Gbps"},"bandwidth":{"name":"40TB"}},"title":"E3-1275v6","type":"baremetal"},
{"available_regions":[{"id":1,"location":"Exampleland, Northfield","name":"Northfield","region_iso_2":"XA","slug":"XA-Northfield","spot_qty":0,"stock_qty":0},{"id":2,"location":"Sampleland, Eastport","name":"Eastport","region_iso_2":"XB","slug":"XB-Eastport","spot_qty":0,"stock_qty":0}],"category":"large","href":"/plans/example-9002","id":9002,"name":"2x E5-2650v4","pricing":[{"id":1,"unit":"Monthly","price":412.0,"currency":"EUR","taxed":false},{"id":2,"unit":"Quarterly","price":1198.92,"currency":"EUR","taxed":false},{"id":3,"unit":"Semiannually","price":2323.68,"currency":"EUR","taxed":false},{"id":4,"unit":"Annually","price":4449.6,"currency":"EUR","taxed":false},{"id":5,"unit":"Hourly","price":0.661,"currency":"EUR","taxed":false}],"slug":"example-9002","specs":{"cpus":{"count":2,"name":"2x E5-2650v4","cores":24,"threads":48,"frequency":2.3,"unit":"GHz"},"memory":{"count":1,"total":96,"unit":"GB","name":"96GB ECC REG DDR4 "},"storage":[{"count":2,"name":"SSD 480GB","size":480,"unit":"GB","type":"SSD"}],"nics":{"name":"10Gbps"},"bandwidth":{"name":"60TB"}},"title":"2x E5-2650v4","type":"baremetal"},
{"available_regions":[{"id":1,"location":"Exampleland, Northfield","name":"Northfield","region_iso_2":"XA","slug":"XA-Northfield","spot_qty":0,"stock_qty":0},{"id":2,"location":"Sampleland, Eastport","name":"Eastport","region_iso_2":"XB","slug":"XB-Eastport","spot_qty":0,"stock_qty":0}],"category":"large","href":"/plans/example-9003","id":9003,"name":"2x AMD EPYC 7443","pricing":[{"id":1,"unit":"Monthly","price":268.0,"currency":"EUR","taxed":false},{"id":2,"unit":"Quarterly","price":779.88,"currency":"EUR","taxed":false},{"id":3,"unit":"Semiannually","price":1511.52,"currency":"EUR","taxed":false},{"id":4,"unit":"Annually","price":2894.4,"currency":"EUR","taxed":false},{"id":5,"unit":"Hourly","price":0.429,"currency":"EUR","taxed":false}],"slug":"example-9003","specs":{"cpus":{"count":2,"name":"2x AMD EPYC 7443 48c/96t - 2.85GHz","cores":48,"threads":96,"frequency":2.85,"max_frequency":4.0,"unit":"GHz"},"memory":{"count":1,"total":192,"unit":"GB","name":"192GB ECC REG DDR4"},"storage":[{"count":2,"name":"NVMe 800GB","size":800,"unit":"GB","type":"NVME"}],"nics":{"name":"10Gbps"},"bandwidth":{"name":"60TB"}},"title":"2x AMD EPYC 7443","type":"baremetal"},
{"available_regions":[{"id":1,"location":"Exampleland, Northfield","name":"Northfield","region_iso_2":"XA","slug":"XA-Northfield","spot_qty":0,"stock_qty":57}],"category":"Virtual examples","href":"/plans/example-9900","id":9900,"name":"Example VPS","pricing":[{"id":1,"unit":"Monthly","price":6.0,"currency":"EUR","taxed":false}],"slug":"example-9900","specs":{"cpus":{"count":1,"name":"1 vCore","cores":1,"threads":1,"frequency":0.0,"unit":"GHz"},"memory":{"count":1,"total":2,"unit":"GB","name":"2GB"},"storage":[{"count":1,"name":"SSD 30GB","size":30,"unit":"GB","type":"SSD"}],"nics":{"name":"1Gbps"},"bandwidth":{"name":"3TB"}},"title":"Example VPS","type":"vps"}
]`

// cherryRawSample is two plans as the API sends them, with a software list and bgp blocks. All of it is made up, with
// documentation addresses (RFC 5737) and a documentation ASN (RFC 5398), so the file holds no real address.
const cherryRawSample = `[
{"id":9001,"type":"baremetal","specs":{"cpus":{"count":1,"name":"E3-1275v6","cores":4,"threads":8},"memory":{"total":24,"unit":"GB"},"storage":[{"count":1,"size":480,"unit":"GB","type":"SSD"}]},"pricing":[{"unit":"Monthly","price":37.0,"currency":"EUR"}],"available_regions":[{"region_iso_2":"XA","slug":"XA-Northfield","stock_qty":3,"bgp":{"hosts":["192.0.2.10"],"asn":64496}}],"softwares":[{"image":{"name":"Example OS","slug":"example_os"}}]},
{"id":9002,"type":"baremetal","specs":{"cpus":{"count":2,"name":"2x E5-2650v4","cores":24,"threads":48},"memory":{"total":96,"unit":"GB"},"storage":[{"count":2,"size":480,"unit":"GB","type":"SSD"}]},"pricing":[{"unit":"Monthly","price":412.0,"currency":"EUR"}],"available_regions":[{"region_iso_2":"XA","slug":"XA-Northfield","stock_qty":0,"bgp":{"hosts":["192.0.2.11"],"asn":64496}},{"region_iso_2":"XB","slug":"XB-Eastport","stock_qty":0,"bgp":{"hosts":["192.0.2.12"],"asn":64496}}],"softwares":[{"image":{"name":"Example OS","slug":"example_os"}}]}
]`

func cherryOffer(id string, cpu offer.CPU, ramGB int, disks []offer.Disk, country, slug string, cents int64, stock int) offer.Offer {
	return offer.Offer{
		ID:           id + "@" + slug,
		CPU:          cpu,
		RAMGB:        ramGB,
		Disks:        disks,
		Location:     offer.Location{Country: country, Site: slug},
		Price:        offer.Money{AmountMinor: cents, Currency: offer.EUR},
		Availability: offer.Availability{Available: stock > 0, Quantity: ptr(stock)},
	}
}

func TestCherryParseJSON(t *testing.T) {
	got, err := cherryservers.ParseJSON([]byte(cherrySample))
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	e3 := offer.CPU{Name: "E3-1275v6", Sockets: 1, Stated: &offer.CPUCounts{Cores: 4, Threads: 8}}
	e5 := offer.CPU{Name: "2x E5-2650v4", Sockets: 2, Stated: &offer.CPUCounts{Cores: 24, Threads: 48}}
	epyc := offer.CPU{Name: "2x AMD EPYC 7443 48c/96t - 2.85GHz", Sockets: 2, Stated: &offer.CPUCounts{Cores: 48, Threads: 96}}
	ssd480 := func(n int) []offer.Disk { return []offer.Disk{{Count: n, SizeGB: 480, Kind: offer.SSD}} }
	nvme := []offer.Disk{{Count: 2, SizeGB: 800, Kind: offer.NVMe}}
	checkOffers(t, got, []offer.Offer{
		cherryOffer("9001", e3, 24, ssd480(1), "XA", "XA-Northfield", 3700, 3),
		cherryOffer("9002", e5, 96, ssd480(2), "XA", "XA-Northfield", 41200, 0),
		cherryOffer("9002", e5, 96, ssd480(2), "XB", "XB-Eastport", 41200, 0),
		cherryOffer("9003", epyc, 192, nvme, "XA", "XA-Northfield", 26800, 0),
		cherryOffer("9003", epyc, 192, nvme, "XB", "XB-Eastport", 26800, 0),
	})
}

func TestCherryParseRejects(t *testing.T) {
	cases := []struct {
		name, body, wantInError string
	}{
		{"no plans", `[]`, "no plans"},
		{"monthly price in dollars", `[{"id":1,"type":"baremetal","specs":{"cpus":{"count":1,"name":"E3-1275v6","cores":4,"threads":8},"memory":{"total":24,"unit":"GB"},"storage":[]},"pricing":[{"unit":"Monthly","price":37.0,"currency":"USD"}],"available_regions":[{"region_iso_2":"XC","slug":"XC-Southgate","stock_qty":1}]}]`, "USD"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := cherryservers.ParseJSON([]byte(c.body))
			if err == nil || !strings.Contains(err.Error(), c.wantInError) {
				t.Fatalf("error = %v, want one mentioning %q", err, c.wantInError)
			}
		})
	}
}

func TestCherryFixture(t *testing.T) {
	transport := newFixtureTransport(filepath.Join("testdata", "cherry-servers"))
	offers, err := cherryservers.New(httpclient.New(transport)).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	checkFixtureOffers(t, offers)
}

func TestCherryTrim(t *testing.T) {
	recorded := map[string][]byte{cherryservers.URL: []byte(cherryRawSample)}
	trimmed, err := cherryservers.New(nil).Trim(recorded, map[string]bool{"9002@XB-Eastport": true})
	if err != nil {
		t.Fatalf("Trim: %v", err)
	}
	body := string(trimmed[cherryservers.URL])
	if strings.Contains(body, `"softwares"`) || strings.Contains(body, `"bgp"`) {
		t.Error("the trimmed plans still hold softwares or bgp")
	}
	offers, err := cherryservers.ParseJSON([]byte(body))
	if err != nil {
		t.Fatalf("ParseJSON of the trimmed plans: %v", err)
	}
	// Trim keeps whole plans, so both of plan 9002's regions stay.
	if got, want := sortedIDs(offers), []string{"9002@XA-Northfield", "9002@XB-Eastport"}; !slices.Equal(got, want) {
		t.Errorf("trimmed plans hold %v, want %v", got, want)
	}
}

func TestCherryTrimRefusesAnEmptyKeep(t *testing.T) {
	recorded := map[string][]byte{cherryservers.URL: []byte(cherryRawSample)}
	if _, err := cherryservers.New(nil).Trim(recorded, map[string]bool{"9001@XA-Northfield": false}); err == nil {
		t.Error("Trim accepted a keep set with no plan in it")
	}
}

func TestCherryTrimRefusesUnrecordedPlans(t *testing.T) {
	recorded := map[string][]byte{cherryservers.URL: []byte(cherryRawSample)}
	if _, err := cherryservers.New(nil).Trim(recorded, map[string]bool{"9999@XA-Northfield": true}); err == nil {
		t.Error("Trim accepted a keep set with no plan in the recorded plans")
	}
}

// cherryPlan builds a one-plan body in which the named field is replaced by the given JSON, so each case changes
// exactly one field.
func cherryPlan(field, value string) []byte {
	fields := map[string]string{
		"id":          `9001`,
		"memory":      `{"total":24,"unit":"GB"}`,
		"storage":     `[{"count":1,"size":480,"unit":"GB","type":"SSD"}]`,
		"pricing":     `[{"unit":"Monthly","price":37.0,"currency":"EUR"}]`,
		"countryCode": `"XA"`,
		"slug":        `"XA-Northfield"`,
	}
	fields[field] = value
	return []byte(`[{"id":` + fields["id"] + `,"type":"baremetal","specs":{"cpus":{"count":1,"name":"E3-1275v6","cores":4,"threads":8},` +
		`"memory":` + fields["memory"] + `,"storage":` + fields["storage"] + `},"pricing":` + fields["pricing"] +
		`,"available_regions":[{"region_iso_2":` + fields["countryCode"] + `,"slug":` + fields["slug"] + `,"stock_qty":1}]}]`)
}

func TestCherryParseJSONFieldsThatDoNotConvert(t *testing.T) {
	cases := []struct {
		name, field, value string
		wantValid          bool
		check              func(t *testing.T, o offer.Offer)
	}{
		{name: "RAM not in GB", field: "memory", value: `{"total":24,"unit":"MB"}`},
		{name: "monthly price missing", field: "pricing", value: `[{"unit":"Hourly","price":0.059,"currency":"EUR"}]`},
		{name: "monthly price in exponent form", field: "pricing", value: `[{"unit":"Monthly","price":1e3,"currency":"EUR"}]`},
		{name: "country code empty", field: "countryCode", value: `""`, check: func(t *testing.T, o offer.Offer) {
			if o.Location.Country != "" {
				t.Errorf("country = %q, want empty", o.Location.Country)
			}
		}},
		{name: "plan ID missing", field: "id", value: `null`, check: wantEmptyID},
		{name: "region slug empty", field: "slug", value: `""`, check: wantEmptyID},
		{name: "storage size not convertible", field: "storage", value: `[{"count":1,"size":480.5555,"unit":"GB","type":"SSD"}]`,
			wantValid: true, check: wantNoDisks},
		{name: "storage without a count", field: "storage", value: `[{"size":480,"unit":"GB","type":"SSD"}]`,
			wantValid: true, check: wantNoDisks},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			offers, err := cherryservers.ParseJSON(cherryPlan(c.field, c.value))
			if err != nil || len(offers) != 1 {
				t.Fatalf("ParseJSON = %v, %v, want one offer", offers, err)
			}
			if c.check != nil {
				c.check(t, offers[0])
			}
			if valid := offers[0].Validate() == nil; valid != c.wantValid {
				t.Errorf("Validate(%s) = %v, want valid = %t", describe(offers[0]), offers[0].Validate(), c.wantValid)
			}
		})
	}
}

func wantNoDisks(t *testing.T, o offer.Offer) {
	t.Helper()
	if len(o.Disks) != 0 {
		t.Errorf("disks = %v, want none", o.Disks)
	}
}

// wantEmptyID checks that a plan ID or region slug that is missing leaves the whole offer ID empty, not a fragment
// such as "@XA-Northfield" that would pass Validate.
func wantEmptyID(t *testing.T, o offer.Offer) {
	t.Helper()
	if o.ID != "" {
		t.Errorf("ID = %q, want empty", o.ID)
	}
}

func TestCherryTrimRefusesAnEmptyRecording(t *testing.T) {
	if _, err := cherryservers.New(nil).Trim(map[string][]byte{}, map[string]bool{"9002@XB-Eastport": true}); err == nil {
		t.Error("Trim accepted a recording without the plans")
	}
}
