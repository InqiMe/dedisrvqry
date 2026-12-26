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

	"github.com/InqiMe/dedisrvqry/internal/cpudata"
	"github.com/InqiMe/dedisrvqry/internal/cpumatch"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// TestCPUTableEntries checks every row of the project's CPU table: the matcher can reach it, and it is attributed.
func TestCPUTableEntries(t *testing.T) {
	table, err := cpudata.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	entries := table.Entries()
	if len(entries) == 0 {
		t.Fatal("the CPU table is empty")
	}
	for _, e := range entries {
		t.Run(e.Key, func(t *testing.T) {
			if r := cpumatch.Normalize(e.Model); r.Key != e.Key {
				t.Errorf("model %q normalises to %q (rule %q), want its key %q", e.Model, r.Key, r.Family, e.Key)
			}
			if e.Vendor != "intel" && e.Vendor != "amd" {
				t.Errorf("vendor %q is not intel or amd", e.Vendor)
			}
			if e.CoresPerSocket < 1 || e.ThreadsPerSocket < e.CoresPerSocket {
				t.Errorf("cores %d and threads %d per socket are not plausible", e.CoresPerSocket, e.ThreadsPerSocket)
			}
			if e.Year < 1995 || e.Year > time.Now().Year() {
				t.Errorf("year %d is not plausible", e.Year)
			}
			if e.Family == "" || e.SourcePage == "" || e.Revision <= 0 {
				t.Errorf("family %q, source page %q or revision %d is missing", e.Family, e.SourcePage, e.Revision)
			}
		})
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
	table, err := cpudata.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	matcher := cpumatch.New(table)
	missing := readMissingFromWikipedia(t)
	var unresolved []string
	for _, l := range readCPUNameLists(t) {
		r := matcher.Match(l.name)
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
	table, err := cpudata.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	matcher := cpumatch.New(table)
	for _, l := range readCPUNameLists(t) {
		if l.stated == nil {
			continue
		}
		r := matcher.Match(l.name)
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
