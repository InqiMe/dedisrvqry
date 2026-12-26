// Package commentedcsv reads CSV files that carry comment lines and begin with a fixed header row.
package commentedcsv

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Read reads CSV from r and calls row with the fields of each row after the header. Lines that begin with # are
// comments. The header has to be columns, and each row needs as many fields. An error begins with what, which says what
// is read, such as "CPU table". An error that row returns ends the reading and gets the row's line in the file.
func Read(r io.Reader, what string, columns []string, row func(fields []string) error) error {
	reader := csv.NewReader(r)
	reader.Comment = '#'
	reader.FieldsPerRecord = len(columns)
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("%s header: %w", what, err)
	}
	if !slices.Equal(header, columns) {
		return fmt.Errorf("%s header is %q, want %q", what, header, columns)
	}
	for {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			// The error of encoding/csv names the line itself.
			return fmt.Errorf("%s: %w", what, err)
		}
		line, _ := reader.FieldPos(0)
		if err := row(fields); err != nil {
			return fmt.Errorf("%s line %d: %w", what, line, err)
		}
	}
}
