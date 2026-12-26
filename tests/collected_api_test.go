package tests

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/cpudata"
	"github.com/InqiMe/dedisrvqry/internal/cpumatch"
	"github.com/InqiMe/dedisrvqry/internal/cputable"
	"github.com/InqiMe/dedisrvqry/internal/httpapi"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source"
	"github.com/InqiMe/dedisrvqry/internal/source/cherryservers"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/auction"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/dedicated"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// collectedAPI is collectAPI for files from which every source has offers.
func collectedAPI(t *testing.T, root string, table *cputable.Table) *httpapi.API {
	t.Helper()
	api, statuses := collectAPI(t, root, table)
	demandOffers(t, statuses)
	return api
}

// demandOffers ends the test when a source has no offers, and says why.
func demandOffers(t *testing.T, statuses []collect.Status) {
	t.Helper()
	for _, status := range statuses {
		if status.Offers == 0 {
			t.Fatalf("%s has no offers: %s", status.Source, status.LastError)
		}
	}
}

// collectAPI is fetchOnce over the sources of source.All and Cherry Servers. The program doesn't ask Cherry Servers, but
// its test data has what Hetzner's lacks: a quantity, a server that is sold out and no setup fee.
func collectAPI(t *testing.T, root string, table *cputable.Table) (*httpapi.API, []collect.Status) {
	t.Helper()
	cherry := cherryservers.New(fixtureClient(root, "cherry-servers"))
	return fetchOnce(t, append(fixtureSources(root), cherry), table)
}

// fixtureClient returns a client whose requests are answered from the files in <root>/<name>/, so nothing is sent.
func fixtureClient(root, name string) *httpclient.Client {
	return httpclient.New(newFixtureTransport(filepath.Join(root, name)))
}

// fixtureSources returns the sources of source.All, each answered from the files in <root>/<source>/.
func fixtureSources(root string) []collect.Source {
	logger := slog.New(slog.DiscardHandler)
	var sources []collect.Source
	for i, s := range source.All(nil, logger) {
		sources = append(sources, source.All(fixtureClient(root, s.Name()), logger)[i])
	}
	return sources
}

// fetchOnce returns the API after the first fetch of each source, with the sources' statuses. The offers' CPUs are
// looked up in table.
func fetchOnce(t *testing.T, sources []collect.Source, table *cputable.Table) (*httpapi.API, []collect.Status) {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	offers := store.New()
	var collector *collect.Collector
	synctest.Test(t, func(t *testing.T) {
		collector = collect.New(sources, cpumatch.New(table), offers, logger)
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			collector.Run(ctx)
		}()
		// Reading a file doesn't count as waiting, so every source has finished its first fetch when this returns.
		synctest.Wait()
		cancel()
		<-stopped
	})
	return httpapi.New(offers, collector.Statuses, table, logger), collector.Statuses()
}

// TestChangedFormat guards against a provider that renames a field or writes a value in a new way. Where every offer
// still passes Validate, the API would serve every offer without that detail, and the health answer would say "ok",
// unless the whole feed were checked. Where no offer passes, the health answer has to say why.
func TestChangedFormat(t *testing.T) {
	lacking := func(detail string) func([]offer.Offer) string {
		return func(listed []offer.Offer) string {
			return fmt.Sprintf("not one of the %d offers has %s", len(listed), detail)
		}
	}
	cases := []struct {
		name         string
		source, file string // The source whose feed is changed, and the feed's file in testdata/<source>.
		parse        func([]byte) ([]offer.Offer, error)
		change       *strings.Replacer
		reason       func(listed []offer.Offer) string // What health says, given the offers of the changed feed.
	}{
		{"disk lists renamed", "hetzner-auction", "live_data_sb.json", auction.ParseJSON,
			strings.NewReplacer(`"nvme":`, `"nvme_disks":`, `"sata":`, `"sata_disks":`, `"hdd":`, `"hdd_disks":`),
			lacking("a disk")},
		// With one list renamed, the other two still give many offers some of their disks.
		{"NVMe list renamed", "hetzner-auction", "live_data_sb.json", auction.ParseJSON,
			strings.NewReplacer(`"nvme":`, `"nvme_disks":`), lacking("a disk")},
		{"SATA list renamed", "hetzner-auction", "live_data_sb.json", auction.ParseJSON,
			strings.NewReplacer(`"sata":`, `"sata_disks":`), lacking("a disk")},
		{"HDD list renamed", "hetzner-auction", "live_data_sb.json", auction.ParseJSON,
			strings.NewReplacer(`"hdd":`, `"hdd_disks":`), lacking("a disk")},
		// In the feed, "CoreCount" follows each processor's name.
		{"processors written another way", "hetzner-auction", "live_data_sb.json", auction.ParseJSON,
			strings.NewReplacer(`","CoreCount"`, ` (boxed)","CoreCount"`), lacking("a processor that the CPU table knows")},
		{"memory in another unit", "hetzner-dedicated", "live_data_finder.md", dedicated.ParseMarkdown,
			strings.NewReplacer(" GB DDR", " MB DDR"), func(listed []offer.Offer) string {
				return fmt.Sprintf("none of the %d offers is valid; the first: offer %s has no RAM", len(listed), listed[0].ID)
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS("testdata")); err != nil {
				t.Fatal(err)
			}
			changed := []byte(c.change.Replace(string(fixture(t, c.source, c.file))))
			if err := os.WriteFile(filepath.Join(root, c.source, c.file), changed, 0o644); err != nil {
				t.Fatal(err)
			}
			listed, err := c.parse(changed)
			if err != nil {
				t.Fatal(err)
			}

			api, _ := collectAPI(t, root, matchTable(t))

			var page struct{ Offers []struct{ Source string } }
			if err := json.Unmarshal(ask(api, "/v1/offers?limit=200").Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			served := map[string]int{}
			for _, o := range page.Offers {
				served[o.Source]++
			}
			for _, name := range []string{"hetzner-auction", "hetzner-dedicated"} {
				if (served[name] == 0) != (name == c.source) {
					t.Errorf("served offers by source: %v, want none of %s and those of the other", served, c.source)
				}
			}

			var health struct {
				Status  string
				Sources []struct {
					Source    string
					LastError string `json:"last_error"`
				}
			}
			if err := json.Unmarshal(ask(api, "/v1/health").Body.Bytes(), &health); err != nil {
				t.Fatal(err)
			}
			if health.Status != "degraded" {
				t.Errorf("health says %q, want %q", health.Status, "degraded")
			}
			failed := map[string]string{}
			for _, s := range health.Sources {
				if s.LastError != "" {
					failed[s.Source] = s.LastError
				}
			}
			want := map[string]string{c.source: c.reason(listed)}
			if !maps.Equal(failed, want) {
				t.Errorf("health names the errors %q, want %q", failed, want)
			}
		})
	}
}

// documentedRoute returns the document's GET operation on the path, as openapi3filter needs it.
func documentedRoute(t *testing.T, document *openapi3.T, path string) *routers.Route {
	t.Helper()
	item := document.Paths.Value(path)
	if item == nil || item.Get == nil {
		t.Fatalf("the document has no GET %s", path)
	}
	return &routers.Route{Spec: document, Path: path, PathItem: item, Method: http.MethodGet, Operation: item.Get}
}

// TestAnswersMatchDocument holds every kind of answer to the document: its status, its media type and every field of
// its body. The schemas are closed and require every field, so an extra or a missing one fails. cpumatchTable has only
// some of the CPUs of the test feeds, so there are matched and unmatched offers however far the project's own table
// is filled.
func TestAnswersMatchDocument(t *testing.T) {
	document := openAPIDocument(t)
	logger := slog.New(slog.DiscardHandler)
	collected := collectedAPI(t, "testdata", matchTable(t))
	// A collector that hasn't run gives the statuses that the program has before its first fetch.
	unfetched := collect.New(source.All(nil, logger), cpumatch.New(matchTable(t)), store.New(), logger)
	early := newAPI(t, store.New(), unfetched.Statuses, logger)
	broken := newAPI(t, store.New(), func() []collect.Status { panic("broken") }, logger)
	// No test feed fails, so the answers that give a reason for a failure are built from statuses made by hand.
	at := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	neverRead := collect.Status{Source: "alpha", Provider: "p", Interval: time.Hour, LastAttempt: at,
		ConsecutiveFailures: 1, LastError: "a reason", NextAttempt: at.Add(time.Hour)}
	readBefore := neverRead
	readBefore.Offers, readBefore.LastSuccess = 1, at
	answering := func(status collect.Status) http.Handler {
		return newAPI(t, store.New(), func() []collect.Status { return []collect.Status{status} }, logger)
	}

	tests := []struct {
		api     http.Handler
		of      string // Tells apart the rows with the same status and address.
		address string
		status  int
	}{
		{api: collected, address: "/v1/offers?limit=200", status: http.StatusOK},
		{api: collected, address: "/v1/offers?country=ZZ", status: http.StatusOK},
		{api: collected, address: "/v1/offers?price_min=abc", status: http.StatusBadRequest},
		{api: collected, address: "/v1/health", status: http.StatusOK},
		{api: answering(readBefore), of: " degraded", address: "/v1/health", status: http.StatusOK},
		{api: early, address: "/v1/health", status: http.StatusServiceUnavailable},
		{api: answering(neverRead), of: " failing", address: "/v1/health", status: http.StatusServiceUnavailable},
		{api: collected, address: "/v1/cpus", status: http.StatusOK},
		{api: broken, address: "/v1/offers", status: http.StatusInternalServerError},
		{api: broken, address: "/v1/health", status: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(fmt.Sprintf("%d %s%s", test.status, test.address, test.of), func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.address, nil)
			answer := httptest.NewRecorder()
			test.api.ServeHTTP(answer, request)
			if answer.Code != test.status {
				t.Fatalf("status %d, want %d; body %s", answer.Code, test.status, answer.Body)
			}
			input := &openapi3filter.ResponseValidationInput{
				RequestValidationInput: &openapi3filter.RequestValidationInput{
					Request: request,
					Route:   documentedRoute(t, document, request.URL.Path),
				},
				Status: answer.Code,
				Header: answer.Header(),
				// Without this option, a status that the document doesn't list would pass.
				Options: &openapi3filter.Options{IncludeResponseStatus: true},
			}
			input.SetBodyBytes(answer.Body.Bytes())
			if err := openapi3filter.ValidateResponse(t.Context(), input); err != nil {
				t.Errorf("the answer doesn't match the document: %v", err)
			}
		})
	}

	// A list of offers without one of these would leave the check of a field that can be null empty.
	t.Run("the offers have every kind of field", func(t *testing.T) {
		var page struct {
			Offers []struct {
				CPU          struct{ Matched *struct{} }
				SetupFee     *struct{} `json:"setup_fee"`
				Availability struct {
					Available bool
					Quantity  *int
				}
			}
		}
		answer := ask(collected, "/v1/offers?limit=200")
		if err := json.Unmarshal(answer.Body.Bytes(), &page); err != nil {
			t.Fatalf("body %s: %v", answer.Body, err)
		}
		has := map[string]bool{}
		for _, o := range page.Offers {
			has["a matched CPU"] = has["a matched CPU"] || o.CPU.Matched != nil
			has["an unmatched CPU"] = has["an unmatched CPU"] || o.CPU.Matched == nil
			has["a setup fee"] = has["a setup fee"] || o.SetupFee != nil
			has["no setup fee"] = has["no setup fee"] || o.SetupFee == nil
			has["a quantity"] = has["a quantity"] || o.Availability.Quantity != nil
			has["a server that is sold out"] = has["a server that is sold out"] || !o.Availability.Available
		}
		for _, kind := range []string{"a matched CPU", "an unmatched CPU", "a setup fee", "no setup fee",
			"a quantity", "a server that is sold out"} {
			if !has[kind] {
				t.Errorf("no offer of the answer has %s", kind)
			}
		}
	})
}

// TestRoutesMatchDocument guards that the document describes each endpoint of the API and no other.
func TestRoutesMatchDocument(t *testing.T) {
	var served []string
	for _, route := range newAPI(t, store.New(), apiStatuses, slog.New(slog.DiscardHandler)).Routes() {
		served = append(served, route.Pattern)
	}
	var documented []string
	for path, item := range openAPIDocument(t).Paths.Map() {
		for method := range item.Operations() {
			documented = append(documented, method+" "+path)
		}
	}
	slices.Sort(served)
	slices.Sort(documented)
	if !slices.Equal(served, documented) {
		t.Errorf("the API serves %v, and the document describes %v", served, documented)
	}
}

// TestParametersMatchDocument guards that /v1/offers takes the parameters that the document has, in its order, and that
// the document and the service agree on their values: on allowed and refused ones, on those of sort, and on the bounds
// and defaults of limit and offset.
func TestParametersMatchDocument(t *testing.T) {
	document := openAPIDocument(t)
	route := documentedRoute(t, document, "/v1/offers")
	api := collectedAPI(t, "testdata", matchTable(t))
	var documented []string
	schemas := map[string]*openapi3.Schema{}
	for _, ref := range route.Operation.Parameters {
		// The service reads the query alone. A parameter that the document puts elsewhere would never reach it.
		if ref.Value.In != "query" {
			t.Errorf("the document has %s in the %s, want the query", ref.Value.Name, ref.Value.In)
		}
		documented = append(documented, ref.Value.Name)
		schemas[ref.Value.Name] = ref.Value.Schema.Value
	}
	// allows returns nil when the document allows the request for the address.
	allows := func(address string) error {
		// The validator writes the defaults into the request that it checks, so it gets one of its own.
		return openapi3filter.ValidateRequest(t.Context(), &openapi3filter.RequestValidationInput{
			Request: httptest.NewRequest(http.MethodGet, address, nil),
			Route:   route,
		})
	}
	// agree fails the test unless the document allows the address and the service answers it with 200.
	agree := func(t *testing.T, address string) {
		t.Helper()
		if err := allows(address); err != nil {
			t.Errorf("%s: the document refuses it: %v", address, err)
		}
		if answer := ask(api, address); answer.Code != http.StatusOK {
			t.Errorf("%s: status %d; body %s", address, answer.Code, answer.Body)
		}
	}

	t.Run("names", func(t *testing.T) {
		detail := problemDetail(t, askOffers(api, "unknown=1"), http.StatusBadRequest, "Bad Request")
		_, names, found := strings.Cut(detail, "the parameters are ")
		if !found || !slices.Equal(strings.Split(names, ", "), documented) {
			t.Errorf("the error says %q, and the document has %v", detail, documented)
		}
	})

	t.Run("values", func(t *testing.T) {
		values := map[string]string{
			"provider": "hetzner", "source": "hetzner-auction", "country": "DE", "cpu_vendor": "intel",
			"price_min": "1", "price_max": "100.50", "ram_gb_min": "16", "ram_gb_max": "128", "cores_min": "1",
			"cores_max": "64", "cpu_year_min": "2000", "cpu_year_max": "2030", "available": "true", "sort": "-price",
			"limit": "10", "offset": "1",
		}
		names := slices.Sorted(maps.Keys(values))
		if want := slices.Sorted(slices.Values(documented)); !slices.Equal(names, want) {
			t.Fatalf("this test has values for %v, and the document has %v", names, want)
		}
		for _, name := range documented {
			agree(t, "/v1/offers?"+url.Values{name: {values[name]}}.Encode())
		}
	})

	t.Run("refused values", func(t *testing.T) {
		type value struct{ name, value string }
		refused := []value{
			{"price_min", "49.905"}, {"price_max", "49.905"}, {"country", "de"}, {"available", "yes"}, {"sort", "ram"},
		}
		// These take whole numbers from 0 on. They are named here, so that a minimum that the document raises shows.
		for _, name := range []string{"ram_gb_min", "ram_gb_max", "cores_min", "cores_max", "cpu_year_min",
			"cpu_year_max", "offset"} {
			agree(t, "/v1/offers?"+name+"=0")
			refused = append(refused, value{name, "-1"})
		}
		for _, r := range refused {
			address := "/v1/offers?" + url.Values{r.name: {r.value}}.Encode()
			if allows(address) == nil {
				t.Errorf("%s: the document allows it", address)
			}
			if answer := ask(api, address); answer.Code != http.StatusBadRequest {
				t.Errorf("%s: status %d, want 400", address, answer.Code)
			}
		}
	})

	t.Run("sort", func(t *testing.T) {
		schema := schemas["sort"]
		if schema == nil || schema.Default == nil {
			t.Fatal("the document has no default of sort")
		}
		var offered []string
		for _, value := range schema.Enum {
			offered = append(offered, fmt.Sprint(value))
			agree(t, "/v1/offers?sort="+url.QueryEscape(fmt.Sprint(value)))
		}
		// The service's refusal names the keys that it sorts by, and each takes a leading - as well.
		detail := problemDetail(t, askOffers(api, "sort=x"), http.StatusBadRequest, "Bad Request")
		_, rest, found := strings.Cut(detail, "is not one of ")
		keys, _, signed := strings.Cut(rest, ", with or without a leading -")
		if !found || !signed {
			t.Fatalf("the refusal doesn't name the keys: %q", detail)
		}
		var taken []string
		for _, key := range strings.Split(keys, ", ") {
			taken = append(taken, key, "-"+key)
		}
		slices.Sort(taken)
		slices.Sort(offered)
		if !slices.Equal(offered, taken) {
			t.Errorf("the document offers %v, and the service sorts by %v", offered, taken)
		}
		order := func(query string) string {
			answer := askOffers(api, query)
			var page struct{ Offers []struct{ Source, ID string } }
			if err := json.Unmarshal(answer.Body.Bytes(), &page); err != nil || answer.Code != http.StatusOK {
				t.Fatalf("%q: status %d, body %s", query, answer.Code, answer.Body)
			}
			return fmt.Sprint(page.Offers)
		}
		byDefault := order("limit=200&sort=" + url.QueryEscape(fmt.Sprint(schema.Default)))
		if without := order("limit=200"); without != byDefault {
			t.Errorf("without sort the offers come as %s, and by the document's default as %s", without, byDefault)
		}
	})

	t.Run("bounds and defaults", func(t *testing.T) {
		limit, offset := schemas["limit"], schemas["offset"]
		if limit == nil || limit.Min == nil || limit.Max == nil || limit.Default == nil ||
			offset == nil || offset.Min == nil || offset.Default == nil {
			t.Fatal("the document lacks a minimum, a maximum or a default of limit or offset")
		}
		tests := []struct {
			name     string
			value    float64
			accepted bool
		}{
			{"limit", *limit.Min, true},
			{"limit", *limit.Min - 1, false},
			{"limit", *limit.Max, true},
			{"limit", *limit.Max + 1, false},
			{"offset", *offset.Min, true},
			{"offset", *offset.Min - 1, false},
		}
		// repeated is the number that the answer gives back for the parameter.
		repeated := func(t *testing.T, query, name string) string {
			t.Helper()
			answer := askOffers(api, query)
			var page map[string]any
			if err := json.Unmarshal(answer.Body.Bytes(), &page); err != nil || answer.Code != http.StatusOK {
				t.Fatalf("%q: status %d, body %s", query, answer.Code, answer.Body)
			}
			return fmt.Sprint(page[name])
		}
		for _, test := range tests {
			value := fmt.Sprint(test.value)
			query := test.name + "=" + value
			if !test.accepted {
				if answer := askOffers(api, query); answer.Code != http.StatusBadRequest {
					t.Errorf("%s: status %d, want 400, since the document doesn't allow it", query, answer.Code)
				}
				continue
			}
			if got := repeated(t, query, test.name); got != value {
				t.Errorf("%s: the answer repeats %s", query, got)
			}
		}
		for name, schema := range map[string]*openapi3.Schema{"limit": limit, "offset": offset} {
			if got, want := repeated(t, "", name), fmt.Sprint(schema.Default); got != want {
				t.Errorf("without %s the answer repeats %s, and the document's default is %s", name, got, want)
			}
		}
	})
}

var measure = flag.String("measure", "",
	"time an unfiltered query over the full recordings in this directory, which has one folder for each source; run it "+
		"without -race")

// TestOffersResponseTime asks 100 times for the offers without a filter and demands a median under 50 ms. It answers
// from full recordings of the program's own sources and with its CPU table, so that the answers are those of the running
// program. A busy machine can only make an answer slower.
func TestOffersResponseTime(t *testing.T) {
	if *measure == "" {
		t.Skip("run with -measure <directory of full recordings>, on an idle machine")
	}
	table, err := cpudata.Load()
	if err != nil {
		t.Fatal(err)
	}
	api, statuses := fetchOnce(t, fixtureSources(*measure), table)
	demandOffers(t, statuses)
	times := make([]time.Duration, 100)
	var answer *httptest.ResponseRecorder
	for i := range times {
		start := time.Now()
		answer = ask(api, "/v1/offers")
		times[i] = time.Since(start)
		if answer.Code != http.StatusOK {
			t.Fatalf("status %d; body %s", answer.Code, answer.Body)
		}
	}
	var page struct {
		Offers []struct{}
		Total  int
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &page); err != nil || len(page.Offers) == 0 {
		t.Fatalf("an answer without offers says nothing about the time: %v; body %s", err, answer.Body)
	}
	slices.Sort(times)
	median := (times[49] + times[50]) / 2
	t.Logf("%d requests: smallest %v, median %v, largest %v; total %d, with %d offers and %d bytes in each answer",
		len(times), times[0], median, times[99], page.Total, len(page.Offers), answer.Body.Len())
	if median >= 50*time.Millisecond {
		t.Errorf("the median is %v; repeat on an idle machine before drawing a conclusion", median)
	}
}
