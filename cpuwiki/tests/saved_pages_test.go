package tests

import (
	"errors"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"

	"github.com/InqiMe/wikitables"
)

var savedPages = flag.String("pages", "", "build rows from the saved Wikipedia pages in this directory")

// TestSavedPages takes rows out of the table and lets the builder read them again from saved pages. It runs only with
// -pages, since the pages aren't part of the repository. It needs the revisions that the rows name, so it fits the table
// as it was on 26 December 2026.
func TestSavedPages(t *testing.T) {
	if *savedPages == "" {
		t.Skip("without -pages there are no pages to read")
	}
	documents := readDocuments(t, *savedPages)
	page := func(title string) (int, []byte) {
		if document, found := documents[title]; found {
			return http.StatusOK, document
		}
		return http.StatusNotFound, nil
	}
	table, err := os.ReadFile("../cpus.csv")
	if err != nil {
		t.Fatal(err)
	}
	built, err := cpuwiki.BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	models := map[string]string{} // By key.
	for _, e := range built.Entries() {
		models[e.Key] = e.Model
	}

	t.Run("three rows come back", func(t *testing.T) {
		keys := []string{"epyc-7401p", "ryzen-pro-1700x", "xeon-w-2295"}
		less, taken := without(string(table), func(key string) bool { return slices.Contains(keys, key) })
		if !slices.Equal(taken, keys) {
			t.Fatalf("took out %q, want %q", taken, keys)
		}
		directory := directoryWith(t, less, noProblems)
		w := &web{t: t, names: []string{models[keys[0]], models[keys[1]], models[keys[2]]}, page: page}
		if err := run(t, directory, w, today); err != nil {
			t.Errorf("Run gave %v", err)
		}
		checkFile(t, directory, "cpus.csv", string(table))
		checkFile(t, directory, "problems.csv", noProblems)
		checkRequests(t, w, 5+6+2)
	})

	t.Run("all complete rows come back", func(t *testing.T) {
		less, taken := without(string(table), func(key string) bool { return key != "epyc-7313" })
		directory := directoryWith(t, less, noProblems)
		w := &web{t: t, page: page}
		for _, key := range taken {
			w.names = append(w.names, models[key])
		}
		if err := run(t, directory, w, today); !errors.Is(err, builder.ErrNewProblem) {
			t.Errorf("Run gave %v, want %v", err, builder.ErrNewProblem)
		}
		problems, err := os.ReadFile(filepath.Join(directory, "problems.csv"))
		if err != nil {
			t.Fatal(err)
		}
		var incomplete []string
		for line := range strings.Lines(strings.TrimPrefix(string(problems), noProblems)) {
			key, rest, _ := strings.Cut(line, ",")
			if rest != "row not complete,2026-12-26\n" {
				t.Errorf("the list of problems has the line %q", line)
			}
			incomplete = append(incomplete, key)
		}
		// Every other row has to be back, byte for byte and in its place.
		want, left := without(string(table), func(key string) bool { return slices.Contains(incomplete, key) })
		checkFile(t, directory, "cpus.csv", want)
		if !slices.Equal(left, incomplete) {
			t.Errorf("the table lacks %q, and the list of problems has %q", left, incomplete)
		}
		t.Logf("of %d rows, %d came back and %d aren't complete: %q",
			len(taken), len(taken)-len(incomplete), len(incomplete), incomplete)
		if len(taken) != 99 || len(incomplete) != 29 {
			t.Errorf("%d of %d rows aren't complete, want 29 of 99", len(incomplete), len(taken))
		}
		checkRequests(t, w, 22)
	})

	// The builder compares every page with the rows that it gave before. In the real table, they have to agree.
	t.Run("every page still gives its old rows", func(t *testing.T) {
		var keys []string // One key for each page, so that every page is asked for and most rows stay.
		for _, mapping := range builder.Pages {
			i := slices.IndexFunc(built.Entries(), func(e cpuwiki.Entry) bool { return e.SourcePage == mapping.Title })
			keys = append(keys, built.Entries()[i].Key)
		}
		less, taken := without(string(table), func(key string) bool { return slices.Contains(keys, key) })
		directory := directoryWith(t, less, noProblems)
		w := &web{t: t, page: page}
		for _, key := range taken {
			w.names = append(w.names, models[key])
		}
		if err := run(t, directory, w, today); !errors.Is(err, builder.ErrNewProblem) {
			t.Errorf("Run gave %v, want %v", err, builder.ErrNewProblem)
		}
		problems, err := os.ReadFile(filepath.Join(directory, "problems.csv"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(problems), "page changed") {
			t.Errorf("the list of problems has a changed page:\n%s\n%s", problems, w.log.String())
		}
		checkRequests(t, w, 22)
	})

	t.Run("the first year of every page", func(t *testing.T) {
		year := regexp.MustCompile(`\b(?:19|20)\d\d\b`)
		for _, mapping := range builder.Pages {
			saved, err := wikitables.Parse(documents[mapping.Title])
			if err != nil {
				t.Fatal(err)
			}
			var years []string
			for _, dated := range mapping.Tables {
				if dated.Date == nil {
					continue
				}
				for _, table := range saved.FindTables(dated.Headings...) {
					for _, column := range table.FindColumns(dated.Date.Header...) {
						for _, row := range table.Rows {
							if found := year.FindString(row.Cells[column].Text); found != "" {
								years = append(years, found)
							}
						}
					}
				}
			}
			first := 0
			if len(years) > 0 {
				first, _ = strconv.Atoi(slices.Min(years))
			}
			if mapping.FirstYear != first {
				t.Errorf("%s: the first year in its tables is %d, and the mapping has %d", mapping.Title, first, mapping.FirstYear)
			}
		}
	})
}

// checkRequests counts the requests of a run, and no page may be asked for twice.
func checkRequests(t *testing.T, w *web, pages int) {
	t.Helper()
	t.Logf("%d requests to Hetzner and %d to Wikipedia", w.hetznerRequests, len(w.asked))
	different := slices.Compact(slices.Sorted(slices.Values(w.asked)))
	if w.hetznerRequests != 2 || len(w.asked) != pages || len(different) != pages {
		t.Errorf("%d requests to Hetzner, and %d to Wikipedia for %d pages, want 2, %d and %d",
			w.hetznerRequests, len(w.asked), len(different), pages, pages)
	}
}

// without returns the table without the rows that out names, and the keys of those rows.
func without(table string, out func(key string) bool) (less string, taken []string) {
	var kept strings.Builder
	header := false // Whether the header is above the line.
	for line := range strings.Lines(table) {
		key, _, _ := strings.Cut(line, ",")
		if header && out(key) {
			taken = append(taken, key)
			continue
		}
		header = header || key == "key"
		kept.WriteString(line)
	}
	return kept.String(), taken
}

// readDocuments reads every .html file in the directory, by the title of its page.
func readDocuments(t *testing.T, directory string) map[string][]byte {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(directory, "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	documents := map[string][]byte{}
	for _, name := range names {
		document, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		page, err := wikitables.Parse(document)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(name), err)
		}
		documents[page.Title] = document
	}
	return documents
}
