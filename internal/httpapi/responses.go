package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/cputable"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

type offersPage struct {
	Offers []offerBody `json:"offers"`
	Total  int         `json:"total"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
}

// A nil pointer in an answer is written as null, which says that the value is unknown or not stated.
type offerBody struct {
	Source       string           `json:"source"`
	Provider     string           `json:"provider"`
	ID           string           `json:"id"`
	CPU          cpuBody          `json:"cpu"`
	Cores        *int             `json:"cores"`
	Threads      *int             `json:"threads"`
	RAMGB        int              `json:"ram_gb"`
	Disks        []diskBody       `json:"disks"`
	Location     locationBody     `json:"location"`
	Price        moneyBody        `json:"price"`
	SetupFee     *moneyBody       `json:"setup_fee"`
	Availability availabilityBody `json:"availability"`
	FetchedAt    string           `json:"fetched_at"`
}

type cpuBody struct {
	Name    string     `json:"name"`
	Sockets int        `json:"sockets"`
	Matched *entryBody `json:"matched"`
}

type entryBody struct {
	Key              string `json:"key"`
	Vendor           string `json:"vendor"`
	Family           string `json:"family"`
	Model            string `json:"model"`
	Year             int    `json:"year"`
	CoresPerSocket   int    `json:"cores_per_socket"`
	ThreadsPerSocket int    `json:"threads_per_socket"`
}

type diskBody struct {
	Count  int    `json:"count"`
	SizeGB int    `json:"size_gb"`
	Kind   string `json:"kind"`
}

type locationBody struct {
	Country string `json:"country"`
	Site    string `json:"site"`
}

type moneyBody struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type availabilityBody struct {
	Available     bool `json:"available"`
	Quantity      *int `json:"quantity"`
	LeadTimeHours *int `json:"lead_time_hours"`
}

type healthBody struct {
	Status  string       `json:"status"`
	Sources []sourceBody `json:"sources"`
}

type sourceBody struct {
	Source              string  `json:"source"`
	Provider            string  `json:"provider"`
	IntervalSeconds     int     `json:"interval_seconds"`
	Offers              int     `json:"offers"`
	LastAttempt         *string `json:"last_attempt"`
	LastSuccess         *string `json:"last_success"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
	LastError           *string `json:"last_error"`
	NextAttempt         *string `json:"next_attempt"`
}

type cpuTableBody struct {
	License     licenseBody    `json:"license"`
	Attribution string         `json:"attribution"`
	CPUs        []cpuEntryBody `json:"cpus"`
}

type licenseBody struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// An entry of the CPU table has the fields of an offer's matched CPU, and says where it was read.
type cpuEntryBody struct {
	entryBody
	SourcePage string `json:"source_page"`
	Revision   int64  `json:"revision"`
	SourceURL  string `json:"source_url"`
}

// The licence of the CPU table's data and the data's origin, which the licence asks to be named.
const (
	licenseName = "CC BY-SA 4.0"
	licenseURL  = "https://creativecommons.org/licenses/by-sa/4.0/"
	attribution = "CPU release years, cores and threads adapted from English Wikipedia. " +
		"Launch dates were reduced to the year, and only the fields shown here were kept. " +
		"Where the table on a page gives no threads or no date for a CPU, the value comes from the text of the same page. " +
		"Each entry links to the revision of the Wikipedia page that it was read from."
	// The address of a revision of an English Wikipedia page is this and the revision's number.
	revisionURL = "https://en.wikipedia.org/w/index.php?oldid="
)

// newOffersPage returns the answer for a page of offers. Its lists, and those of each offer, are made with make,
// because a nil slice would be written as null.
func newOffersPage(page store.Page, query store.Query) offersPage {
	offers := make([]offerBody, 0, len(page.Listings))
	for _, listing := range page.Listings {
		offers = append(offers, newOfferBody(listing))
	}
	return offersPage{Offers: offers, Total: page.Total, Limit: query.Limit, Offset: query.Offset}
}

func newOfferBody(l store.Listing) offerBody {
	body := offerBody{
		Source:   l.Source,
		Provider: l.Provider,
		ID:       l.ID,
		CPU:      cpuBody{Name: l.CPU.Name, Sockets: l.CPU.Sockets},
		RAMGB:    l.RAMGB,
		Location: locationBody{Country: l.Location.Country, Site: l.Location.Site},
		Price:    newMoneyBody(l.Price),
		Availability: availabilityBody{
			Available:     l.Availability.Available,
			Quantity:      l.Availability.Quantity,
			LeadTimeHours: l.Availability.LeadTimeHours,
		},
		FetchedAt: formatTime(l.FetchedAt),
	}
	if entry := l.Entry; entry != nil {
		body.CPU.Matched = new(newEntryBody(*entry))
	}
	if cores, known := l.Cores(); known {
		body.Cores = &cores
	}
	if threads, known := l.Threads(); known {
		body.Threads = &threads
	}
	body.Disks = make([]diskBody, 0, len(l.Disks))
	for _, disk := range l.Disks {
		body.Disks = append(body.Disks, diskBody{Count: disk.Count, SizeGB: disk.SizeGB, Kind: string(disk.Kind)})
	}
	if fee := l.SetupFee; fee != nil {
		body.SetupFee = new(newMoneyBody(*fee))
	}
	return body
}

func newEntryBody(entry cputable.Entry) entryBody {
	return entryBody{
		Key:              entry.Key,
		Vendor:           entry.Vendor,
		Family:           entry.Family,
		Model:            entry.Model,
		Year:             entry.Year,
		CoresPerSocket:   entry.CoresPerSocket,
		ThreadsPerSocket: entry.ThreadsPerSocket,
	}
}

func newHealthBody(status string, statuses []collect.Status) healthBody {
	sources := make([]sourceBody, 0, len(statuses))
	for _, s := range statuses {
		source := sourceBody{
			Source:              s.Source,
			Provider:            s.Provider,
			IntervalSeconds:     int(s.Interval / time.Second),
			Offers:              s.Offers,
			LastAttempt:         timeOrNull(s.LastAttempt),
			LastSuccess:         timeOrNull(s.LastSuccess),
			ConsecutiveFailures: s.ConsecutiveFailures,
			NextAttempt:         timeOrNull(s.NextAttempt),
		}
		if s.LastError != "" {
			source.LastError = &s.LastError
		}
		sources = append(sources, source)
	}
	return healthBody{Status: status, Sources: sources}
}

func newCPUTableBody(entries []cputable.Entry) cpuTableBody {
	cpus := make([]cpuEntryBody, 0, len(entries))
	for _, entry := range entries {
		cpus = append(cpus, cpuEntryBody{
			entryBody:  newEntryBody(entry),
			SourcePage: entry.SourcePage,
			Revision:   entry.Revision,
			SourceURL:  revisionURL + strconv.FormatInt(entry.Revision, 10),
		})
	}
	return cpuTableBody{
		License:     licenseBody{Name: licenseName, URL: licenseURL},
		Attribution: attribution,
		CPUs:        cpus,
	}
}

// formatTime writes a time as every answer has it, in UTC and to the second.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// timeOrNull returns nil for the zero time, which stands for something that hasn't happened.
func timeOrNull(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	return new(formatTime(t))
}

// newMoneyBody writes the cents as a decimal number of euros. An amount of an offer is never negative.
func newMoneyBody(money offer.Money) moneyBody {
	return moneyBody{
		Amount:   fmt.Sprintf("%d.%02d", money.AmountMinor/100, money.AmountMinor%100),
		Currency: string(money.Currency),
	}
}

// respond writes the value as JSON. It encodes the whole value before it writes anything, so a failure, which only a
// mistake in the types above can cause, panics while the answer can still become a 500.
func respond(w http.ResponseWriter, status int, value any) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(value); err != nil {
		panic(fmt.Errorf("encode the answer: %w", err))
	}
	contentType := "application/json"
	if _, isProblem := value.(problem); isProblem {
		contentType = "application/problem+json"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	// A write fails only when the reader has gone, and nobody is left to tell.
	_, _ = w.Write(body.Bytes())
}
