package tests

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// exampleStore holds the offers that the query cases are written for. An ID is unique only within its source, and beta's
// ID sorts before those of alpha, so a tie that is broken by ID without the source shows. a3 is given before a2, so their
// order in an answer can't come from the order in which they were given. a1 has two sockets, so the order by cores isn't
// the order by year, and a sort that takes one for the other shows. a3 and a4 have no matched CPU, so their cores and
// year are unknown. a4 is the cheaper one and is given after a3, so an answer that has them in this order has compared
// their prices, and hasn't taken the order in which they were given or that of their IDs.
func exampleStore(t *testing.T) *store.Store {
	t.Helper()
	const ryzen, core, unknown = "AMD Ryzen 9 5950X", "Intel Core i7-6700", "Intel Atom N2800"
	offered := func(id string, euros int64, ramGB, sockets int, country string, available bool,
		cpu string) store.MatchedOffer {
		return store.MatchedOffer{Offer: offer.Offer{
			ID:           id,
			CPU:          offer.CPU{Name: cpu, Sockets: sockets},
			RAMGB:        ramGB,
			Location:     offer.Location{Country: country},
			Price:        offer.Money{AmountMinor: euros * 100, Currency: offer.EUR},
			Availability: offer.Availability{Available: available},
		}}
	}
	// No offer has the Ryzen 7 3700X. It is there so that a vendor has several processors.
	s := store.New(readCPUTable(t, cputableHeader+
		"ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1\n"+
		"ryzen-3700x,amd,Ryzen 7,Ryzen 7 3700X,2019,8,16,test page,1\n"+
		"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n"))
	s.Replace(store.Snapshot{Source: "alpha", Provider: "p", Offers: []store.MatchedOffer{
		offered("a1", 50, 64, 2, "DE", true, ryzen),
		offered("a3", 40, 64, 1, "DE", true, unknown),
		offered("a2", 40, 32, 2, "FI", true, core),
		offered("a4", 30, 64, 1, "LT", true, unknown),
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
	s := exampleStore(t)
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
	const writers, replacements, offers, readers = 8, 500, 5, 2
	everything := store.Query{Limit: writers * offers}
	// holds reports whether there are count listings and all of them carry the number.
	holds := func(listings []store.Listing, count, number int) bool {
		return len(listings) == count &&
			!slices.ContainsFunc(listings, func(l store.Listing) bool { return l.RAMGB != number })
	}
	s := store.New(matchTable(t))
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

// TestStoreKeepsWhatComesDuringSetTable guards that a change of the table loses no list that arrives beside it. Matching
// the many offers of one source takes long enough for several lists to arrive meanwhile.
func TestStoreKeepsWhatComesDuringSetTable(t *testing.T) {
	const rounds, heldOffers, lists = 5, 200, 20
	older := readCPUTable(t, cputableHeader+"core-i7-6700,intel,Core i7,Core i7-6700,2014,4,8,test page,1\n")
	newer := readCPUTable(t, cputableHeader+"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n")
	snapshot := func(source string, count int) store.Snapshot {
		offers := make([]store.MatchedOffer, count)
		for i := range offers {
			offers[i].ID, offers[i].CPU = strconv.Itoa(i), offer.CPU{Name: "Intel Core i7-6700", Sockets: 1}
		}
		return store.Snapshot{Source: source, Offers: offers}
	}
	for range rounds {
		s := store.New(older)
		s.Replace(snapshot("held", heldOffers))
		var writing sync.WaitGroup
		writing.Go(func() { s.SetTable(newer) })
		writing.Go(func() {
			for list := range lists {
				s.Replace(snapshot("list"+strconv.Itoa(list), 1))
			}
		})
		writing.Wait()
		// An offer that was matched with the older table has the year 2014.
		page := s.Query(store.Query{CPUYear: store.Range{Min: new(int64(2015))}, Limit: 1})
		if page.Total != heldOffers+lists {
			t.Fatalf("the store shows %d offers with the newer table, want %d", page.Total, heldOffers+lists)
		}
	}
}

// TestStoreMatchesWithItsTable guards that a new table reaches every offer, also those that the next fetch won't bring
// for hours. A list can be matched with the old table while the new one comes in, and the store must not keep that.
func TestStoreMatchesWithItsTable(t *testing.T) {
	// The new table has another year for the first CPU, lacks the second and adds the third.
	older := readCPUTable(t, cputableHeader+
		"core-i7-6700,intel,Core i7,Core i7-6700,2014,4,8,test page,1\n"+
		"epyc-7402,amd,EPYC,EPYC 7402,2019,24,48,test page,1\n")
	newer := readCPUTable(t, cputableHeader+
		"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n"+
		"ryzen-9950x,amd,Ryzen 9,Ryzen 9 9950X,2024,16,32,test page,1\n")
	const olderYears, newerYears = "core 2014, epyc 2019, ryzen 0", "core 2015, epyc 0, ryzen 2024"
	// years names the year of each offer in the order of their IDs, and 0 for an offer without an entry.
	years := func(offers []store.MatchedOffer) string {
		var found []string
		for _, o := range offers {
			year, _ := o.CPUYear()
			found = append(found, o.ID+" "+strconv.Itoa(year))
		}
		slices.Sort(found)
		return strings.Join(found, ", ")
	}
	shown := func(page store.Page) string {
		var offers []store.MatchedOffer
		for _, listing := range page.Listings {
			offers = append(offers, listing.MatchedOffer)
		}
		return years(offers)
	}
	everything := store.Query{Limit: 10}
	// fetched is what a fetch gives, matched with the older table.
	fetched := func() store.Snapshot {
		snapshot := store.Snapshot{Source: "alpha"}
		for id, cpu := range map[string]string{"core": "Intel Core i7-6700", "epyc": "AMD EPYC 7402",
			"ryzen": "AMD Ryzen 9 9950X"} {
			snapshot.Offers = append(snapshot.Offers, store.MatchedOffer{
				Offer: offer.Offer{ID: id, CPU: offer.CPU{Name: cpu, Sockets: 1}}, Entry: older.Match(cpu).Entry})
		}
		return snapshot
	}

	t.Run("a new table for an offer that is held", func(t *testing.T) {
		s, snapshot := store.New(older), fetched()
		s.Replace(snapshot)
		before := s.Query(everything)
		s.SetTable(newer)
		if got := shown(s.Query(everything)); got != newerYears {
			t.Errorf("after SetTable the store shows %q, want %q", got, newerYears)
		}
		if s.Table() != newer {
			t.Error("Table doesn't give the new table")
		}
		// A reader may still be writing the earlier page into its answer.
		if got := shown(before); got != olderYears {
			t.Errorf("after SetTable the page from before shows %q, want still %q", got, olderYears)
		}
	})
	t.Run("a new table between a fetch and its Replace", func(t *testing.T) {
		s, snapshot := store.New(older), fetched()
		s.SetTable(newer)
		s.Replace(snapshot)
		if got := shown(s.Query(everything)); got != newerYears {
			t.Errorf("after Replace the store shows %q, want %q", got, newerYears)
		}
		// The collector still holds this slice.
		if got := years(snapshot.Offers); got != olderYears {
			t.Errorf("after Replace the caller's offers show %q, want still %q", got, olderYears)
		}
	})
}

// TestStoreAfterPanicInSetTable guards that a change of the table that breaks off changes nothing and gives the lock
// back. The program goes on after such a panic, and with a lock that is held for ever, no list would reach the store.
func TestStoreAfterPanicInSetTable(t *testing.T) {
	table := matchTable(t)
	s := store.New(table)
	snapshot := store.Snapshot{Source: "alpha", Offers: []store.MatchedOffer{
		{Offer: offer.Offer{ID: "a", CPU: offer.CPU{Name: "Intel Core i7-6700", Sockets: 1}}}}}
	s.Replace(snapshot)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("SetTable took a nil table, so this test shows nothing")
			}
		}()
		s.SetTable(nil) // Looking up a held offer in it panics.
	}()
	if s.Table() != table {
		t.Error("the store has another table than before")
	}
	replaced := make(chan struct{})
	go func() {
		defer close(replaced)
		s.Replace(snapshot)
	}()
	select {
	case <-replaced:
	case <-time.After(10 * time.Second):
		t.Fatal("Replace still waits for the lock")
	}
	if listings := s.Query(store.Query{Limit: 10}).Listings; len(listings) != 1 || listings[0].Entry == nil {
		t.Errorf("the store shows %+v, want the offer with its entry", listings)
	}
}
