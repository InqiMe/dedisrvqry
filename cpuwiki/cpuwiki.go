// Package cpuwiki holds a table of CPUs with their release year, cores and threads, and looks a provider's CPU name up
// in it without guessing.
//
// The data of the built-in table, cpus.csv, was read from English Wikipedia and is licensed under CC BY-SA 4.0. The file
// carries the attribution.
//
// This package serves the finder, dedisrvqry, and may change whenever the finder needs it to.
package cpuwiki

import (
	"bytes"
	_ "embed"
)

// The table is embedded so that the binary needs no data file next to it.
//
//go:embed cpus.csv
var csvData []byte

// BuiltIn returns the table that is built into the program. It doesn't tell which rows Read left out, because a test
// makes sure that there are none.
func BuiltIn() (*Table, error) {
	table, _, err := Read(bytes.NewReader(csvData))
	return table, err
}
