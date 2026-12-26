package tests

import (
	"regexp"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
)

// cpumatchTable is a small table with placeholder facts, so that these tests don't change with the project's own data. It
// has at least one processor of each fixture, because the collector refuses a feed of whose processors the table knows
// none.
const cpumatchTable = cputableHeader +
	"core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n" +
	"xeon-e3-1275v6,intel,Xeon E3,Xeon E3-1275 v6,2000,1,2,test page,1\n" +
	"xeon-e5-2680v4,intel,Xeon E5,Xeon E5-2680 v4,2000,1,2,test page,1\n" +
	"ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2000,1,2,test page,1\n" +
	"ryzen-3700x,amd,Ryzen 7,Ryzen 7 3700X,2000,1,2,test page,1\n"

// matchTable returns cpumatchTable.
func matchTable(t *testing.T) *cpuwiki.Table {
	t.Helper()
	return readCPUTable(t, cpumatchTable)
}

// readCPUTable returns the table in csv, every row of which has to be usable.
func readCPUTable(t *testing.T, csv string) *cpuwiki.Table {
	t.Helper()
	table, leftOut, err := cpuwiki.Read(strings.NewReader(csv))
	if err != nil || len(leftOut) > 0 {
		t.Fatalf("Read: error %v, rows left out: %v", err, leftOut)
	}
	return table
}

// normalizeCases are CPU names with what Normalize reads from them.
var normalizeCases = []struct {
	name        string
	wantKey     string
	wantFamily  string
	wantSockets int
}{
	// A plain name, a socket count, another vendor, and a version with a capital V.
	{"Intel Core i7-6700", "core-i7-6700", "Core", 1},
	{"2x Intel Xeon E5-2680v4", "xeon-e5-2680v4", "Xeon E3/E5/E7", 2},
	{"AMD Ryzen 9 5950X", "ryzen-5950x", "Ryzen", 1},
	{"Intel Xeon E3-1275V6", "xeon-e3-1275v6", "Xeon E3/E5/E7", 1},
	// One name per family rule, as the providers write them.
	{"Intel Core i9-12900K", "core-i9-12900k", "Core", 1},
	{"Intel Core Ultra 7 265", "core-ultra-265", "Core Ultra", 1},
	{"E5-2620v4", "xeon-e5-2620v4", "Xeon E3/E5/E7", 1},
	{"2x E5-2630Lv4", "xeon-e5-2630lv4", "Xeon E3/E5/E7", 2},
	{"Intel XEON E-2176G", "xeon-e-2176g", "Xeon E", 1},
	{"Intel Xeon W-2145", "xeon-w-2145", "Xeon W", 1},
	{"Intel Xeon Gold 5412U", "xeon-gold-5412u", "Xeon Scalable", 1},
	{"Intel Gold 6230R", "xeon-gold-6230r", "Xeon Scalable", 1},
	{"2x Intel GOLD 6330 56c/112t - 2.0GHz", "xeon-gold-6330", "Xeon Scalable", 2},
	{"Intel Xeon 6741P", "xeon-6741p", "Xeon 6", 1},
	// Hetzner writes a metal for two parts of the Xeon 6 series, which has none.
	{"Intel Xeon Gold 6731P", "xeon-6731p", "Xeon 6", 1},
	{"Intel Xeon Gold 6787P", "xeon-6787p", "Xeon 6", 1},
	{"AMD Ryzen 7 PRO 1700X", "ryzen-pro-1700x", "Ryzen", 1},
	{"AMD Ryzen 7700X", "ryzen-7700x", "Ryzen", 1},
	{"AMD Ryzen 9 7950X3D", "ryzen-7950x3d", "Ryzen", 1},
	{"AMD Threadripper PRO 7965WX", "threadripper-pro-7965wx", "Threadripper", 1},
	{"2x AMD EPYC 7402 48c/96t - 2.80GHz", "epyc-7402", "EPYC", 2},
	{"AMD Epyc 4564P", "epyc-4564p", "EPYC", 1},
	// Trademarks, the word CPU and a clock after @ are cleaned away.
	{"Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz", "xeon-e5-2680v4", "Xeon E3/E5/E7", 1},
	// Families without a rule.
	{"Intel Atom N2800", "", "", 1},
	{"Intel Pentium G4560", "", "", 1},
	// Spellings that differ in case, and socket counts that are written with a space, as in "2 x".
	{"AMD EPYC 4584PX", "epyc-4584px", "EPYC", 1},
	{"AMD EPYC 4344P", "epyc-4344p", "EPYC", 1},
	{"AMD Epyc 7413", "epyc-7413", "EPYC", 1},
	{"AMD RYZEN 9 9950X", "ryzen-9950x", "Ryzen", 1},
	{"AMD Ryzen 7 Pro 3700", "ryzen-pro-3700", "Ryzen", 1},
	{"AMD Ryzen 5 5600X", "ryzen-5600x", "Ryzen", 1},
	{"Intel Xeon Silver 4214R", "xeon-silver-4214r", "Xeon Scalable", 1},
	{"Intel Xeon Gold 6312U", "xeon-gold-6312u", "Xeon Scalable", 1},
	{"Intel Xeon E5-2680 v3", "xeon-e5-2680v3", "Xeon E3/E5/E7", 1},
	{"Intel Xeon E5-1650v4", "xeon-e5-1650v4", "Xeon E3/E5/E7", 1},
	{"Intel Xeon E-2274G", "xeon-e-2274g", "Xeon E", 1},
	{"Intel Core i7-7700K", "core-i7-7700k", "Core", 1},
	{"2 x Intel Xeon Gold 6132", "xeon-gold-6132", "Xeon Scalable", 2},
	{"2 x AMD EPYC 4584PX", "epyc-4584px", "EPYC", 2},
}

// noKeyNames are names that must give no key: a token after the model, a family before the 6000 numbers, a socket count
// that is not a server, and a near miss.
var noKeyNames = []string{
	"AMD EPYC 7402 24-Core Processor",
	"Intel Xeon Gold 6230 R",
	"Intel Xeon 5160",
	"0x Intel Xeon Gold 6132",
	"99999999999999999999x Intel Xeon Gold 6132",
	"AMD Epyc 74020",
	"Intel Xeon Gold 61",
}

func TestNormalize(t *testing.T) {
	for _, c := range normalizeCases {
		t.Run(c.name, func(t *testing.T) {
			r := cpuwiki.Normalize(c.name)
			if r.Key != c.wantKey || r.Family != c.wantFamily || r.Sockets != c.wantSockets || r.Entry != nil {
				t.Fatalf("Normalize(%q) = %+v; want key %q, family %q, %d sockets, no entry",
					c.name, r, c.wantKey, c.wantFamily, c.wantSockets)
			}
		})
	}
}

func TestNormalizeGivesNoKey(t *testing.T) {
	for _, name := range noKeyNames {
		t.Run(name, func(t *testing.T) {
			r := cpuwiki.Normalize(name)
			if r.Key != "" || r.Family != "" || r.Sockets != 1 || r.Entry != nil {
				t.Fatalf("Normalize(%q) = %+v; want no key, no family, 1 socket", name, r)
			}
		})
	}
}

// TestNormalizedKeysAreWellFormed checks the key invariant over every key that the names of normalizeCases give: only
// a-z, 0-9 and -, and a prefix that names the family.
func TestNormalizedKeysAreWellFormed(t *testing.T) {
	wellFormed := regexp.MustCompile(`^[a-z0-9-]+$`)
	prefixes := map[string]string{
		"Core": "core-", "Core Ultra": "core-ultra-", "Xeon E3/E5/E7": "xeon-", "Xeon E": "xeon-", "Xeon W": "xeon-",
		"Xeon Scalable": "xeon-", "Xeon 6": "xeon-", "Ryzen": "ryzen-", "Threadripper": "threadripper-", "EPYC": "epyc-",
	}
	for _, c := range normalizeCases {
		if c.wantKey == "" {
			continue
		}
		r := cpuwiki.Normalize(c.name)
		prefix, known := prefixes[r.Family]
		if !known {
			t.Errorf("Normalize(%q) gave unknown family %q", c.name, r.Family)
			continue
		}
		if !wellFormed.MatchString(r.Key) || !strings.HasPrefix(r.Key, prefix) {
			t.Errorf("Normalize(%q) key %q is not well formed or does not start with %q", c.name, r.Key, prefix)
		}
	}
}

func TestMatchNeverGuesses(t *testing.T) {
	table := matchTable(t)
	cases := []struct {
		name, wantKey string
		wantEntry     bool
	}{
		{"2x Intel Xeon E5-2680v4", "xeon-e5-2680v4", true},
		{"Intel Xeon E5-2680", "xeon-e5-2680", false}, // the first-generation part, from another year
		{"AMD Ryzen 9 5950", "ryzen-5950", false},
		{"Intel Atom N2800", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := table.Match(c.name)
			if r.Key != c.wantKey || (r.Entry != nil) != c.wantEntry {
				t.Fatalf("Match(%q) = key %q, entry %+v; want key %q, an entry: %v",
					c.name, r.Key, r.Entry, c.wantKey, c.wantEntry)
			}
			if r.Entry != nil && r.Entry.Key != r.Key {
				t.Errorf("entry %q does not belong to key %q", r.Entry.Key, r.Key)
			}
		})
	}
}
