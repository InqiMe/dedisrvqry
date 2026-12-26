package cpuwiki

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/commentedcsv"
)

type Entry struct {
	Key              string
	Vendor           string
	Family           string
	Model            string
	Year             int
	CoresPerSocket   int
	ThreadsPerSocket int
	SourcePage       string // The title of the Wikipedia page the row was read from.
	Revision         int64  // That page's revision ID when it was read.
}

var columns = []string{
	"key", "vendor", "family", "model", "year", "cores_per_socket", "threads_per_socket", "source_page", "revision",
}

// Table is a table of CPUs. It never changes after Read, so several goroutines may use it at once.
type Table struct {
	entries []Entry
	byKey   map[string]int
}

// Read reads a CPU table from CSV. Lines that begin with # are comments.
//
// A program can read a table that is newer than itself, with rows that only newer code can use. So Read leaves out each
// row that it can't use, and leftOut has one reason for each of them, in the order of the file.
//
// A usable row has the vendor intel or amd, at least one core, no fewer threads than cores, a year from 1995 to 2099, a
// family, a source page and a revision above zero. Its model has to give its key, as Normalize reads it.
//
// Broken CSV, another header, a repeated key and a table without a usable row are errors, because then the file as a
// whole can't be trusted. A key also counts as repeated when one of its rows is unusable. With an error, Read returns
// neither a table nor reasons.
func Read(r io.Reader) (table *Table, leftOut []error, err error) {
	table = &Table{byKey: map[string]int{}}
	seen := map[string]bool{} // The keys of all rows, also of those left out.
	err = commentedcsv.Read(r, "CPU table", columns, func(record []string) error {
		key := record[0]
		if seen[key] {
			return fmt.Errorf("key %q appears twice", key)
		}
		seen[key] = true
		entry, err := parseEntry(record)
		if err == nil {
			err = entry.check()
		}
		if err != nil {
			leftOut = append(leftOut, fmt.Errorf("row %q: %w", key, err))
			return nil
		}
		table.byKey[key] = len(table.entries)
		table.entries = append(table.entries, entry)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(table.entries) == 0 {
		err = errors.New("CPU table: no usable row")
		if len(leftOut) > 0 {
			err = fmt.Errorf("%w; the first of %d: %w", err, len(leftOut), leftOut[0])
		}
		return nil, nil, err
	}
	return table, leftOut, nil
}

// Entries returns a copy of the entries in file order, so a caller cannot change the table.
func (t *Table) Entries() []Entry {
	return slices.Clone(t.entries)
}

func parseEntry(record []string) (Entry, error) {
	// The indices 4 to 6 and 8 are positions in columns, which commentedcsv.Read has already checked against the header.
	numbers := make([]int, 3)
	for i, column := range []int{4, 5, 6} {
		n, err := strconv.Atoi(record[column])
		if err != nil {
			return Entry{}, fmt.Errorf("%s %q is not a number", columns[column], record[column])
		}
		numbers[i] = n
	}
	revision, err := strconv.ParseInt(record[8], 10, 64)
	if err != nil {
		return Entry{}, fmt.Errorf("revision %q is not a number", record[8])
	}
	return Entry{
		Key:              record[0],
		Vendor:           record[1],
		Family:           record[2],
		Model:            record[3],
		Year:             numbers[0],
		CoresPerSocket:   numbers[1],
		ThreadsPerSocket: numbers[2],
		SourcePage:       record[7],
		Revision:         revision,
	}, nil
}

// check returns why the finder can't use the entry, or nil when it can.
func (e Entry) check() error {
	found := Normalize(e.Model)
	switch {
	case e.Vendor != "intel" && e.Vendor != "amd":
		return fmt.Errorf("vendor %q is neither intel nor amd", e.Vendor)
	case e.CoresPerSocket < 1:
		return fmt.Errorf("%d cores are too few", e.CoresPerSocket)
	case e.ThreadsPerSocket < e.CoresPerSocket:
		return fmt.Errorf("%d threads are fewer than the %d cores", e.ThreadsPerSocket, e.CoresPerSocket)
	case e.Year < 1995 || e.Year > 2099:
		return fmt.Errorf("year %d is not from 1995 to 2099", e.Year)
	case e.Family == "":
		return errors.New("the family is missing")
	case e.SourcePage == "":
		return errors.New("the source page is missing")
	case e.Revision < 1:
		return fmt.Errorf("revision %d is not a revision ID", e.Revision)
	case found.Key == "":
		return fmt.Errorf("no family rule applies to the model %q", e.Model)
	case found.Key != e.Key:
		// A name of this model wouldn't find the entry, and a name of the key's own model would find a wrong one.
		return fmt.Errorf("the model %q gives the key %q", e.Model, found.Key)
	}
	return nil
}
