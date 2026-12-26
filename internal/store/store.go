// Package store holds the current snapshot of offers of each source and answers queries over all of them.
package store

import (
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// MatchedOffer is an offer with its CPU looked up. CPU.Sockets is at least 1. Entry is nil when the CPU is unmatched. An
// offer from the store has the Entry of the store's own table.
type MatchedOffer struct {
	offer.Offer
	Entry *cpuwiki.Entry
}

// Cores returns the cores of the whole server, and false when the CPU is unmatched.
func (o MatchedOffer) Cores() (int, bool) {
	if o.Entry == nil {
		return 0, false
	}
	return o.CPU.Sockets * o.Entry.CoresPerSocket, true
}

// Threads returns the threads of the whole server, and false when the CPU is unmatched.
func (o MatchedOffer) Threads() (int, bool) {
	if o.Entry == nil {
		return 0, false
	}
	return o.CPU.Sockets * o.Entry.ThreadsPerSocket, true
}

// CPUYear returns the CPU's release year, and false when the CPU is unmatched.
func (o MatchedOffer) CPUYear() (int, bool) {
	if o.Entry == nil {
		return 0, false
	}
	return o.Entry.Year, true
}

// Snapshot is everything that one source offered at one fetch.
type Snapshot struct {
	Source, Provider string
	FetchedAt        time.Time
	Offers           []MatchedOffer
}

// Listing is one offer in an answer, with where it comes from and when it was fetched.
type Listing struct {
	MatchedOffer
	Source, Provider string
	FetchedAt        time.Time
}

// Store holds the CPU table and one snapshot for each source, whose offers are matched with that table. Its methods may
// be called from several goroutines at once.
type Store struct {
	// Without this lock, two writers would copy the same contents, and the later one would drop what the other wrote.
	writing sync.Mutex
	// Stored contents are never changed, so a query reads them without a lock and sees one table and whole snapshots.
	current atomic.Pointer[contents]
}

// contents are what the store holds at one moment. Every Entry in the snapshots is from the table.
type contents struct {
	table     *cpuwiki.Table
	snapshots map[string]Snapshot
}

// New returns a store with the table and without any snapshot.
func New(table *cpuwiki.Table) *Store {
	s := &Store{}
	s.current.Store(&contents{table: table, snapshots: map[string]Snapshot{}})
	return s
}

// Table returns the table of the last SetTable, or that of New.
func (s *Store) Table() *cpuwiki.Table {
	return s.current.Load().table
}

// SetTable puts the table in the place of the last one and matches the held offers again, because the next fetch of a
// source can be hours away.
func (s *Store) SetTable(table *cpuwiki.Table) {
	s.writing.Lock()
	defer s.writing.Unlock()
	held := s.current.Load().snapshots
	next := make(map[string]Snapshot, len(held))
	for source, snapshot := range held {
		next[source] = snapshot.matchedWith(table)
	}
	s.current.Store(&contents{table: table, snapshots: next})
}

// Replace puts the snapshot in the place of its source's last one. It sets each Entry again, because the table can have
// changed since the caller matched the offers. It doesn't write to the caller's offers, but the store keeps their disks
// and pointers, so the caller must not change those afterwards.
func (s *Store) Replace(snapshot Snapshot) {
	s.writing.Lock()
	defer s.writing.Unlock()
	current := s.current.Load()
	next := maps.Clone(current.snapshots)
	next[snapshot.Source] = snapshot.matchedWith(current.table)
	s.current.Store(&contents{table: current.table, snapshots: next})
}

// matchedWith returns the snapshot with each CPU looked up in the table. Its slice of offers is a new one, because
// queries can still read the old one.
func (s Snapshot) matchedWith(table *cpuwiki.Table) Snapshot {
	matched := make([]MatchedOffer, len(s.Offers))
	for i, o := range s.Offers {
		matched[i] = MatchedOffer{Offer: o.Offer, Entry: table.Match(o.CPU.Name).Entry}
	}
	s.Offers = matched
	return s
}
