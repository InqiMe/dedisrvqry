// Package offer defines the offer of a server in the one form that every source gives, says what makes one valid, and
// reads the amounts and sizes that feeds write as text.
package offer

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Offer is one server configuration that a source lists now at one site, for one price.
type Offer struct {
	ID           string // The ID is unique within the source.
	CPU          CPU
	RAMGB        int
	Disks        []Disk
	Location     Location
	Price        Money  // The price is monthly and excludes VAT.
	SetupFee     *Money // It is nil when the source states no setup fee, and a stated zero is a zero.
	Availability Availability
}

type CPU struct {
	Name string // The name is as the provider writes it.
	// A source that states a socket count sets it, and it then wins. Otherwise it is 0 and the name decides.
	Sockets int
	Stated  *CPUCounts // These are the provider's own totals, set only when the source has figures it can trust.
}

// A provider's stated counts are never served; they only check the CPU table.
type CPUCounts struct {
	Cores   int
	Threads int // It is 0 when the provider states the cores alone.
}

type DiskKind string

const (
	NVMe DiskKind = "nvme"
	SSD  DiskKind = "ssd"
	HDD  DiskKind = "hdd"
)

// SizeGB is the size of one disk in decimal gigabytes, as providers state them.
type Disk struct {
	Count  int
	SizeGB int
	Kind   DiskKind
}

type Location struct {
	Country string // The country is an ISO 3166-1 alpha-2 code, such as "DE".
	Site    string // The site is the provider's own code or name for the data centre or region.
}

// Only EUR is accepted, so Validate refuses any other ISO 4217 code.
type Currency string

const EUR Currency = "EUR"

// Money is an amount in cents.
type Money struct {
	AmountMinor int64
	Currency    Currency
}

type Availability struct {
	Available     bool
	Quantity      *int // Only Cherry Servers states the stock at the site.
	LeadTimeHours *int // No source of this repository states a delivery time.
}

// AnyValid reports whether at least one offer passes Validate.
func AnyValid(offers []Offer) bool {
	return slices.ContainsFunc(offers, func(o Offer) bool { return o.Validate() == nil })
}

var countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

// IsCountryCode reports whether code has the form of an ISO 3166-1 alpha-2 code, which is two capital letters.
func IsCountryCode(code string) bool {
	return countryPattern.MatchString(code)
}

func (o Offer) Validate() error {
	switch {
	case o.ID == "":
		return errors.New("offer has no ID")
	case o.CPU.Name == "":
		return fmt.Errorf("offer %s has no CPU name", o.ID)
	case o.RAMGB <= 0:
		return fmt.Errorf("offer %s has no RAM", o.ID)
	case o.Price.Currency != EUR || o.Price.AmountMinor <= 0:
		return fmt.Errorf("offer %s has no price in euros", o.ID)
	case o.SetupFee != nil && (o.SetupFee.Currency != EUR || o.SetupFee.AmountMinor < 0):
		return fmt.Errorf("offer %s has a setup fee that is negative or not in euros", o.ID)
	case !IsCountryCode(o.Location.Country):
		return fmt.Errorf("offer %s has no two-letter country, got %q", o.ID, o.Location.Country)
	}
	return nil
}
