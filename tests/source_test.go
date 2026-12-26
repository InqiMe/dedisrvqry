package tests

import (
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/source"
)

// TestAllAsksOnlyTheseHosts keeps the program from asking a host whose rules nobody has read, or one that forbids it.
// Before you add a host here, read https://<host>/robots.txt and the provider's terms. The test sees only the requests
// that go through the client it hands out, and it answers 404 to all of them. So it misses a source that doesn't use
// that client, and a host that a source asks only after a good answer or after an error other than this 404. A redirect
// leads the client nowhere, because it follows none.
func TestAllAsksOnlyTheseHosts(t *testing.T) {
	want := []string{"www.hetzner.com"}
	asked := map[string]bool{}
	client := httpclient.New(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		asked[req.URL.Host] = true
		return response(req, http.StatusNotFound, nil, nil), nil
	}))
	for _, s := range source.All(client, slog.New(slog.DiscardHandler)) {
		// The 404 makes a source with a fallback ask for that as well. The error it ends with doesn't matter.
		_, _ = s.Fetch(t.Context())
	}
	if got := slices.Sorted(maps.Keys(asked)); !slices.Equal(got, want) {
		t.Errorf("the sources ask %v, want %v", got, want)
	}
}
