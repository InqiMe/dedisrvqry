package store

import (
	"cmp"
	"slices"
)

// Range is inclusive at both ends, and a nil end is open.
type Range struct{ Min, Max *int64 }

// SortKey names the value that a query sorts by.
type SortKey int

const (
	SortPrice SortKey = iota
	SortRAM
	SortCores
	SortCPUYear
)

// Query selects, sorts and pages offers. An empty list and an open range select everything. An offer with an unmatched
// CPU has no known cores and no known year, so a range on either that has an end leaves it out.
//
// An offer whose sort value is unknown comes after all others, ascending and descending. Offers that the sort value
// doesn't tell apart are ordered by price, then source, then ID, always ascending.
type Query struct {
	Providers, Sources, Countries, CPUVendors []string
	PriceCents, RAMGB, Cores, CPUYear         Range
	Available                                 *bool
	Sort                                      SortKey
	Descending                                bool
	Limit, Offset                             int
}

// Page is the part of the selected offers that a query's Offset and Limit name. Total counts all selected offers.
// Listings is empty and not nil when the page holds no offer.
type Page struct {
	Listings []Listing
	Total    int
}

// Query returns the page of the offers that q selects, in q's order. Limit and Offset must not be negative. The listings
// are read-only, because their slices and pointers are those of the stored snapshot, which other queries read.
func (s *Store) Query(q Query) Page {
	selected := []Listing{}
	for _, snapshot := range s.current.Load().snapshots {
		for _, o := range snapshot.Offers {
			listing := Listing{
				MatchedOffer: o,
				Source:       snapshot.Source,
				Provider:     snapshot.Provider,
				FetchedAt:    snapshot.FetchedAt,
			}
			if q.selects(listing) {
				selected = append(selected, listing)
			}
		}
	}
	slices.SortFunc(selected, q.compare)
	// Each is limited to what is there before they are added, so a huge offset or limit can't overflow.
	first := min(q.Offset, len(selected))
	last := first + min(q.Limit, len(selected)-first)
	return Page{Listings: selected[first:last], Total: len(selected)}
}

func (q Query) selects(l Listing) bool {
	cores, coresKnown := l.Cores()
	year, yearKnown := l.CPUYear()
	return allows(q.Providers, l.Provider) &&
		allows(q.Sources, l.Source) &&
		allows(q.Countries, l.Location.Country) &&
		(len(q.CPUVendors) == 0 || l.Entry != nil && slices.Contains(q.CPUVendors, l.Entry.Vendor)) &&
		q.PriceCents.holds(l.Price.AmountMinor, true) &&
		q.RAMGB.holds(int64(l.RAMGB), true) &&
		q.Cores.holds(int64(cores), coresKnown) &&
		q.CPUYear.holds(int64(year), yearKnown) &&
		(q.Available == nil || *q.Available == l.Availability.Available)
}

// compare orders by the sort key, and then by price, source and ID, which together differ for any two offers.
func (q Query) compare(a, b Listing) int {
	return cmp.Or(
		q.compareSortValues(a, b),
		cmp.Compare(a.Price.AmountMinor, b.Price.AmountMinor),
		cmp.Compare(a.Source, b.Source),
		cmp.Compare(a.ID, b.ID),
	)
}

func (q Query) compareSortValues(a, b Listing) int {
	x, xKnown := q.Sort.value(a.MatchedOffer)
	y, yKnown := q.Sort.value(b.MatchedOffer)
	switch {
	// An unknown value comes last in both directions, so this is decided before the direction.
	case xKnown != yKnown:
		if xKnown {
			return -1
		}
		return 1
	case q.Descending:
		return cmp.Compare(y, x)
	}
	return cmp.Compare(x, y)
}

// value returns the offer's value under the key, and false when it is unknown.
func (k SortKey) value(o MatchedOffer) (int64, bool) {
	switch k {
	case SortRAM:
		return int64(o.RAMGB), true
	case SortCores:
		cores, known := o.Cores()
		return int64(cores), known
	case SortCPUYear:
		year, known := o.CPUYear()
		return int64(year), known
	}
	return o.Price.AmountMinor, true
}

// allows reports whether the list lets the value through. An empty list asks for nothing, so it lets every value through.
func allows(list []string, value string) bool {
	return len(list) == 0 || slices.Contains(list, value)
}

// holds reports whether the value lies in the range. An unknown value passes only a range that is open at both ends.
func (r Range) holds(value int64, known bool) bool {
	if r.Min == nil && r.Max == nil {
		return true
	}
	return known && (r.Min == nil || value >= *r.Min) && (r.Max == nil || value <= *r.Max)
}
