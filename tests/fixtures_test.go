package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/offer"
)

func fixture(t *testing.T, source, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", source, name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return body
}

func offersByID(t *testing.T, offers []offer.Offer) map[string]offer.Offer {
	t.Helper()
	byID := make(map[string]offer.Offer, len(offers))
	for _, o := range offers {
		if _, repeated := byID[o.ID]; repeated {
			t.Errorf("ID %s appears twice", o.ID)
		}
		byID[o.ID] = o
	}
	return byID
}

// checkOffers compares by ID, so a source may return its offers in any order.
func checkOffers(t *testing.T, got, want []offer.Offer) {
	t.Helper()
	gotByID := offersByID(t, got)
	wantByID := offersByID(t, want)
	if len(gotByID) != len(wantByID) {
		t.Errorf("got %d offers, want %d", len(gotByID), len(wantByID))
	}
	for _, w := range wantByID {
		g, ok := gotByID[w.ID]
		if !ok {
			t.Errorf("offer %s is missing", w.ID)
			continue
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("offer %s:\n got %s\nwant %s", w.ID, describe(g), describe(w))
		}
	}
}

// checkFixtureOffers checks what every source's fixture must give: some offers, each valid and with disks, under
// unique IDs. Disks are checked because a storage cell that stops parsing would otherwise go unnoticed: Validate does
// not look at them.
func checkFixtureOffers(t *testing.T, offers []offer.Offer) {
	t.Helper()
	if len(offers) == 0 {
		t.Fatal("the fixture gave no offers")
	}
	offersByID(t, offers)
	for _, o := range offers {
		if err := o.Validate(); err != nil {
			t.Errorf("invalid offer: %v", err)
		}
		if len(o.Disks) == 0 {
			t.Errorf("offer %s has no disks", o.ID)
		}
	}
}

// describe follows the pointers, which a plain %v of an offer would print as addresses.
func describe(o offer.Offer) string {
	b, err := json.Marshal(o)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func sortedIDs(offers []offer.Offer) []string {
	ids := make([]string, 0, len(offers))
	for _, o := range offers {
		ids = append(ids, o.ID)
	}
	slices.Sort(ids)
	return ids
}

// ptr returns a pointer to v, for the optional fields of an expected offer.
func ptr[T any](v T) *T {
	return &v
}
