package tests

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/httpapi"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// apiStatuses are two registered sources, given in the reverse of their order by name, so an error that lists them
// has to sort them.
func apiStatuses() []collect.Status {
	return []collect.Status{{Source: "beta", Provider: "q"}, {Source: "alpha", Provider: "p"}}
}

// ask sends a GET request for the address and returns the answer.
func ask(api http.Handler, address string) *httptest.ResponseRecorder {
	answer := httptest.NewRecorder()
	api.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, address, nil))
	return answer
}

// askOffers sends GET /v1/offers with the query as it is written and returns the answer.
func askOffers(api http.Handler, query string) *httptest.ResponseRecorder {
	return ask(api, "/v1/offers?"+query)
}

// checkJSON compares two JSON texts by their content.
func checkJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("body %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("the wanted text: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		// Marshal writes the keys of a map in order, so the two lines can be compared.
		gotText, _ := json.Marshal(gotValue)
		wantText, _ := json.Marshal(wantValue)
		t.Errorf("answer:\n got %s\nwant %s", gotText, wantText)
	}
}

// problemDetail checks that the answer is a problem with the status and the title, and returns its detail.
func problemDetail(t *testing.T, answer *httptest.ResponseRecorder, status int, title string) string {
	t.Helper()
	if answer.Code != status {
		t.Fatalf("status %d, want %d; body %s", answer.Code, status, answer.Body)
	}
	if got := answer.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type %q, want application/problem+json", got)
	}
	var problem struct {
		Type, Title, Detail string
		Status              int
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &problem); err != nil {
		t.Fatalf("body %s: %v", answer.Body, err)
	}
	if problem.Type != "about:blank" || problem.Title != title || problem.Status != status {
		t.Errorf("got type %q, title %q, status %d; want about:blank, %q, %d",
			problem.Type, problem.Title, problem.Status, title, status)
	}
	return problem.Detail
}

func TestOffersQuery(t *testing.T) {
	api := httpapi.New(exampleStore(t), apiStatuses, slog.New(slog.DiscardHandler))
	tests := []struct {
		query         string
		ids           []string
		total         int
		limit, offset int // What the answer repeats. A limit of 0 stands for the default of 50.
	}{
		{query: "", ids: []string{"a4", "a2", "a3", "a0", "a1"}, total: 5},
		{query: "provider=q", ids: []string{"a0"}, total: 1},
		{query: "provider=p&provider=q", ids: []string{"a4", "a2", "a3", "a0", "a1"}, total: 5},
		{query: "source=alpha", ids: []string{"a4", "a2", "a3", "a1"}, total: 4},
		{query: "source=alpha&source=beta", ids: []string{"a4", "a2", "a3", "a0", "a1"}, total: 5},
		{query: "country=DE&country=FI", ids: []string{"a2", "a3", "a1"}, total: 3},
		{query: "cpu_vendor=amd&cpu_vendor=intel", ids: []string{"a2", "a0", "a1"}, total: 3},
		{query: "price_min=40&price_max=40.0", ids: []string{"a2", "a3", "a0"}, total: 3},
		{query: "country=LT", ids: []string{"a4", "a0"}, total: 2},
		{query: "country=US", ids: []string{}, total: 0},
		{query: "cpu_vendor=intel", ids: []string{"a2"}, total: 1},
		{query: "price_min=40.01", ids: []string{"a1"}, total: 1},
		{query: "price_max=40", ids: []string{"a4", "a2", "a3", "a0"}, total: 4},
		{query: "ram_gb_min=65", ids: []string{"a0"}, total: 1},
		{query: "ram_gb_max=63", ids: []string{"a2"}, total: 1},
		{query: "cores_min=9", ids: []string{"a0", "a1"}, total: 2},
		{query: "cores_max=9", ids: []string{"a2"}, total: 1},
		{query: "cpu_year_min=2016", ids: []string{"a0", "a1"}, total: 2},
		{query: "cpu_year_max=2016", ids: []string{"a2"}, total: 1},
		{query: "available=false", ids: []string{"a0"}, total: 1},
		{query: "available=true", ids: []string{"a4", "a2", "a3", "a1"}, total: 4},
		{query: "sort=-price", ids: []string{"a1", "a2", "a3", "a0", "a4"}, total: 5},
		{query: "sort=-ram_gb", ids: []string{"a0", "a4", "a3", "a1", "a2"}, total: 5},
		{query: "sort=cores", ids: []string{"a2", "a0", "a1", "a4", "a3"}, total: 5},
		{query: "sort=-cpu_year", ids: []string{"a0", "a1", "a2", "a4", "a3"}, total: 5},
		{query: "limit=1&offset=1", ids: []string{"a2"}, total: 5, limit: 1, offset: 1},
		{query: "limit=200", ids: []string{"a4", "a2", "a3", "a0", "a1"}, total: 5, limit: 200},
		{query: "offset=99999999999", ids: []string{}, total: 5, offset: 99999999999},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			answer := askOffers(api, test.query)
			if answer.Code != http.StatusOK || answer.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d, Content-Type %q; body %s",
					answer.Code, answer.Header().Get("Content-Type"), answer.Body)
			}
			var page struct {
				Offers               []struct{ ID string }
				Total, Limit, Offset int
			}
			if err := json.Unmarshal(answer.Body.Bytes(), &page); err != nil {
				t.Fatalf("body %s: %v", answer.Body, err)
			}
			if page.Offers == nil {
				t.Error("offers is null or missing, want a list")
			}
			ids := []string{}
			for _, o := range page.Offers {
				ids = append(ids, o.ID)
			}
			if !slices.Equal(ids, test.ids) || page.Total != test.total {
				t.Errorf("got %v of %d, want %v of %d", ids, page.Total, test.ids, test.total)
			}
			limit := test.limit
			if limit == 0 {
				limit = 50
			}
			if page.Limit != limit || page.Offset != test.offset {
				t.Errorf("got limit %d and offset %d, want %d and %d", page.Limit, page.Offset, limit, test.offset)
			}
		})
	}
}

func TestOffersRefuses(t *testing.T) {
	const names = "provider, source, country, cpu_vendor, price_min, price_max, ram_gb_min, ram_gb_max, cores_min, " +
		"cores_max, cpu_year_min, cpu_year_max, available, sort, limit, offset"
	const sortValues = "price, ram_gb, cores, cpu_year, with or without a leading -"
	const repeat = "; repeat the parameter for each value"
	const malformed = "; separate parameters with & and write a literal % as %25"
	// Two sources of one provider, as a provider with two feeds has them.
	oneProvider := func() []collect.Status {
		return []collect.Status{{Source: "alpha", Provider: "p"}, {Source: "beta", Provider: "p"}}
	}
	type refusal struct {
		query    string
		detail   string
		begins   bool                    // The detail only has to begin like this.
		statuses func() []collect.Status // Nil stands for apiStatuses.
	}
	tests := []refusal{
		{query: "prise_min=1", detail: `"prise_min": unknown parameter; the parameters are ` + names},
		// A blank in front of a name, which a + in a query stands for, shows between the quotes.
		{query: "+country=DE", detail: `" country": unknown parameter`, begins: true},
		{query: "provider=", detail: "provider: the value is empty"},
		{query: "price_min=", detail: "price_min: the value is empty"},
		{query: "limit=10&limit=20", detail: "limit: given more than once"},
		{query: "provider=ovh", detail: `provider: "ovh" is not one of p, q`},
		{query: "provider=p&provider=ovh", detail: `provider: "ovh" is not one of p, q`},
		{query: "provider=q", detail: `provider: "q" is not one of p`, statuses: oneProvider},
		{query: "source=ovh-eco", detail: `source: "ovh-eco" is not one of alpha, beta`},
		{query: "cpu_vendor=arm", detail: `cpu_vendor: "arm" is not one of amd, intel`},
		{query: "country=de", detail: `country: "de" is not a two-letter country code such as DE`},
		{query: "provider=p,q", detail: `provider: "p,q" is not one of p, q` + repeat},
		{query: "source=alpha,beta", detail: `source: "alpha,beta" is not one of alpha, beta` + repeat},
		{query: "country=DE,FI", detail: `country: "DE,FI" is not a two-letter country code such as DE` + repeat},
		{query: "cpu_vendor=intel,amd", detail: `cpu_vendor: "intel,amd" is not one of amd, intel` + repeat},
		{query: "price_min=abc", detail: `price_min: "abc" is not a number such as 49.90`},
		// Only a list can be repeated, so a decimal comma gets no such advice.
		{query: "price_max=40,00", detail: `price_max: "40,00" is not a number such as 49.90`},
		{query: "price_max=49.905", detail: `price_max: "49.905" has more than two decimal places`},
		{query: "price_min=-1", detail: `price_min: "-1" is below 0`},
		{query: "price_min=9999999999999", detail: `price_min: "9999999999999" is too large`},
		{query: "ram_gb_min=4.5", detail: `ram_gb_min: "4.5" is not a whole number`},
		{query: "cores_min=-1", detail: `cores_min: "-1" is below 0`},
		{query: "offset=-1", detail: `offset: "-1" is below 0`},
		{query: "cpu_year_min=99999999999999999999",
			detail: `cpu_year_min: "99999999999999999999" is too large`},
		{query: "available=yes", detail: `available: "yes" is not true or false`},
		{query: "sort=ram", detail: `sort: "ram" is not one of ` + sortValues},
		{query: "limit=0", detail: `limit: "0" is not between 1 and 200`},
		{query: "limit=201", detail: `limit: "201" is not between 1 and 200`},
		{query: "limit=ten", detail: `limit: "ten" is not a whole number`},
		{query: "price_min=60&price_max=50", detail: "price_min: 60 is above price_max, 50"},
		{query: "cores_min=9&cores_max=8", detail: "cores_min: 9 is above cores_max, 8"},
		{query: "ram_gb_min=9&ram_gb_max=8", detail: "ram_gb_min: 9 is above ram_gb_max, 8"},
		{query: "cpu_year_min=9&cpu_year_max=8", detail: "cpu_year_min: 9 is above cpu_year_max, 8"},
		{query: "price_max=60;available=true",
			detail: "the query string is malformed: invalid semicolon separator in query" + malformed},
		{query: "country=%zz", detail: `the query string is malformed: invalid URL escape "%zz"` + malformed},
		{query: "prise_min=1&limit=0", detail: `"prise_min": unknown parameter`, begins: true},
		// Several unknown names have to give the same answer every time.
		{query: "f=1&e=1&d=1&c=1&b=1&a=1", detail: `"a": unknown parameter`, begins: true},
		{query: "limit=0&country=de", detail: `country: "de"`, begins: true},
		{query: "price_min=60&price_max=50&limit=0", detail: `limit: "0"`, begins: true},
	}
	// Each parameter that takes one value refuses a second one, also a second one that says the same.
	for _, name := range []string{"price_min", "price_max", "ram_gb_min", "ram_gb_max", "cores_min", "cores_max",
		"cpu_year_min", "cpu_year_max", "available", "sort", "limit", "offset"} {
		tests = append(tests, refusal{query: name + "=1&" + name + "=1", detail: name + ": given more than once"})
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			statuses := test.statuses
			if statuses == nil {
				statuses = apiStatuses
			}
			api := httpapi.New(exampleStore(t), statuses, slog.New(slog.DiscardHandler))
			detail := problemDetail(t, askOffers(api, test.query), http.StatusBadRequest, "Bad Request")
			if detail != test.detail && !(test.begins && strings.HasPrefix(detail, test.detail)) {
				t.Errorf("detail %q, want %q", detail, test.detail)
			}
		})
	}
}

// TestOfferJSON compares one whole answer. The values of the two offers differ from each other, so a field that is
// filled from the wrong place shows.
func TestOfferJSON(t *testing.T) {
	offers := store.New(readCPUTable(t, cputableHeader+
		"epyc-7402,amd,EPYC,EPYC 7402,2019,12,20,test page,1\n"))
	// The time has a fraction of a second and isn't in UTC, and the answer has neither.
	offers.Replace(store.Snapshot{Source: "alpha", Provider: "p",
		FetchedAt: time.Date(2026, 12, 9, 11, 0, 5, 700_000_000, time.FixedZone("", 60*60)),
		Offers: []store.MatchedOffer{{
			Offer: offer.Offer{
				ID:    "first",
				CPU:   offer.CPU{Name: "2x AMD EPYC 7402", Sockets: 2},
				RAMGB: 192,
				Disks: []offer.Disk{
					{Count: 4, SizeGB: 960, Kind: offer.NVMe},
					{Count: 6, SizeGB: 16000, Kind: offer.HDD},
				},
				Location:     offer.Location{Country: "DE", Site: "FSN9-DC91"},
				Price:        offer.Money{AmountMinor: 123450, Currency: offer.EUR},
				SetupFee:     &offer.Money{AmountMinor: 0, Currency: offer.EUR},
				Availability: offer.Availability{Available: true, Quantity: new(3), LeadTimeHours: new(72)},
			},
		}},
	})
	offers.Replace(store.Snapshot{Source: "beta", Provider: "q",
		FetchedAt: time.Date(2026, 12, 9, 9, 58, 59, 0, time.UTC),
		Offers: []store.MatchedOffer{{
			Offer: offer.Offer{
				ID:       "second",
				CPU:      offer.CPU{Name: "AMD Opteron 3280", Sockets: 1},
				RAMGB:    16,
				Location: offer.Location{Country: "FI", Site: "HEL9"},
				Price:    offer.Money{AmountMinor: 5607, Currency: offer.EUR},
			},
		}},
	})
	const want = `{
		"offers": [
			{
				"source": "beta",
				"provider": "q",
				"id": "second",
				"cpu": {"name": "AMD Opteron 3280", "sockets": 1, "matched": null},
				"cores": null,
				"threads": null,
				"ram_gb": 16,
				"disks": [],
				"location": {"country": "FI", "site": "HEL9"},
				"price": {"amount": "56.07", "currency": "EUR"},
				"setup_fee": null,
				"availability": {"available": false, "quantity": null, "lead_time_hours": null},
				"fetched_at": "2026-12-09T09:58:59Z"
			},
			{
				"source": "alpha",
				"provider": "p",
				"id": "first",
				"cpu": {
					"name": "2x AMD EPYC 7402",
					"sockets": 2,
					"matched": {
						"key": "epyc-7402",
						"vendor": "amd",
						"family": "EPYC",
						"model": "EPYC 7402",
						"year": 2019,
						"cores_per_socket": 12,
						"threads_per_socket": 20
					}
				},
				"cores": 24,
				"threads": 40,
				"ram_gb": 192,
				"disks": [
					{"count": 4, "size_gb": 960, "kind": "nvme"},
					{"count": 6, "size_gb": 16000, "kind": "hdd"}
				],
				"location": {"country": "DE", "site": "FSN9-DC91"},
				"price": {"amount": "1234.50", "currency": "EUR"},
				"setup_fee": {"amount": "0.00", "currency": "EUR"},
				"availability": {"available": true, "quantity": 3, "lead_time_hours": 72},
				"fetched_at": "2026-12-09T10:00:05Z"
			}
		],
		"total": 2,
		"limit": 50,
		"offset": 0
	}`
	answer := askOffers(httpapi.New(offers, apiStatuses, slog.New(slog.DiscardHandler)), "")
	checkJSON(t, answer.Body.Bytes(), want)
}

// TestInternalError guards that a panic becomes an answer, and that its text goes to the log and not to the reader. The
// log also has the address, without which a rare panic is hard to repeat.
func TestInternalError(t *testing.T) {
	const cause = "the statuses of this test broke"
	var logged bytes.Buffer
	api := httpapi.New(store.New(matchTable(t)), func() []collect.Status { panic(cause) },
		slog.New(slog.NewJSONHandler(&logged, nil)))
	answer := askOffers(api, "limit=7")
	detail := problemDetail(t, answer, http.StatusInternalServerError, "Internal Server Error")
	if detail != "the service failed, and its log has the cause" {
		t.Errorf("detail %q, want the one that only points to the log", detail)
	}
	if strings.Contains(answer.Body.String(), cause) {
		t.Errorf("the answer holds the panic's text: %s", answer.Body)
	}
	for _, wanted := range []string{cause, "/v1/offers?limit=7"} {
		if !strings.Contains(logged.String(), wanted) {
			t.Errorf("the log doesn't hold %q: %q", wanted, logged.String())
		}
	}
}

// TestHealth tries each row of the status's definition. A source has offers once a fetch of it has succeeded, and its
// first fetch is unfinished while it has neither succeeded nor failed.
func TestHealth(t *testing.T) {
	// The times have a fraction of a second and aren't in UTC, and the answer has neither.
	at := func(minute int) time.Time {
		return time.Date(2026, 12, 9, 11, minute, 0, 700_000_000, time.FixedZone("", 60*60))
	}
	succeeded := collect.Status{Source: "alpha", Provider: "p", Interval: 15 * time.Minute, Offers: 3,
		LastAttempt: at(1), LastSuccess: at(2), NextAttempt: at(17)}
	failedLater := collect.Status{Source: "beta", Provider: "q", Interval: 6 * time.Hour, Offers: 5,
		LastAttempt: at(4), LastSuccess: at(3), ConsecutiveFailures: 2, LastError: "the second reason",
		NextAttempt: at(34)}
	failedFirst := collect.Status{Source: "beta", Provider: "q", Interval: 6 * time.Hour,
		LastAttempt: at(4), ConsecutiveFailures: 1, LastError: "the first reason", NextAttempt: at(34)}
	// Nothing has happened to this source yet, so it has no time and no error.
	unfinished := collect.Status{Source: "gamma", Provider: "r", Interval: 15 * time.Minute}
	const succeededJSON = `{"source": "alpha", "provider": "p", "interval_seconds": 900, "offers": 3,
		"last_attempt": "2026-12-09T10:01:00Z", "last_success": "2026-12-09T10:02:00Z", "consecutive_failures": 0,
		"last_error": null, "next_attempt": "2026-12-09T10:17:00Z"}`
	tests := []struct {
		name    string
		sources []collect.Status
		status  string
		code    int
		entries string // The sources of the whole answer, where the row compares it.
	}{
		{name: "both succeeded last", sources: []collect.Status{succeeded, succeeded}, status: "ok", code: 200},
		{name: "one failed after an earlier success", sources: []collect.Status{succeeded, failedLater},
			status: "degraded", code: 200,
			entries: succeededJSON + `, {"source": "beta", "provider": "q", "interval_seconds": 21600, "offers": 5,
				"last_attempt": "2026-12-09T10:04:00Z", "last_success": "2026-12-09T10:03:00Z",
				"consecutive_failures": 2, "last_error": "the second reason", "next_attempt": "2026-12-09T10:34:00Z"}`},
		{name: "one hasn't finished its first fetch", sources: []collect.Status{succeeded, unfinished},
			status: "degraded", code: 200,
			entries: succeededJSON + `, {"source": "gamma", "provider": "r", "interval_seconds": 900, "offers": 0,
				"last_attempt": null, "last_success": null, "consecutive_failures": 0, "last_error": null,
				"next_attempt": null}`},
		{name: "one failed its first fetch, the other hasn't finished it",
			sources: []collect.Status{failedFirst, unfinished}, status: "starting", code: 503},
		{name: "both failed their first fetch", sources: []collect.Status{failedFirst, failedFirst},
			status: "failing", code: 503},
		{name: "one succeeded, one failed its first fetch", sources: []collect.Status{succeeded, failedFirst},
			status: "degraded", code: 200},
		{name: "both failed after an earlier success", sources: []collect.Status{failedLater, failedLater},
			status: "degraded", code: 200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			statuses := func() []collect.Status { return test.sources }
			answer := ask(httpapi.New(store.New(matchTable(t)), statuses, slog.New(slog.DiscardHandler)), "/v1/health")
			if answer.Code != test.code || answer.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("status %d, Content-Type %q, want %d and application/json; body %s",
					answer.Code, answer.Header().Get("Content-Type"), test.code, answer.Body)
			}
			var health struct{ Status string }
			if err := json.Unmarshal(answer.Body.Bytes(), &health); err != nil {
				t.Fatalf("body %s: %v", answer.Body, err)
			}
			if health.Status != test.status {
				t.Errorf("status %q, want %q", health.Status, test.status)
			}
			if test.entries != "" {
				checkJSON(t, answer.Body.Bytes(), `{"status": "`+test.status+`", "sources": [`+test.entries+`]}`)
			}
		})
	}
}

// TestCPUs compares the whole CPU table of the answer, with the licence and the attribution that the data needs.
func TestCPUs(t *testing.T) {
	// The two entries differ in every value, so an entry that takes one of the other's shows, also in its address.
	table := readCPUTable(t, cputableHeader+
		"core-i7-6700,intel,First,Core i7-6700,2015,4,8,first page,111\n"+
		"ryzen-5950x,amd,Second,Ryzen 9 5950X,2021,16,32,second page,222\n")
	const want = `{
		"license": {"name": "CC BY-SA 4.0", "url": "https://creativecommons.org/licenses/by-sa/4.0/"},
		"attribution": "CPU release years, cores and threads adapted from English Wikipedia. Launch dates were reduced to the year, and only the fields shown here were kept. Where the table on a page gives no threads or no date for a CPU, the value comes from the text of the same page. Each entry links to the revision of the Wikipedia page that it was read from.",
		"cpus": [
			{"key": "core-i7-6700", "vendor": "intel", "family": "First", "model": "Core i7-6700", "year": 2015,
				"cores_per_socket": 4, "threads_per_socket": 8, "source_page": "first page", "revision": 111,
				"source_url": "https://en.wikipedia.org/w/index.php?oldid=111"},
			{"key": "ryzen-5950x", "vendor": "amd", "family": "Second", "model": "Ryzen 9 5950X", "year": 2021,
				"cores_per_socket": 16, "threads_per_socket": 32, "source_page": "second page", "revision": 222,
				"source_url": "https://en.wikipedia.org/w/index.php?oldid=222"}
		]
	}`
	answer := ask(httpapi.New(store.New(table), apiStatuses, slog.New(slog.DiscardHandler)), "/v1/cpus")
	if answer.Code != http.StatusOK || answer.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, Content-Type %q; body %s",
			answer.Code, answer.Header().Get("Content-Type"), answer.Body)
	}
	checkJSON(t, answer.Body.Bytes(), want)
}

// TestAPIShowsNewTable guards that the API takes nothing from the table that it started with, neither the CPUs that it
// shows nor the vendors that it accepts.
func TestAPIShowsNewTable(t *testing.T) {
	const intel = "core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n"
	offers := store.New(readCPUTable(t, cputableHeader+intel))
	api := httpapi.New(offers, apiStatuses, slog.New(slog.DiscardHandler))
	check := func(when string, keys []string, amdStatus int) {
		t.Helper()
		var table struct{ CPUs []struct{ Key string } }
		answer := ask(api, "/v1/cpus")
		if err := json.Unmarshal(answer.Body.Bytes(), &table); err != nil {
			t.Fatalf("body %s: %v", answer.Body, err)
		}
		var shown []string
		for _, cpu := range table.CPUs {
			shown = append(shown, cpu.Key)
		}
		if !slices.Equal(shown, keys) {
			t.Errorf("%s: /v1/cpus shows %q, want %q", when, shown, keys)
		}
		if answer := askOffers(api, "cpu_vendor=amd"); answer.Code != amdStatus { // gitleaks:allow
			t.Errorf("%s: cpu_vendor=amd gives the status %d, want %d; body %s", when, answer.Code, amdStatus, answer.Body)
		}
	}
	check("with the first table", []string{"core-i7-6700"}, http.StatusBadRequest)
	offers.SetTable(readCPUTable(t, cputableHeader+intel+
		"ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1\n"))
	check("with the new table", []string{"core-i7-6700", "ryzen-5950x"}, http.StatusOK)
}
