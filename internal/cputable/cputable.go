// Package cputable holds a table of CPUs with their release year, cores and threads, which it reads from CSV.
package cputable

import (
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/InqiMe/dedisrvqry/internal/commentedcsv"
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

type Table struct {
	entries []Entry
	byKey   map[string]int
}

// Load reads a CPU table from CSV. Lines that begin with # are comments, and a repeated key is an error.
func Load(r io.Reader) (*Table, error) {
	table := &Table{byKey: map[string]int{}}
	err := commentedcsv.Read(r, "CPU table", columns, func(record []string) error {
		entry, err := parseEntry(record)
		if err != nil {
			return err
		}
		if _, repeated := table.byKey[entry.Key]; repeated {
			return fmt.Errorf("key %q appears twice", entry.Key)
		}
		table.byKey[entry.Key] = len(table.entries)
		table.entries = append(table.entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return table, nil
}

func (t *Table) Lookup(key string) (Entry, bool) {
	i, ok := t.byKey[key]
	if !ok {
		return Entry{}, false
	}
	return t.entries[i], true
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
