// Package cpumatch turns a provider's CPU name into a CPU key and a socket count, and looks the key up in a CPU table
// without guessing.
package cpumatch

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/InqiMe/dedisrvqry/internal/cputable"
)

type Result struct {
	Key     string          // Empty when no family rule applies.
	Family  string          // The name of the family rule that applied, or empty.
	Sockets int             // The count the name states, such as 2 for "2x ...", and 1 when it states none.
	Entry   *cputable.Entry // Nil when the table has no entry for Key.
}

type Matcher struct {
	table *cputable.Table
}

func New(table *cputable.Table) *Matcher {
	return &Matcher{table: table}
}

// Match normalises name and looks its key up. A key that is not in the table gives no entry, even when a similar key
// is there: a wrong year is worse than no year.
func (m *Matcher) Match(name string) Result {
	result := Normalize(name)
	if result.Key == "" {
		return result
	}
	if entry, found := m.table.Lookup(result.Key); found {
		result.Entry = &entry
	}
	return result
}

var (
	trademarks     = strings.NewReplacer("(r)", " ", "(tm)", " ", "®", " ", "™", " ")
	socketPrefix   = regexp.MustCompile(`^\s*(\d+)\s*x\s+`)
	clockSpeed     = regexp.MustCompile(`(?:[@-]\s*)?\b\d+(?:\.\d+)?\s*ghz\b`)
	coreAnnotation = regexp.MustCompile(`\b\d+c/\d+t\b`)
	fillerWords    = regexp.MustCompile(`\b(?:cpu|processor)\b`)
	vendorWord     = regexp.MustCompile(`^(?:intel|amd)\s+`)
	spaces         = regexp.MustCompile(`\s+`)
)

// Normalize returns the key, family rule and socket count for name. It leaves Entry nil, which Match fills.
//
// The name is cleaned before any rule runs, so that the rules only see the part that identifies the CPU. Providers add
// trademark signs, clock speeds and core counts, and the rules would otherwise need to allow for each of them.
func Normalize(name string) Result {
	s := trademarks.Replace(strings.ToLower(name))
	result := Result{Sockets: 1}
	if m := socketPrefix.FindStringSubmatch(s); m != nil {
		sockets, err := strconv.Atoi(m[1])
		if err != nil || sockets < 1 {
			// A count of zero, or one too large to parse, is not a server, so the name gets no key.
			return Result{Sockets: 1}
		}
		result.Sockets = sockets
		s = s[len(m[0]):]
	}
	s = clockSpeed.ReplaceAllString(s, " ")
	s = coreAnnotation.ReplaceAllString(s, " ")
	s = fillerWords.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	s = vendorWord.ReplaceAllString(s, "")
	for _, r := range rules {
		if m := r.pattern.FindStringSubmatch(s); m != nil {
			result.Key, result.Family = r.key(m), r.family
			return result
		}
	}
	return result
}

type rule struct {
	family  string
	pattern *regexp.Regexp
	key     func(m []string) string
}

// rules are tried in order. Each exists because offers carry its family. A key always starts with its family, so
// model numbers from different families never collide.
var rules = []rule{
	// "core i7-6700", "core i9-12900k".
	{"Core", regexp.MustCompile(`^core (i[3579])-(\d{4,5}[a-z]{0,3})$`),
		func(m []string) string { return "core-" + m[1] + "-" + m[2] }},
	// "core ultra 7 265". The model number is unique across tiers.
	{"Core Ultra", regexp.MustCompile(`^core ultra [3579] (\d{3}[a-z]{0,2})$`),
		func(m []string) string { return "core-ultra-" + m[1] }},
	// With or without "xeon", with or without a space before the version: "e5-2680v4", "xeon e3-1275 v6",
	// "e5-2630lv4". Without a version it is a first-generation part, and a key of its own.
	{"Xeon E3/E5/E7", regexp.MustCompile(`^(?:xeon )?(e[357])-(\d{4}[a-z]?) ?(v\d)?$`),
		func(m []string) string { return "xeon-" + m[1] + "-" + m[2] + m[3] }},
	// "xeon e-2176g".
	{"Xeon E", regexp.MustCompile(`^xeon e-(\d{4}[a-z]{0,2})$`),
		func(m []string) string { return "xeon-e-" + m[1] }},
	// "xeon w-2145".
	{"Xeon W", regexp.MustCompile(`^xeon w-(\d{4,5}[a-z]{0,2})$`),
		func(m []string) string { return "xeon-w-" + m[1] }},
	// Hetzner writes "xeon gold 6731p" for a Xeon 6, a series without metals. The recorded Wikipedia lists have no Xeon
	// Gold with a number from 6700 on.
	{"Xeon 6", regexp.MustCompile(`^xeon gold (67\d{2}p)$`),
		func(m []string) string { return "xeon-" + m[1] }},
	// With or without "xeon": "xeon gold 5412u", "gold 6230r".
	{"Xeon Scalable", regexp.MustCompile(`^(?:xeon )?(bronze|silver|gold|platinum) (\d{4}[a-z]{0,2})$`),
		func(m []string) string { return "xeon-" + m[1] + "-" + m[2] }},
	// Xeon 6 has no metal: "xeon 6741p". Only the 6000 numbers belong to it, so that an older name such as "xeon 5160"
	// gets no key instead of a wrong family.
	{"Xeon 6", regexp.MustCompile(`^xeon (6\d{3}[a-z]{0,2})$`),
		func(m []string) string { return "xeon-" + m[1] }},
	// With or without the tier digit: "ryzen 9 5950x", "ryzen 7700x", "ryzen 7 pro 8700ge".
	{"Ryzen", regexp.MustCompile(`^ryzen (?:[3579] )?(pro )?(\d{4}[a-z0-9]{0,3})$`),
		func(m []string) string { return "ryzen-" + proPrefix(m[1]) + m[2] }},
	// With or without "ryzen": "threadripper pro 7965wx".
	{"Threadripper", regexp.MustCompile(`^(?:ryzen )?threadripper (pro )?(\d{4}[a-z]{0,2})$`),
		func(m []string) string { return "threadripper-" + proPrefix(m[1]) + m[2] }},
	// "epyc 7401p", "epyc 9274f", "epyc 4584px".
	{"EPYC", regexp.MustCompile(`^epyc (\d{4}[a-z]{0,2})$`),
		func(m []string) string { return "epyc-" + m[1] }},
}

// proPrefix keeps "PRO" in a key, because a PRO part is a model of its own.
func proPrefix(capture string) string {
	if capture == "" {
		return ""
	}
	return "pro-"
}
