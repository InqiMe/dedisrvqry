// Package cpudata holds this project's CPU table. Its data was read from English Wikipedia and is licensed under
// CC BY-SA 4.0; cpus.csv carries the attribution. Only the service and the tests import it, so the other packages can
// be reused without the data.
package cpudata

import (
	"bytes"
	_ "embed"

	"github.com/InqiMe/dedisrvqry/internal/cputable"
)

// The table is embedded so that the binary needs no data file next to it.
//
//go:embed cpus.csv
var csvData []byte

func Load() (*cputable.Table, error) {
	return cputable.Load(bytes.NewReader(csvData))
}
