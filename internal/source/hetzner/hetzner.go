// Package hetzner holds what Hetzner's two sources share: the countries of Hetzner's sites, and the way Hetzner's
// Markdown feeds write their tables, RAM and disks.
package hetzner

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/InqiMe/dedisrvqry/internal/markdowntable"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// Hetzner's site codes begin with the three letters of the city, followed by a number and a data centre, as in
// "FSN9-DC91".
var siteCountries = map[string]string{"FSN": "DE", "NBG": "DE", "HEL": "FI"}

func SiteCountry(site string) (string, bool) {
	if len(site) < 3 {
		return "", false
	}
	country, ok := siteCountries[site[:3]]
	return country, ok
}

var countryNames = map[string]string{"Germany": "DE", "Finland": "FI"}

// CountryCode maps a country name as the regular line-up writes it to its two-letter code.
func CountryCode(name string) (string, bool) {
	code, ok := countryNames[strings.TrimSpace(name)]
	return code, ok
}

// ReadTable returns each row of the first table as a map from the named columns to their cells. A table without
// rows is an error, because an empty feed would otherwise look like a feed with nothing on offer.
func ReadTable(body []byte, names ...string) ([]map[string]string, error) {
	table, err := markdowntable.Parse(body)
	if err != nil {
		return nil, err
	}
	columns, err := table.Columns(names...)
	if err != nil {
		return nil, err
	}
	if len(table.Rows) == 0 {
		return nil, errors.New("the table has no rows")
	}
	rows := make([]map[string]string, 0, len(table.Rows))
	for _, row := range table.Rows {
		cells := make(map[string]string, len(names))
		for i, name := range names {
			cells[name] = row[columns[i]]
		}
		rows = append(rows, cells)
	}
	return rows, nil
}

// TrimRows drops the table rows whose key keep rejects and leaves every other line as it is. The first group of
// rowKey captures a row's key, such as a server ID. It must match only data rows, so that the header and the separator
// row are always kept.
func TrimRows(body []byte, rowKey *regexp.Regexp, keep func(key string) bool) []byte {
	var b bytes.Buffer
	for line := range bytes.Lines(body) {
		if m := rowKey.FindSubmatch(line); m != nil && !keep(string(m[1])) {
			continue
		}
		b.Write(line)
	}
	return b.Bytes()
}

var ramPattern = regexp.MustCompile(`^(\d+) GB\b`)

// ParseRAM reads the gigabytes at the start of a RAM cell. The words after them name the memory type and are ignored.
func ParseRAM(cell string) (int, error) {
	m := ramPattern.FindStringSubmatch(strings.TrimSpace(cell))
	if m == nil {
		return 0, fmt.Errorf("RAM %q is not in GB", cell)
	}
	gigabytes, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, fmt.Errorf("RAM %q: %w", cell, err)
	}
	if gigabytes < 1 {
		return 0, fmt.Errorf("RAM %q is not at least 1 GB", cell)
	}
	return gigabytes, nil
}

var diskPattern = regexp.MustCompile(`^(\d+)x (\d+(?:\.\d+)?) (GB|TB) (.+)$`)

// ParseDisks reads a storage cell such as "2x 1 TB NVMe, 4x 22 TB HDD". The kind is found among the words after the
// size, which can also carry a product name such as "Datacenter Edition".
func ParseDisks(cell string) ([]offer.Disk, error) {
	var disks []offer.Disk
	for _, part := range strings.Split(cell, ",") {
		m := diskPattern.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			return nil, fmt.Errorf("disks %q: %q is not like \"2x 512 GB SSD\"", cell, part)
		}
		count, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("disks %q: %w", cell, err)
		}
		size, err := offer.ParseSizeGB(m[2], m[3])
		if err != nil {
			return nil, fmt.Errorf("disks %q: %w", cell, err)
		}
		if count < 1 {
			return nil, fmt.Errorf("disks %q: %q has no disks", cell, part)
		}
		kind, err := diskKind(m[4])
		if err != nil {
			return nil, fmt.Errorf("disks %q: %w", cell, err)
		}
		disks = append(disks, offer.Disk{Count: count, SizeGB: size, Kind: kind})
	}
	return disks, nil
}

// diskKind tests NVMe first so that a cell naming both words, such as "NVMe SSD", reads as the more specific kind.
func diskKind(words string) (offer.DiskKind, error) {
	w := strings.ToLower(words)
	switch {
	case strings.Contains(w, "nvme"):
		return offer.NVMe, nil
	case strings.Contains(w, "hdd"):
		return offer.HDD, nil
	case strings.Contains(w, "ssd"):
		return offer.SSD, nil
	}
	return "", fmt.Errorf("%q names no disk kind", words)
}
