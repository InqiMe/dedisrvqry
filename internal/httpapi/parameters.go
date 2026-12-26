package httpapi

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/store"
)

const (
	defaultLimit = 50
	largestLimit = 200
)

// acceptedValues are the values that the parameters with a fixed set of them take.
type acceptedValues struct{ providers, sources, vendors []string }

// parameter is one query parameter. read puts a value that isn't empty into the query, and its error says what is wrong
// with the value. Only a list may be given more than once.
type parameter struct {
	name string
	list bool
	read func(q *store.Query, value string, accepted acceptedValues) error
}

// parameters are those of /v1/offers in the order in which the API's document has them. It is also the order in which
// their problems are reported.
var parameters = []parameter{
	{"provider", true, func(q *store.Query, v string, a acceptedValues) error { return add(&q.Providers, v, a.providers) }},
	{"source", true, func(q *store.Query, v string, a acceptedValues) error { return add(&q.Sources, v, a.sources) }},
	{"country", true, func(q *store.Query, v string, _ acceptedValues) error { return addCountry(&q.Countries, v) }},
	{"cpu_vendor", true, func(q *store.Query, v string, a acceptedValues) error { return add(&q.CPUVendors, v, a.vendors) }},
	{"price_min", false, func(q *store.Query, v string, _ acceptedValues) error { return setEuros(&q.PriceCents.Min, v) }},
	{"price_max", false, func(q *store.Query, v string, _ acceptedValues) error { return setEuros(&q.PriceCents.Max, v) }},
	{"ram_gb_min", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.RAMGB.Min, v) }},
	{"ram_gb_max", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.RAMGB.Max, v) }},
	{"cores_min", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.Cores.Min, v) }},
	{"cores_max", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.Cores.Max, v) }},
	{"cpu_year_min", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.CPUYear.Min, v) }},
	{"cpu_year_max", false, func(q *store.Query, v string, _ acceptedValues) error { return setWhole(&q.CPUYear.Max, v) }},
	{"available", false, func(q *store.Query, v string, _ acceptedValues) error { return setBool(&q.Available, v) }},
	{"sort", false, func(q *store.Query, v string, _ acceptedValues) error { return setSort(q, v) }},
	{"limit", false, func(q *store.Query, v string, _ acceptedValues) error { return setLimit(&q.Limit, v) }},
	{"offset", false, func(q *store.Query, v string, _ acceptedValues) error { return setOffset(&q.Offset, v) }},
}

// readQuery turns the query string into a query of the store. Its error names the first problem that it finds, in the
// words that the reader gets.
func readQuery(address *url.URL, accepted acceptedValues) (store.Query, error) {
	// address.Query() would drop a part that doesn't parse, and the reader would take unfiltered offers for the answer.
	values, err := url.ParseQuery(address.RawQuery)
	if err != nil {
		return store.Query{}, fmt.Errorf(
			"the query string is malformed: %w; separate parameters with & and write a literal %% as %%25", err)
	}
	if err := checkNames(values); err != nil {
		return store.Query{}, err
	}
	query := store.Query{Limit: defaultLimit}
	for _, p := range parameters {
		given := values[p.name]
		if !p.list && len(given) > 1 {
			return store.Query{}, fmt.Errorf("%s: given more than once", p.name)
		}
		for _, value := range given {
			// No parameter takes an empty value.
			if value == "" {
				return store.Query{}, fmt.Errorf("%s: the value is empty", p.name)
			}
			if err := p.read(&query, value, accepted); err != nil {
				// A comma in a refused value of a list is most likely meant to separate two values.
				if p.list && strings.Contains(value, ",") {
					err = fmt.Errorf("%w; repeat the parameter for each value", err)
				}
				return store.Query{}, fmt.Errorf("%s: %w", p.name, err)
			}
		}
	}
	// A minimum and its maximum are compared once both have been read.
	for _, pair := range []struct {
		name string
		of   store.Range
	}{{"price", query.PriceCents}, {"ram_gb", query.RAMGB}, {"cores", query.Cores}, {"cpu_year", query.CPUYear}} {
		if pair.of.Min != nil && pair.of.Max != nil && *pair.of.Min > *pair.of.Max {
			low, high := pair.name+"_min", pair.name+"_max"
			return store.Query{}, fmt.Errorf("%s: %s is above %s, %s", low, values.Get(low), high, values.Get(high))
		}
	}
	return query, nil
}

// checkNames refuses a name that no parameter has, so that a misspelt filter can't silently give the wrong offers.
func checkNames(values url.Values) error {
	// The names are sorted, so that the same request always gets the same answer.
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if !slices.ContainsFunc(parameters, func(p parameter) bool { return p.name == name }) {
			names := make([]string, len(parameters))
			for i, p := range parameters {
				names[i] = p.name
			}
			// The quotes show a blank in the name, and a name that is empty.
			return fmt.Errorf("%q: unknown parameter; the parameters are %s", name, strings.Join(names, ", "))
		}
	}
	return nil
}

func add(list *[]string, value string, accepted []string) error {
	if !slices.Contains(accepted, value) {
		return fmt.Errorf("%q is not one of %s", value, strings.Join(accepted, ", "))
	}
	*list = append(*list, value)
	return nil
}

func addCountry(list *[]string, value string) error {
	if !offer.IsCountryCode(value) {
		return fmt.Errorf("%q is not a two-letter country code such as DE", value)
	}
	*list = append(*list, value)
	return nil
}

var numberPattern = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// setEuros sets one end of the price range, in cents.
func setEuros(end **int64, value string) error {
	if !numberPattern.MatchString(value) {
		return fmt.Errorf("%q is not a number such as 49.90", value)
	}
	if strings.HasPrefix(value, "-") {
		return belowZero(value)
	}
	// ParseEuros would round a third decimal away.
	if _, decimals, _ := strings.Cut(value, "."); len(decimals) > 2 {
		return fmt.Errorf("%q has more than two decimal places", value)
	}
	money, err := offer.ParseEuros(value)
	if err != nil {
		// After the checks above, only an amount with more digits than ParseEuros takes is left.
		return tooLarge(value)
	}
	*end = &money.AmountMinor
	return nil
}

var wholePattern = regexp.MustCompile(`^-?[0-9]+$`)

// wholeNumber reads a number that is 0 or more.
func wholeNumber(value string) (int, error) {
	if !wholePattern.MatchString(value) {
		return 0, notWhole(value)
	}
	if strings.HasPrefix(value, "-") {
		return 0, belowZero(value)
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		// The pattern admits only digits, so the number is out of range.
		return 0, tooLarge(value)
	}
	return number, nil
}

func notWhole(value string) error { return fmt.Errorf("%q is not a whole number", value) }

func belowZero(value string) error { return fmt.Errorf("%q is below 0", value) }

func tooLarge(value string) error { return fmt.Errorf("%q is too large", value) }

// setWhole sets one end of a range of whole numbers.
func setWhole(end **int64, value string) error {
	number, err := wholeNumber(value)
	if err != nil {
		return err
	}
	*end = new(int64(number))
	return nil
}

func setBool(field **bool, value string) error {
	if value != "true" && value != "false" {
		return fmt.Errorf("%q is not true or false", value)
	}
	*field = new(value == "true")
	return nil
}

var sortNames = [...]string{
	store.SortPrice:   "price",
	store.SortRAM:     "ram_gb",
	store.SortCores:   "cores",
	store.SortCPUYear: "cpu_year",
}

func setSort(q *store.Query, value string) error {
	name, descending := strings.CutPrefix(value, "-")
	key := slices.Index(sortNames[:], name)
	if key < 0 {
		return fmt.Errorf("%q is not one of %s, with or without a leading -", value, strings.Join(sortNames[:], ", "))
	}
	q.Sort, q.Descending = store.SortKey(key), descending
	return nil
}

func setLimit(limit *int, value string) error {
	if !wholePattern.MatchString(value) {
		return notWhole(value)
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 || number > largestLimit {
		return fmt.Errorf("%q is not between 1 and %d", value, largestLimit)
	}
	*limit = number
	return nil
}

func setOffset(offset *int, value string) error {
	number, err := wholeNumber(value)
	if err != nil {
		return err
	}
	*offset = number
	return nil
}
