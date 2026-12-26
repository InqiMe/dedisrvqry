package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/auction"
)

// The two servers below are made up, in the form of the feed. auctionJSONSample puts them in a feed with a small
// "filter" field.
const auctionServerFSN = `{"Id":9000101,"Hardware":{"CPU":{"Name":"Intel Core i7-6700","CoreCount":1},"RAM":{"RealSize":12288,"Size":24,"SizeUnit":"GB","Amount":2,"ecc":false},"Storage":{"RealSize":1200,"Size":600,"SizeUnit":"GB","Amount":2,"Disks":["600 GB SSD","600 GB SSD"],"Details":{"nvme":[],"sata":[600,600],"hdd":[],"general":[600]}}},"Prices":{"monthly":{"EUR":61,"USD":71},"hourly":{"EUR":0.0977,"USD":0.1138},"setup":{"EUR":0,"USD":0},"fixed":false},"IPPrices":{"monthly":{"EUR":2.3,"USD":2.6},"hourly":{"EUR":0.0037,"USD":0.0042},"Amount":1},"Details":{"Datacenter":{"Name":"FSN9-DC91","Datacenter":"#FSN9-DC91"}}}`
const auctionServerHEL = `{"Id":9000102,"Hardware":{"CPU":{"Name":"Intel Core i7-7700","CoreCount":1},"RAM":{"RealSize":12288,"Size":48,"SizeUnit":"GB","Amount":4,"ecc":false},"Storage":{"RealSize":24576,"Size":6144,"SizeUnit":"GB","Amount":4,"Disks":["800 GB SSD","800 GB SSD","800 GB SSD","6.0 TB Enterprise HDD"],"Details":{"nvme":[800],"sata":[800,800],"hdd":[6000],"general":[800,6000]}}},"Prices":{"monthly":{"EUR":74,"USD":86},"hourly":{"EUR":0.1186,"USD":0.1378},"setup":{"EUR":0,"USD":0},"fixed":false},"IPPrices":{"monthly":{"EUR":2.3,"USD":2.6},"hourly":{"EUR":0.0037,"USD":0.0042},"Amount":1},"Details":{"Datacenter":{"Name":"HEL9-DC94","Datacenter":"#HEL9-DC94"}}}`
const auctionJSONSample = `{"filter":{"freetext":""},"server":[` + auctionServerFSN + "," + auctionServerHEL + `],"serverCount":2}`

func auctionOffer(id, cpu string, ramGB int, disks []offer.Disk, country, site string, cents int64) offer.Offer {
	return offer.Offer{
		ID:           id,
		CPU:          offer.CPU{Name: cpu},
		RAMGB:        ramGB,
		Disks:        disks,
		Location:     offer.Location{Country: country, Site: site},
		Price:        offer.Money{AmountMinor: cents, Currency: offer.EUR},
		SetupFee:     &offer.Money{AmountMinor: 0, Currency: offer.EUR},
		Availability: offer.Availability{Available: true},
	}
}

func TestAuctionParseJSON(t *testing.T) {
	got, err := auction.ParseJSON([]byte(auctionJSONSample))
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	// The price adds the IPv4 address (2.30 EUR) to the JSON's monthly price, as the Markdown twin does.
	checkOffers(t, got, []offer.Offer{
		auctionOffer("9000101", "Intel Core i7-6700", 24,
			[]offer.Disk{{Count: 2, SizeGB: 600, Kind: offer.SSD}}, "DE", "FSN9-DC91", 6330),
		auctionOffer("9000102", "Intel Core i7-7700", 48,
			[]offer.Disk{{Count: 1, SizeGB: 800, Kind: offer.NVMe}, {Count: 2, SizeGB: 800, Kind: offer.SSD},
				{Count: 1, SizeGB: 6000, Kind: offer.HDD}},
			"FI", "HEL9-DC94", 7630),
	})
}

// Each case changes one field of the first server, by replacing text in its JSON.
func TestAuctionParseJSONFieldThatDoesNotConvert(t *testing.T) {
	tests := []struct {
		name        string
		replace     [][2]string
		wantErr     bool         // The feed does not parse at all.
		wantInvalid bool         // The offer parses but fails Validate.
		wantDisks   []offer.Disk // Checked when not nil.
		wantCents   int64        // Checked when not zero.
	}{
		{name: "unknown datacenter", wantInvalid: true,
			replace: [][2]string{{`"Name":"FSN9-DC91"`, `"Name":"XXX1-DC1"`}}},
		{name: "monthly price without EUR", wantInvalid: true,
			replace: [][2]string{{`"monthly":{"EUR":61,"USD":71}`, `"monthly":{"USD":71}`}}},
		// Without the number of addresses, the price would be served without the address that every server comes with.
		{name: "number of IPv4 addresses missing", wantInvalid: true,
			replace: [][2]string{{`"USD":0.0042},"Amount":1}`, `"USD":0.0042},"Count":1}`}}},
		{name: "no IPv4 address stated", wantCents: 6100,
			replace: [][2]string{{`"USD":0.0042},"Amount":1}`, `"USD":0.0042},"Amount":0}`}}},
		// A number that does not fit the field's Go type fails the whole feed, not just the offer.
		{name: "RAM size with a fraction", wantErr: true,
			replace: [][2]string{{`"Size":24,"SizeUnit"`, `"Size":24.5,"SizeUnit"`}}},
		{name: "RAM in another unit", wantInvalid: true,
			replace: [][2]string{{`"Size":24,"SizeUnit":"GB"`, `"Size":24,"SizeUnit":"TB"`}}},
		{name: "disk size that is not a size",
			replace:   [][2]string{{`"sata":[600,600]`, `"sata":[600,1e3]`}},
			wantDisks: []offer.Disk{{Count: 1, SizeGB: 600, Kind: offer.SSD}}},
		// The IPv4 price rounds to 2.31 and the monthly price to 61.00, each half up, before they are added.
		{name: "prices with more than two decimals", wantCents: 6331,
			replace: [][2]string{
				{`"monthly":{"EUR":61,`, `"monthly":{"EUR":61.004,`},
				{`"IPPrices":{"monthly":{"EUR":2.3,`, `"IPPrices":{"monthly":{"EUR":2.305,`},
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := auctionServerFSN
			for _, r := range tc.replace {
				if strings.Count(server, r[0]) != 1 {
					t.Fatalf("%q does not occur exactly once in the server", r[0])
				}
				server = strings.Replace(server, r[0], r[1], 1)
			}
			offers, err := auction.ParseJSON([]byte(`{"server":[` + server + `]}`))
			if tc.wantErr {
				if err == nil {
					t.Fatal("ParseJSON accepted the feed")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseJSON: %v", err)
			}
			if len(offers) != 1 {
				t.Fatalf("got %d offers, want 1", len(offers))
			}
			o := offers[0]
			if invalid := o.Validate() != nil; invalid != tc.wantInvalid {
				t.Errorf("Validate failed = %v, want %v for %s", invalid, tc.wantInvalid, describe(o))
			}
			if tc.wantDisks != nil && !reflect.DeepEqual(o.Disks, tc.wantDisks) {
				t.Errorf("disks %+v, want %+v", o.Disks, tc.wantDisks)
			}
			if tc.wantCents != 0 && o.Price.AmountMinor != tc.wantCents {
				t.Errorf("price %d cents, want %d", o.Price.AmountMinor, tc.wantCents)
			}
		})
	}
}

func TestAuctionParseJSONRejectsAnEmptyFeed(t *testing.T) {
	if _, err := auction.ParseJSON([]byte(`{"server":[],"serverCount":0}`)); err == nil {
		t.Error("ParseJSON accepted a feed without servers")
	}
}

func TestAuctionJSONFixture(t *testing.T) {
	offers, err := auction.ParseJSON(fixture(t, "hetzner-auction", "live_data_sb.json"))
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	checkFixtureOffers(t, offers)
}

// auctionMarkdownSample holds the two servers of auctionJSONSample as the Markdown twin writes them.
const auctionMarkdownSample = "# Made-up server auction\n\n" +
	"- Prices exclude VAT. No setup fee.\n\n" +
	"| ID | CPU | RAM | Storage | Location | Extras | EUR/month | USD/month | Next price drop (UTC) |\n" +
	"|---:|---|---|---|---|---|---:|---:|---|\n" +
	"| 9000101 | Intel Core i7-6700 | 24 GB DDR4 | 2x 600 GB SSD | Exampletown, DE (FSN9-DC91) |  | 63.30 | 73.60 | 2030-01-01 04:00 |\n" +
	"| 9000102 | Intel Core i7-7700 | 48 GB DDR4 | 3x 800 GB SSD, 1x 6.0 TB Enterprise HDD | Sampleville, FI (HEL9-DC94) | GPU Example GPU 100 | 76.30 | 88.60 | 2030-01-01 02:00 |\n"

func TestAuctionParseMarkdown(t *testing.T) {
	got, err := auction.ParseMarkdown([]byte(auctionMarkdownSample))
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	// The twin writes the NVMe drive of 9000102 as SSD.
	checkOffers(t, got, []offer.Offer{
		auctionOffer("9000101", "Intel Core i7-6700", 24,
			[]offer.Disk{{Count: 2, SizeGB: 600, Kind: offer.SSD}}, "DE", "FSN9-DC91", 6330),
		auctionOffer("9000102", "Intel Core i7-7700", 48,
			[]offer.Disk{{Count: 3, SizeGB: 800, Kind: offer.SSD}, {Count: 1, SizeGB: 6000, Kind: offer.HDD}},
			"FI", "HEL9-DC94", 7630),
	})
}

func TestAuctionParseMarkdownRejectsAnEmptyTable(t *testing.T) {
	empty := "| ID | CPU | RAM | Storage | Location | EUR/month |\n|---|---|---|---|---|---|\n"
	if _, err := auction.ParseMarkdown([]byte(empty)); err == nil {
		t.Error("ParseMarkdown accepted a table without servers")
	}
}

// diskSizes lists every disk's size, so the twins can be compared without the disk kinds the Markdown twin lacks.
func diskSizes(disks []offer.Disk) []int {
	var sizes []int
	for _, d := range disks {
		for range d.Count {
			sizes = append(sizes, d.SizeGB)
		}
	}
	slices.Sort(sizes)
	return sizes
}

func TestAuctionFixtureTwinsAgree(t *testing.T) {
	fromJSON, err := auction.ParseJSON(fixture(t, "hetzner-auction", "live_data_sb.json"))
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	fromMarkdown, err := auction.ParseMarkdown(fixture(t, "hetzner-auction", "live_data_sb.md"))
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	checkFixtureOffers(t, fromMarkdown)
	markdownByID := offersByID(t, fromMarkdown)
	jsonByID := offersByID(t, fromJSON)
	if !slices.Equal(sortedIDs(fromJSON), sortedIDs(fromMarkdown)) {
		t.Errorf("the twins list different servers: JSON %v, Markdown %v", sortedIDs(fromJSON), sortedIDs(fromMarkdown))
	}
	for id, j := range jsonByID {
		m, ok := markdownByID[id]
		if !ok {
			continue
		}
		if j.CPU != m.CPU || j.RAMGB != m.RAMGB || j.Location != m.Location || j.Price != m.Price ||
			!reflect.DeepEqual(j.SetupFee, m.SetupFee) || !slices.Equal(diskSizes(j.Disks), diskSizes(m.Disks)) {
			t.Errorf("server %s differs:\n JSON %s\n  .md %s", id, describe(j), describe(m))
		}
	}
}

func TestAuctionFetchFallsBackOnlyForAGoneOrChangedFeed(t *testing.T) {
	fromJSON, err := auction.ParseJSON(fixture(t, "hetzner-auction", "live_data_sb.json"))
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	fromMarkdown, err := auction.ParseMarkdown(fixture(t, "hetzner-auction", "live_data_sb.md"))
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	want := map[string][]offer.Offer{"json": fromJSON, "markdown": fromMarkdown}
	cases := []struct {
		name          string
		jsonStatus    int
		jsonBody      string
		wantErrStatus int    // The status of the expected error, or 0 when Fetch must succeed.
		wantFrom      string // The feed the offers must come from, either "json" or "markdown".
		wantReason    string // A part of the warning's reason, when the offers come from the Markdown twin.
	}{
		{name: "JSON feed works", wantFrom: "json"},
		{name: "JSON feed not found", jsonStatus: http.StatusNotFound, wantFrom: "markdown", wantReason: "404 Not Found"},
		{name: "JSON feed gone", jsonStatus: http.StatusGone, wantFrom: "markdown", wantReason: "410 Gone"},
		{name: "JSON feed does not parse", jsonBody: "{", wantFrom: "markdown", wantReason: "auction JSON: "},
		{name: "JSON feed has no valid offer", jsonBody: `{"server":[{"Id":1}]}`, wantFrom: "markdown",
			wantReason: "no valid offer"},
		{name: "JSON feed redirects", jsonStatus: http.StatusMovedPermanently, wantErrStatus: http.StatusMovedPermanently},
		{name: "rate limited", jsonStatus: http.StatusTooManyRequests, wantErrStatus: http.StatusTooManyRequests},
		{name: "server error", jsonStatus: http.StatusServiceUnavailable, wantErrStatus: http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			transport := newFixtureTransport(filepath.Join("testdata", "hetzner-auction"))
			if c.jsonStatus != 0 {
				transport.status[auction.JSONURL] = c.jsonStatus
			}
			if c.jsonBody != "" {
				transport.body[auction.JSONURL] = []byte(c.jsonBody)
			}
			var log bytes.Buffer
			auctionSource := auction.New(httpclient.New(transport), slog.New(slog.NewJSONHandler(&log, nil)))
			offers, err := auctionSource.Fetch(context.Background())
			markdownRequests := transport.count(auction.MarkdownURL)
			if c.wantFrom == "markdown" {
				// Unmarshal also fails on no line and on two.
				var warning struct{ Level, Msg, Reason string }
				if err := json.Unmarshal(log.Bytes(), &warning); err != nil || warning.Level != "WARN" ||
					warning.Msg != "the auction was read from its Markdown twin" ||
					!strings.Contains(warning.Reason, c.wantReason) {
					t.Errorf("log = %q, want one warning whose reason says %q", log.String(), c.wantReason)
				}
			} else if log.Len() != 0 {
				t.Errorf("log = %q, want no warning", log.String())
			}
			if c.wantErrStatus != 0 {
				var statusErr *httpclient.StatusError
				if !errors.As(err, &statusErr) || statusErr.StatusCode != c.wantErrStatus {
					t.Fatalf("error = %v, want status %d", err, c.wantErrStatus)
				}
				if markdownRequests != 0 {
					t.Errorf("the Markdown twin was requested %d times after a %d", markdownRequests, c.wantErrStatus)
				}
				return
			}
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			wantMarkdownRequests := map[string]int{"json": 0, "markdown": 1}[c.wantFrom]
			if markdownRequests != wantMarkdownRequests {
				t.Errorf("Markdown requests = %d, want %d", markdownRequests, wantMarkdownRequests)
			}
			if !reflect.DeepEqual(offers, want[c.wantFrom]) {
				t.Errorf("the offers did not come from the %s feed", c.wantFrom)
			}
		})
	}
}

func TestAuctionTrim(t *testing.T) {
	cases := []struct {
		name     string
		markdown string
		keep     []string
		want     []string
	}{
		{"keeps the given server in both twins", auctionMarkdownSample, []string{"9000102"}, []string{"9000102"}},
		{"drops a server whose twins disagree on its price",
			strings.Replace(auctionMarkdownSample, "| 63.30 |", "| 62.30 |", 1),
			[]string{"9000101", "9000102"}, []string{"9000102"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorded := map[string][]byte{
				auction.JSONURL:     []byte(auctionJSONSample),
				auction.MarkdownURL: []byte(c.markdown),
			}
			keep := map[string]bool{}
			for _, id := range c.keep {
				keep[id] = true
			}
			trimmed, err := auction.New(nil, slog.New(slog.DiscardHandler)).Trim(recorded, keep)
			if err != nil {
				t.Fatalf("Trim: %v", err)
			}
			if strings.Contains(string(trimmed[auction.JSONURL]), `"filter"`) {
				t.Error("the trimmed JSON still holds filter")
			}
			fromJSON, err := auction.ParseJSON(trimmed[auction.JSONURL])
			if err != nil {
				t.Fatalf("ParseJSON of the trimmed feed: %v", err)
			}
			fromMarkdown, err := auction.ParseMarkdown(trimmed[auction.MarkdownURL])
			if err != nil {
				t.Fatalf("ParseMarkdown of the trimmed twin: %v", err)
			}
			if got := sortedIDs(fromJSON); !slices.Equal(got, c.want) {
				t.Errorf("trimmed JSON holds %v, want %v", got, c.want)
			}
			if got := sortedIDs(fromMarkdown); !slices.Equal(got, c.want) {
				t.Errorf("trimmed Markdown holds %v, want %v", got, c.want)
			}
		})
	}
}

// Each case changes one cell of the first server in auctionMarkdownSample.
func TestAuctionParseMarkdownCellThatDoesNotConvert(t *testing.T) {
	tests := []struct {
		name        string
		old, new    string
		wantInvalid bool // The offer parses but fails Validate.
		wantNoDisks bool // The offer has no disks.
	}{
		{name: "RAM in GiB", old: "| 24 GB DDR4 |", new: "| 24 GiB DDR4 |", wantInvalid: true},
		{name: "price with a decimal comma", old: "| 63.30 |", new: "| 63,30 |", wantInvalid: true},
		{name: "location without a site code", old: "Exampletown, DE (FSN9-DC91)", new: "Exampletown, DE", wantInvalid: true},
		{name: "storage of an unknown kind", old: "2x 600 GB SSD", new: "2x 600 GB Optane", wantNoDisks: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(auctionMarkdownSample, tc.old) != 1 {
				t.Fatalf("%q does not occur exactly once in the sample", tc.old)
			}
			body := strings.Replace(auctionMarkdownSample, tc.old, tc.new, 1)
			offers, err := auction.ParseMarkdown([]byte(body))
			if err != nil {
				t.Fatalf("ParseMarkdown: %v", err)
			}
			o := offersByID(t, offers)["9000101"]
			if invalid := o.Validate() != nil; invalid != tc.wantInvalid {
				t.Errorf("Validate failed = %v, want %v for %s", invalid, tc.wantInvalid, describe(o))
			}
			if noDisks := len(o.Disks) == 0; noDisks != tc.wantNoDisks {
				t.Errorf("no disks = %v, want %v for %s", noDisks, tc.wantNoDisks, describe(o))
			}
		})
	}
}

func TestAuctionTrimRefusesWhenNoServerIsLeft(t *testing.T) {
	cases := []struct {
		name     string
		markdown string
		keep     map[string]bool
	}{
		{"keep names none", auctionMarkdownSample, map[string]bool{}},
		{"keep names an unknown ID", auctionMarkdownSample, map[string]bool{"1": true}},
		{"both twins disagree on all", strings.Replace(auctionMarkdownSample, "| 63.30 |", "| 62.30 |", 1),
			map[string]bool{"9000101": true}},
	}
	for _, c := range cases {
		recorded := map[string][]byte{
			auction.JSONURL:     []byte(auctionJSONSample),
			auction.MarkdownURL: []byte(c.markdown),
		}
		if _, err := auction.New(nil, slog.New(slog.DiscardHandler)).Trim(recorded, c.keep); err == nil {
			t.Errorf("%s: Trim returned no error", c.name)
		}
	}
}

func TestAuctionTrimRefusesAnEmptyRecording(t *testing.T) {
	if _, err := auction.New(nil, slog.New(slog.DiscardHandler)).Trim(map[string][]byte{}, map[string]bool{"9000101": true}); err == nil {
		t.Error("Trim accepted a recording with neither twin in it")
	}
}
