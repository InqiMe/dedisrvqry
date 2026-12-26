package tests

import (
	"math"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/cputable"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// exampleStore holds the offers that the query cases are written for. An ID is unique only within its source, and beta's
// ID sorts before those of alpha, so a tie that is broken by ID without the source shows. a3 is given before a2, so their
// order in an answer can't come from the order in which they were given. a1 has two sockets, so the order by cores isn't
// the order by year, and a sort that takes one for the other shows. a3 and a4 have no matched CPU, so their cores and
// year are unknown. a4 is the cheaper one and is given after a3, so an answer that has them in this order has compared
// their prices, and hasn't taken the order in which they were given or that of their IDs.
func exampleStore() *store.Store {
	ryzen := &cputable.Entry{Vendor: "amd", Year: 2020, CoresPerSocket: 16, ThreadsPerSocket: 32}
	core := &cputable.Entry{Vendor: "intel", Year: 2015, CoresPerSocket: 4, ThreadsPerSocket: 8}
	offered := func(id string, euros int64, ramGB, sockets int, country string, available bool,
		entry *cputable.Entry) store.MatchedOffer {
		return store.MatchedOffer{
			Offer: offer.Offer{
				ID:           id,
				CPU:          offer.CPU{Sockets: sockets},
				RAMGB:        ramGB,
				Location:     offer.Location{Country: country},
				Price:        offer.Money{AmountMinor: euros * 100, Currency: offer.EUR},
				Availability: offer.Availability{Available: available},
			},
			Entry: entry,
		}
	}
	s := store.New()
	s.Replace(store.Snapshot{Source: "alpha", Provider: "p", Offers: []store.MatchedOffer{
		offered("a1", 50, 64, 2, "DE", true, ryzen),
		offered("a3", 40, 64, 1, "DE", true, nil),
		offered("a2", 40, 32, 2, "FI", true, core),
		offered("a4", 30, 64, 1, "LT", true, nil),
	}})
	s.Replace(store.Snapshot{Source: "beta", Provider: "q", Offers: []store.MatchedOffer{
		offered("a0", 40, 128, 1, "LT", false, ryzen),
	}})
	return s
}

func TestStoreQuery(t *testing.T) {
	between := func(low, high int64) store.Range { return store.Range{Min: new(low), Max: new(high)} }
	atLeast := func(low int64) store.Range { return store.Range{Min: new(low)} }
	atMost := func(high int64) store.Range { return store.Range{Max: new(high)} }
	s := exampleStore()
	tests := []struct {
		name  string
		query store.Query // A limit of 0 stands for 10.
		ids   []string
		total int
	}{
		{"no filter", store.Query{}, []string{"a4", "a2", "a3", "a0", "a1"}, 5},
		{"price from 40.00 to 40.00", store.Query{PriceCents: between(4000, 4000)}, []string{"a2", "a3", "a0"}, 3},
		{"price up to 39.99", store.Query{PriceCents: atMost(3999)}, []string{"a4"}, 1},
		{"RAM from 64 to 64", store.Query{RAMGB: between(64, 64)}, []string{"a4", "a3", "a1"}, 3},
		{"cores from 0", store.Query{Cores: atLeast(0)}, []string{"a2", "a0", "a1"}, 3},
		{"cores from 8 to 8", store.Query{Cores: between(8, 8)}, []string{"a2"}, 1},
		{"year up to 2015", store.Query{CPUYear: atMost(2015)}, []string{"a2"}, 1},
		{"year from 2016", store.Query{CPUYear: atLeast(2016)}, []string{"a0", "a1"}, 2},
		{"countries DE, FI", store.Query{Countries: []string{"DE", "FI"}}, []string{"a2", "a3", "a1"}, 3},
		{"makers amd, intel", store.Query{CPUVendors: []string{"amd", "intel"}}, []string{"a2", "a0", "a1"}, 3},
		{"provider p and maker amd", store.Query{Providers: []string{"p"}, CPUVendors: []string{"amd"}},
			[]string{"a1"}, 1},
		{"source beta", store.Query{Sources: []string{"beta"}}, []string{"a0"}, 1},
		{"available true", store.Query{Available: new(true)}, []string{"a4", "a2", "a3", "a1"}, 4},
		{"available false", store.Query{Available: new(false)}, []string{"a0"}, 1},
		{"by price, descending", store.Query{Descending: true}, []string{"a1", "a2", "a3", "a0", "a4"}, 5},
		{"by RAM, descending", store.Query{Sort: store.SortRAM, Descending: true},
			[]string{"a0", "a4", "a3", "a1", "a2"}, 5},
		{"by cores", store.Query{Sort: store.SortCores}, []string{"a2", "a0", "a1", "a4", "a3"}, 5},
		{"by cores, descending", store.Query{Sort: store.SortCores, Descending: true},
			[]string{"a1", "a0", "a2", "a4", "a3"}, 5},
		{"by year", store.Query{Sort: store.SortCPUYear}, []string{"a2", "a0", "a1", "a4", "a3"}, 5},
		{"by year, descending", store.Query{Sort: store.SortCPUYear, Descending: true},
			[]string{"a0", "a1", "a2", "a4", "a3"}, 5},
		{"offset 1, limit 2", store.Query{Offset: 1, Limit: 2}, []string{"a2", "a3"}, 5},
		{"offset 5", store.Query{Offset: 5}, nil, 5},
		{"offset beyond any list", store.Query{Offset: math.MaxInt, Limit: 200}, nil, 5},
		{"limit beyond any list", store.Query{Offset: 1, Limit: math.MaxInt}, []string{"a2", "a3", "a0", "a1"}, 5},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			if query.Limit == 0 {
				query.Limit = 10
			}
			page := s.Query(query)
			var ids []string
			for _, listing := range page.Listings {
				ids = append(ids, listing.ID)
			}
			if !slices.Equal(ids, test.ids) || page.Total != test.total {
				t.Errorf("got %v of %d, want %v of %d", ids, page.Total, test.ids, test.total)
			}
			if page.Listings == nil {
				t.Error("the list is nil, which an answer in JSON would write as null")
			}
		})
	}
}

// TestStoreConsistentSnapshots guards the synchronisation, under the race detector. Each writer replaces the snapshot of
// its own source again and again, and every offer of a snapshot carries the number of the replacement as its RAM.
func TestStoreConsistentSnapshots(t *testing.T) {
	// A lost snapshot shows only until its writer's next replacement, so the writer looks just before that one, which
	// gives the others all the time in between to put an old snapshot back. The look right after Replace guards that the
	// new snapshot is visible when Replace returns.
	const writers, replacements, offers, readers = 8, 500, 50, 2
	everything := store.Query{Limit: writers * offers}
	// holds reports whether there are count listings and all of them carry the number.
	holds := func(listings []store.Listing, count, number int) bool {
		return len(listings) == count &&
			!slices.ContainsFunc(listings, func(l store.Listing) bool { return l.RAMGB != number })
	}
	s := store.New()
	written := make(chan struct{})
	var writing, reading sync.WaitGroup
	for writer := range writers {
		source := "source" + strconv.Itoa(writer)
		// Nobody else writes this source, so anything older than the number was put back by another writer.
		shows := func(number int) bool {
			return holds(s.Query(store.Query{Sources: []string{source}, Limit: offers}).Listings, offers, number)
		}
		writing.Go(func() {
			for number := 1; number <= replacements; number++ {
				snapshot := store.Snapshot{Source: source, Offers: make([]store.MatchedOffer, offers)}
				for i := range snapshot.Offers {
					snapshot.Offers[i].ID = strconv.Itoa(i)
					snapshot.Offers[i].RAMGB = number
				}
				if number > 1 && !shows(number-1) {
					t.Errorf("writers in order: %s lost replacement %d before the next one", source, number-1)
					return
				}
				s.Replace(snapshot)
				if !shows(number) {
					t.Errorf("writers in order: %s doesn't show replacement %d right after it", source, number)
					return
				}
			}
		})
	}
	for range readers {
		reading.Go(func() {
			for {
				select {
				case <-written:
					return
				default:
				}
				numbers, counts := map[string]int{}, map[string]int{}
				for _, listing := range s.Query(everything).Listings {
					if number, seen := numbers[listing.Source]; seen && number != listing.RAMGB {
						t.Errorf("whole snapshots: %s shows replacements %d and %d in one page",
							listing.Source, number, listing.RAMGB)
						return
					}
					numbers[listing.Source] = listing.RAMGB
					counts[listing.Source]++
				}
				for source, count := range counts {
					if count != offers {
						t.Errorf("whole snapshots: %s shows %d of the %d offers of its snapshot", source, count, offers)
						return
					}
				}
			}
		})
	}
	writing.Wait()
	close(written)
	reading.Wait()
	if page := s.Query(everything); !holds(page.Listings, writers*offers, replacements) {
		t.Errorf("after the writers: %d listings, not all of replacement %d", len(page.Listings), replacements)
	}
}
