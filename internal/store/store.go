// Package store holds the current snapshot of offers of each source and answers queries over all of them.
package store

import (
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/cputable"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// MatchedOffer is an offer with its CPU looked up. CPU.Sockets is at least 1. Entry is nil when the CPU is unmatched.
type MatchedOffer struct {
	offer.Offer
	Entry *cputable.Entry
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

// Store holds one snapshot for each source. Its methods may be called from several goroutines at once.
type Store struct {
	// Without this lock, two writers would copy the same map, and the later one would drop the other's snapshot.
	writing sync.Mutex
	// A stored map is never changed, so a query reads it without a lock and sees each snapshot whole.
	snapshots atomic.Pointer[map[string]Snapshot]
}

// New returns a store without any snapshot.
func New() *Store {
	s := &Store{}
	s.snapshots.Store(&map[string]Snapshot{})
	return s
}

// Replace puts the snapshot in the place of its source's last one. The store keeps the offers as they are, so the caller
// must not change them afterwards.
func (s *Store) Replace(snapshot Snapshot) {
	s.writing.Lock()
	defer s.writing.Unlock()
	next := maps.Clone(*s.snapshots.Load())
	next[snapshot.Source] = snapshot
	s.snapshots.Store(&next)
}
