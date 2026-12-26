// Package httpapi answers the service's REST API from the store.
package httpapi

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"

	"github.com/InqiMe/dedisrvqry/internal/collect"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

// Route is one endpoint: a pattern of net/http.ServeMux, such as "GET /v1/offers", and its handler.
type Route struct {
	Pattern string
	Handler http.Handler
}

// API is the REST API as a handler of HTTP requests.
type API struct {
	offers   *store.Store
	statuses func() []collect.Status
	logger   *slog.Logger
	mux      *http.ServeMux
}

// New returns the API over offers. statuses gives every registered source, also before its first fetch. The accepted
// values of the parameters provider and source come from it, and those of cpu_vendor from the store's CPU table, which
// /v1/cpus shows. That table can change at any time, so every request asks the store for it.
func New(offers *store.Store, statuses func() []collect.Status, logger *slog.Logger) *API {
	a := &API{offers: offers, statuses: statuses, logger: logger, mux: http.NewServeMux()}
	for _, route := range a.Routes() {
		a.mux.Handle(route.Pattern, route.Handler)
	}
	return a
}

// Routes returns every endpoint of the API.
func (a *API) Routes() []Route {
	return []Route{
		{Pattern: "GET /v1/offers", Handler: a.answering(a.listOffers)},
		{Pattern: "GET /v1/health", Handler: a.answering(a.getHealth)},
		{Pattern: "GET /v1/cpus", Handler: a.answering(a.listCPUs)},
	}
}

// ServeHTTP answers the request with the route that matches it.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mux.ServeHTTP(w, r)
}

// answering returns the handler that writes what handle returns. Nothing is written before handle is done, so a panic
// can still become a 500. Its cause goes to the log alone, because a panic's text can hold anything.
func (a *API) answering(handle func(*http.Request) (int, any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if cause := recover(); cause != nil {
				a.logger.Error("the request panicked",
					"url", r.URL.String(), "panic", cause, "stack", string(debug.Stack()))
				failed := newProblem(http.StatusInternalServerError, "the service failed, and its log has the cause")
				respond(w, failed.Status, failed)
			}
		}()
		status, value := handle(r)
		respond(w, status, value)
	})
}

func (a *API) listOffers(r *http.Request) (int, any) {
	var accepted acceptedValues
	for _, status := range a.statuses() {
		accepted.providers = append(accepted.providers, status.Provider)
		accepted.sources = append(accepted.sources, status.Source)
	}
	for _, entry := range a.offers.Table().Entries() {
		accepted.vendors = append(accepted.vendors, entry.Vendor)
	}
	// A provider with several sources is named once, and so is a vendor with several CPUs.
	accepted.providers, accepted.sources = distinct(accepted.providers), distinct(accepted.sources)
	accepted.vendors = distinct(accepted.vendors)
	query, err := readQuery(r.URL, accepted)
	if err != nil {
		refused := newProblem(http.StatusBadRequest, err.Error())
		return refused.Status, refused
	}
	return http.StatusOK, newOffersPage(a.offers.Query(query), query)
}

// getHealth answers with the status of the service and of each source.
func (a *API) getHealth(*http.Request) (int, any) {
	statuses := a.statuses()
	status, code := serviceStatus(statuses)
	return code, newHealthBody(status, statuses)
}

// serviceStatus returns the status of the service and the HTTP status that goes with it. A source has offers once a
// fetch of it has succeeded, and its first fetch is unfinished while it has neither succeeded nor failed.
func serviceStatus(statuses []collect.Status) (string, int) {
	var anyOffers, anyUnfinished, anyTrouble bool
	for _, source := range statuses {
		fetched := !source.LastSuccess.IsZero()
		anyOffers = anyOffers || fetched
		anyUnfinished = anyUnfinished || !fetched && source.ConsecutiveFailures == 0
		anyTrouble = anyTrouble || !fetched || source.ConsecutiveFailures > 0
	}
	switch {
	case anyOffers && !anyTrouble:
		return "ok", http.StatusOK
	case anyOffers:
		return "degraded", http.StatusOK
	case anyUnfinished:
		return "starting", http.StatusServiceUnavailable
	}
	return "failing", http.StatusServiceUnavailable
}

func (a *API) listCPUs(*http.Request) (int, any) {
	return http.StatusOK, newCPUTableBody(a.offers.Table().Entries())
}

// distinct sorts the values and drops the repeated ones.
func distinct(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}
