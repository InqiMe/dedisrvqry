package builder

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/commentedcsv"
)

// readTable reads the table of processors, and refuses one with a row that the finder would leave out.
func readTable(file []byte) (*cpuwiki.Table, error) {
	table, leftOut, err := cpuwiki.Read(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	if len(leftOut) > 0 {
		return nil, fmt.Errorf("the finder can't use %d rows: %w", len(leftOut), errors.Join(leftOut...))
	}
	return table, nil
}

// addRows adds rows, which have to be sorted by key, to the table before and its file, and returns both. Each new row
// goes in front of the first one with a later key, and no line that was there changes. The new file is read again to make
// sure that it holds the old rows and the new ones.
func addRows(file []byte, before *cpuwiki.Table, rows []cpuwiki.Entry) ([]byte, *cpuwiki.Table, error) {
	head, body := splitHead(file, "key")
	added := bytes.NewBuffer(slices.Clone(head))
	rest := rows
	for line := range bytes.Lines(body) {
		key, _, _ := strings.Cut(string(line), ",")
		later := slices.IndexFunc(rest, func(row cpuwiki.Entry) bool { return row.Key > key })
		if later < 0 {
			later = len(rest)
		}
		added.Write(formatRows(rest[:later]))
		rest = rest[later:]
		added.Write(line)
	}
	added.Write(formatRows(rest))

	after, err := readTable(added.Bytes())
	if err != nil {
		return nil, nil, fmt.Errorf("the table with the new rows: %w", err)
	}
	isNew := func(e cpuwiki.Entry) bool { return slices.Contains(rows, e) }
	if entries := after.Entries(); len(entries) != len(before.Entries())+len(rows) ||
		!slices.Equal(slices.DeleteFunc(entries, isNew), before.Entries()) {
		return nil, nil, errors.New("the table with the new rows doesn't hold the old rows and the new ones")
	}
	return added.Bytes(), after, nil
}

// formatRows writes entries in the order of the table's columns.
func formatRows(entries []cpuwiki.Entry) []byte {
	records := make([][]string, len(entries))
	for i, e := range entries {
		records[i] = []string{e.Key, e.Vendor, e.Family, e.Model, strconv.Itoa(e.Year), strconv.Itoa(e.CoresPerSocket),
			strconv.Itoa(e.ThreadsPerSocket), e.SourcePage, strconv.FormatInt(e.Revision, 10)}
	}
	return formatRecords(records)
}

// formatRecords writes CSV, one record a line.
func formatRecords(records [][]string) []byte {
	var b bytes.Buffer
	// WriteAll only returns the errors of its writer, and a bytes.Buffer has none.
	_ = csv.NewWriter(&b).WriteAll(records)
	return b.Bytes()
}

// splitHead cuts a file below its header, which is the line whose first column has the given name. The head holds the
// comments above the header too.
func splitHead(file []byte, firstColumn string) (head, body []byte) {
	end := 0
	for line := range bytes.Lines(file) {
		end += len(line)
		if bytes.HasPrefix(line, []byte(firstColumn+",")) {
			break
		}
	}
	return file[:end], file[end:]
}

var problemColumns = []string{"subject", "problem", "since"}

// knownProblem is a line of the list of problems.
type knownProblem struct {
	subject string
	kind    Kind
	since   string // The day on which the problem was first met, such as "2026-12-26".
}

func readProblems(file []byte) ([]knownProblem, error) {
	var known []knownProblem
	err := commentedcsv.Read(bytes.NewReader(file), "list of problems", problemColumns, func(fields []string) error {
		known = append(known, knownProblem{fields[0], Kind(fields[1]), fields[2]})
		return nil
	})
	return known, err
}

// writeProblems returns the file with other lines below its header.
func writeProblems(file []byte, known []knownProblem) []byte {
	head, _ := splitHead(file, problemColumns[0])
	records := make([][]string, len(known))
	for i, line := range known {
		records[i] = []string{line.subject, string(line.kind), line.since}
	}
	return slices.Concat(head, formatRecords(records))
}
