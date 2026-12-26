package tests

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner"
)

func TestHetznerSiteCountry(t *testing.T) {
	cases := []struct {
		site, want string
		ok         bool
	}{
		{"FSN9-DC91", "DE", true},
		{"NBG9-DC92", "DE", true},
		{"HEL9-DC94", "FI", true},
		{"ASH", "", false},
		{"FS", "", false},
		{"", "", false},
		{"fsn9-dc91", "", false},
	}
	for _, c := range cases {
		if got, ok := hetzner.SiteCountry(c.site); got != c.want || ok != c.ok {
			t.Errorf("SiteCountry(%q) = %q, %v; want %q, %v", c.site, got, ok, c.want, c.ok)
		}
	}
	if got, ok := hetzner.CountryCode("Finland"); got != "FI" || !ok {
		t.Errorf("CountryCode(Finland) = %q, %v", got, ok)
	}
	if _, ok := hetzner.CountryCode("Atlantis"); ok {
		t.Error("CountryCode(Atlantis) found a country")
	}
}

func TestHetznerParseRAM(t *testing.T) {
	cases := []struct {
		cell    string
		want    int
		wantErr bool
	}{
		{"96 GB DDR5 ECC reg.", 96, false},
		{"48 GB DDR4", 48, false},
		{"48GB", 0, true},
		{"0 GB", 0, true},
	}
	for _, c := range cases {
		got, err := hetzner.ParseRAM(c.cell)
		if got != c.want || (err != nil) != c.wantErr {
			t.Errorf("ParseRAM(%q) = %d, %v; want %d, an error: %v", c.cell, got, err, c.want, c.wantErr)
		}
	}
}

func TestHetznerParseDisks(t *testing.T) {
	cases := []struct {
		cell    string
		want    []offer.Disk
		wantErr bool
	}{
		{"2x 600 GB SSD", []offer.Disk{{Count: 2, SizeGB: 600, Kind: offer.SSD}}, false},
		{"2x 1.65 TB NVMe Datacenter Edition", []offer.Disk{{Count: 2, SizeGB: 1650, Kind: offer.NVMe}}, false},
		{"2x 3 TB NVMe, 6x 14 TB HDD", []offer.Disk{
			{Count: 2, SizeGB: 3000, Kind: offer.NVMe}, {Count: 6, SizeGB: 14000, Kind: offer.HDD}}, false},
		{"7x 13.0 TB Enterprise HDD, 3x 800 GB Datacenter SSD", []offer.Disk{
			{Count: 7, SizeGB: 13000, Kind: offer.HDD}, {Count: 3, SizeGB: 800, Kind: offer.SSD}}, false},
		{"12x 14.0 TB Enterprise HDD", []offer.Disk{{Count: 12, SizeGB: 14000, Kind: offer.HDD}}, false},
		{"two disks", nil, true},
		{"2x 512 GB Tape", nil, true},
		{"0x 1 TB SSD", nil, true},
		{"2x 0 GB SSD", nil, true},
		{"99999999999999999999x 1 TB SSD", nil, true},
		{"", nil, true},
		{"2x 1 TB NVMe,", nil, true},
	}
	for _, c := range cases {
		got, err := hetzner.ParseDisks(c.cell)
		if !reflect.DeepEqual(got, c.want) || (err != nil) != c.wantErr {
			t.Errorf("ParseDisks(%q) = %+v, %v; want %+v, an error: %v", c.cell, got, err, c.want, c.wantErr)
		}
	}
}

const hetznerTableSample = "# Notes before the table\n\n" +
	"| ID | CPU | EUR/month |\n" +
	"|---:|---|---:|\n" +
	"| 1 | Intel Core i7-6700 | 63.30 |\n" +
	"| 2 | AMD Ryzen 5 3600 | 54.30 |\n"

func TestHetznerReadTable(t *testing.T) {
	rows, err := hetzner.ReadTable([]byte(hetznerTableSample), "EUR/month", "ID")
	want := []map[string]string{{"EUR/month": "63.30", "ID": "1"}, {"EUR/month": "54.30", "ID": "2"}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Errorf("ReadTable = %v, %v; want %v", rows, err, want)
	}
	if _, err := hetzner.ReadTable([]byte(hetznerTableSample), "ID", "Locations"); err == nil || !strings.Contains(err.Error(), `"Locations"`) {
		t.Errorf("ReadTable with a missing column: error %v, want one naming the column", err)
	}
	if _, err := hetzner.ReadTable([]byte("| ID | CPU |\n|---|---|\n"), "ID"); err == nil || !strings.Contains(err.Error(), "no rows") {
		t.Errorf("ReadTable with an empty table: error %v, want one saying it has no rows", err)
	}
}

func TestHetznerTrimRows(t *testing.T) {
	rowKey := regexp.MustCompile(`^\|\s*(\d+)\s*\|`)
	got := hetzner.TrimRows([]byte(hetznerTableSample), rowKey, func(key string) bool { return key == "2" })
	want := "# Notes before the table\n\n" +
		"| ID | CPU | EUR/month |\n" +
		"|---:|---|---:|\n" +
		"| 2 | AMD Ryzen 5 3600 | 54.30 |\n"
	if string(got) != want {
		t.Errorf("TrimRows kept:\n%s\nwant:\n%s", got, want)
	}
}
