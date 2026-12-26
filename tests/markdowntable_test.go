package tests

import (
	"errors"
	"reflect"
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/markdowntable"
)

// sampleMarkdown has text and a list before the first table, a link and a code span in cells, an empty cell, and a
// second table that Parse must ignore.
const sampleMarkdown = "# A heading\n\nSome text, then a list:\n\n- one\n- two\n\n" +
	"| Server | CPU | GPU | EUR/month |\n" +
	"|---|---|---|---:|\n" +
	"| [MA11](https://www.example.test/ma11/) | AMD Ryzen 7 PRO 8700GE (8 cores / 16 threads) |  | 83.00 |\n" +
	"| MB22 | Intel Core Ultra 7 265 (20 cores) | `none` | 91.00 |\n" +
	"\n| Second | Table |\n|---|---|\n| ignored | too |\n"

func TestParseMarkdownTable(t *testing.T) {
	table, err := markdowntable.Parse([]byte(sampleMarkdown))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	wantHeader := []string{"Server", "CPU", "GPU", "EUR/month"}
	wantRows := [][]string{
		{"MA11", "AMD Ryzen 7 PRO 8700GE (8 cores / 16 threads)", "", "83.00"},
		{"MB22", "Intel Core Ultra 7 265 (20 cores)", "none", "91.00"},
	}
	if !reflect.DeepEqual(table.Header, wantHeader) {
		t.Errorf("Header = %q, want %q", table.Header, wantHeader)
	}
	if !reflect.DeepEqual(table.Rows, wantRows) {
		t.Errorf("Rows = %q, want %q", table.Rows, wantRows)
	}
	if got, err := table.Columns("EUR/month", "Server"); err != nil || !reflect.DeepEqual(got, []int{3, 0}) {
		t.Errorf("Columns(EUR/month, Server) = %v, %v; want [3 0]", got, err)
	}
	// The error names the missing column and leaves the header out, since a provider can write a header of any length.
	const missing = `no column "Locations" in the table's header`
	if _, err := table.Columns("Server", "Locations"); err == nil || err.Error() != missing {
		t.Errorf("Columns(Server, Locations) = %v, want %q", err, missing)
	}
}

func TestParseMarkdownWithoutTable(t *testing.T) {
	if _, err := markdowntable.Parse([]byte("# Only a heading\n\nAnd text.\n")); !errors.Is(err, markdowntable.ErrNoTable) {
		t.Fatalf("error = %v, want ErrNoTable", err)
	}
}

func TestParseMarkdownRowWidth(t *testing.T) {
	source := "| A | B | C |\n|---|---|---|\n| 1 | 2 |\n| 1 | 2 | 3 | 4 |\n"
	table, err := markdowntable.Parse([]byte(source))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := [][]string{{"1", "2", ""}, {"1", "2", "3"}}
	if !reflect.DeepEqual(table.Rows, want) {
		t.Errorf("Rows = %q, want %q", table.Rows, want)
	}
}
