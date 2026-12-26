package tests

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// TestBuiltInCPUTable reads the file of the built-in table, since BuiltIn does not tell which rows it left out. A person
// who adds a row that Read cannot use would otherwise find the CPU still missing, without a reason.
func TestBuiltInCPUTable(t *testing.T) {
	file, err := os.Open("../cpuwiki/cpus.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	table, leftOut, err := cpuwiki.Read(file)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	for _, reason := range leftOut {
		t.Errorf("left out: %v", reason)
	}
	for _, e := range table.Entries() {
		// Read does not ask the clock and accepts any year up to 2099.
		if e.Year > time.Now().Year() {
			t.Errorf("the year %d of %s is in the future", e.Year, e.Key)
		}
	}
}

// cpuNameLine is one data line of a CPU name list. Its stated field is nil when the source states no counts.
type cpuNameLine struct {
	source  string
	sockets int
	name    string
	stated  *offer.CPUCounts
}

const missingFromWikipedia = "missing-from-wikipedia.txt"

// readCPUNameLists reads every testdata/cpu-names/<source>.txt except the missing-from-Wikipedia list.
func readCPUNameLists(t *testing.T) []cpuNameLine {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "cpu-names", "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []cpuNameLine
	for _, file := range files {
		if filepath.Base(file) == missingFromWikipedia {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sourceName := strings.TrimSuffix(filepath.Base(file), ".txt")
		for _, text := range strings.Split(string(body), "\n") {
			if text == "" || strings.HasPrefix(text, "#") {
				continue
			}
			fields := strings.Split(text, "\t")
			if len(fields) != 2 && len(fields) != 4 {
				t.Fatalf("%s: line %q has %d tab-separated fields, want 2 or 4", file, text, len(fields))
			}
			numbers := make([]int, 0, 3)
			for _, i := range []int{0, 2, 3} {
				if i >= len(fields) {
					break
				}
				n, err := strconv.Atoi(fields[i])
				if err != nil {
					t.Fatalf("%s: line %q: field %d is not a number", file, text, i+1)
				}
				numbers = append(numbers, n)
			}
			line := cpuNameLine{source: sourceName, sockets: numbers[0], name: fields[1]}
			if len(numbers) == 3 {
				line.stated = &offer.CPUCounts{Cores: numbers[1], Threads: numbers[2]}
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		t.Fatal("no CPU name lists; record them with go test ./tests -run TestRecord -record, which asks the providers")
	}
	return lines
}

// readMissingFromWikipedia returns the CPU keys known to have no Wikipedia row. A missing file means an empty list.
func readMissingFromWikipedia(t *testing.T) map[string]bool {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "cpu-names", missingFromWikipedia))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}
	}
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	for _, text := range strings.Split(string(body), "\n") {
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Split(text, "\t")
		if len(fields) != 3 || fields[1] == "" || fields[2] == "" {
			t.Fatalf("%s: line %q is not <key> <date checked> <page searched>", missingFromWikipedia, text)
		}
		missing[fields[0]] = true
	}
	return missing
}

// TestCPUCoverage resolves every recorded CPU name. A name must reach a CPU entry, or its key must be on the
// missing-from-Wikipedia list; a listed key that has gained an entry fails too.
func TestCPUCoverage(t *testing.T) {
	table, err := cpuwiki.BuiltIn()
	if err != nil {
		t.Fatalf("BuiltIn: %v", err)
	}
	missing := readMissingFromWikipedia(t)
	var unresolved []string
	for _, l := range readCPUNameLists(t) {
		r := table.Match(l.name)
		switch {
		case r.Key == "":
			unresolved = append(unresolved, fmt.Sprintf("%s: %q: no family rule", l.source, l.name))
		case r.Entry != nil && missing[r.Key]:
			t.Errorf("%s is on the missing-from-Wikipedia list but has a CPU entry; take it off the list", r.Key)
		case r.Entry == nil && !missing[r.Key]:
			unresolved = append(unresolved,
				fmt.Sprintf("%s: %q: key %s has no CPU entry", l.source, l.name, r.Key))
		}
	}
	slices.Sort(unresolved)
	for _, u := range unresolved {
		t.Error(u)
	}
}

// TestStatedCPUCounts checks the CPU table against the providers' own counts, over every recorded CPU name.
func TestStatedCPUCounts(t *testing.T) {
	table, err := cpuwiki.BuiltIn()
	if err != nil {
		t.Fatalf("BuiltIn: %v", err)
	}
	for _, l := range readCPUNameLists(t) {
		if l.stated == nil {
			continue
		}
		r := table.Match(l.name)
		if r.Entry == nil {
			// TestCPUCoverage reports a name without an entry.
			continue
		}
		cores, threads := r.Entry.CoresPerSocket*l.sockets, r.Entry.ThreadsPerSocket*l.sockets
		if cores != l.stated.Cores || threads != l.stated.Threads {
			t.Errorf("%s: %q: the table gives %d cores and %d threads for %d sockets, the provider states %d and %d",
				l.source, l.name, cores, threads, l.sockets, l.stated.Cores, l.stated.Threads)
		}
	}
}
