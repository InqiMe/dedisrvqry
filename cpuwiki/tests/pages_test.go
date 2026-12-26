package tests

import (
	"slices"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"

	"github.com/InqiMe/wikitables"
)

// mappingOf returns the real mapping of the page with the title.
func mappingOf(t *testing.T, title string) builder.Page {
	t.Helper()
	i := slices.IndexFunc(builder.Pages, func(page builder.Page) bool { return page.Title == title })
	if i < 0 {
		t.Fatalf("no mapping has the title %q", title)
	}
	return builder.Pages[i]
}

// Each case applies one of the real mappings to a made-up page that writes its models as the mapping's page does. The
// page takes its headings and columns from the mapping itself, so only TestSavedPages shows a wrong one.
func TestPages(t *testing.T) {
	cases := []struct {
		title string
		// heading is empty for a template's own page, which needs none.
		heading string
		group   string
		// model and cores are the texts of the row's cells.
		model, cores []string

		vendor, family string
		keys, models   []string
		// wantCores is 0 when the page's table has no column for the threads or the date, so that the row can't be complete.
		wantCores, wantThreads int
	}{
		{title: "List of Intel Core desktop processors", heading: "Skylake-S",
			model: []string{"Core i7", "6700"}, cores: []string{"4 (8)"},
			vendor: "intel", family: "Core i7", keys: []string{"core-i7-6700"}, models: []string{"Core i7-6700"},
			wantCores: 4, wantThreads: 8},
		{title: "List of Intel Core desktop processors", heading: "Arrow Lake-S",
			model: []string{"Core Ultra 7", "265"}, cores: []string{"8 (8)", "12 (12)"},
			vendor: "intel", family: "Core Ultra 7", keys: []string{"core-ultra-265"}, models: []string{"Core Ultra 7 265"},
			wantCores: 20, wantThreads: 20},
		{title: "List of Intel Core desktop processors", heading: "Coffee Lake-S",
			model: []string{"Xeon E", "2176G"}, cores: []string{"6 (12)"},
			vendor: "intel", family: "Xeon E", keys: []string{"xeon-e-2176g"}, models: []string{"Xeon E-2176G"},
			wantCores: 6, wantThreads: 12},
		{title: "List of Intel Xeon processors (Broadwell-based)", heading: "Xeon E5-26xx v4 (dual-processor)",
			model: []string{"Xeon E5-2680 v4"}, cores: []string{"14"}, keys: []string{"xeon-e5-2680v4"}},
		{title: "List of Intel Xeon processors (Ice Lake-based)", heading: "Xeon Gold (dual processor)",
			model: []string{"Xeon Gold 6330"}, cores: []string{"28 (56)"},
			vendor: "intel", family: "Xeon Gold", keys: []string{"xeon-gold-6330"}, models: []string{"Xeon Gold 6330"},
			wantCores: 28, wantThreads: 56},
		{title: "Sapphire Rapids", heading: "Sapphire Rapids-SP (Scalable Performance)",
			group: "Xeon Gold (5400 and 6400)", model: []string{"5412U"}, cores: []string{"24 (48)"},
			keys: []string{"xeon-gold-5412u"}},
		{title: "Granite Rapids", heading: "Granite Rapids-SP",
			model: []string{"6741P"}, cores: []string{"48 (96)"}, keys: []string{"xeon-6741p"}},
		{title: "Template:AMD Ryzen 1000 series",
			model: []string{"Ryzen 7", "1700X PRO"}, cores: []string{"8 (16)"},
			vendor: "amd", family: "Ryzen 7", keys: []string{"ryzen-pro-1700x"}, models: []string{"Ryzen 7 PRO 1700X"},
			wantCores: 8, wantThreads: 16},
		{title: "Template:AMD Ryzen 8000 desktop APUs",
			model: []string{"Ryzen 7", "PRO 8700GE"}, cores: []string{"8 (16)"},
			vendor: "amd", family: "Ryzen 7", keys: []string{"ryzen-pro-8700ge"}, models: []string{"Ryzen 7 PRO 8700GE"},
			wantCores: 8, wantThreads: 16},
		{title: "Template:AMD Ryzen Threadripper 7000 series",
			model: []string{"Ryzen\nThreadripper\nPRO", "7965WX"}, cores: []string{"24 (48)"},
			vendor: "amd", family: "Ryzen Threadripper PRO", keys: []string{"threadripper-pro-7965wx"},
			models: []string{"Ryzen Threadripper PRO 7965WX"}, wantCores: 24, wantThreads: 48},
		{title: "Template:AMD Epyc 7002 series",
			model: []string{"7402(P)"}, cores: []string{"24 (48)"},
			vendor: "amd", family: "Epyc", keys: []string{"epyc-7402", "epyc-7402p"},
			models: []string{"Epyc 7402", "Epyc 7402P"}, wantCores: 24, wantThreads: 48},
	}
	for _, c := range cases {
		t.Run(c.title+" "+c.heading, func(t *testing.T) {
			mapping := mappingOf(t, c.title)
			i := slices.IndexFunc(mapping.Tables, func(table builder.Table) bool {
				return strings.Join(table.Headings, " / ") == c.heading
			})
			if i < 0 {
				t.Fatalf("no table of the mapping stands under %q", c.heading)
			}
			table := mapping.Tables[i]

			columns, cells := slices.Concat(table.Model, table.Cores), slices.Concat(c.model, c.cores)
			if table.Date != nil {
				columns, cells = append(columns, *table.Date), append(cells, "April 2025")
			}
			made := madePage(c.title, table.Headings, nil)
			for _, column := range columns {
				made.Tables[0].Columns = append(made.Tables[0].Columns, wikitables.Column{Header: column.Header})
			}
			onlyRow := row(cells...)
			onlyRow.Group = c.group
			made.Tables[0].Rows = []wikitables.Row{onlyRow}
			mapping.Tables = []builder.Table{table}

			var want []cpuwiki.Entry
			var wantProblems []string
			for i, key := range c.keys {
				if c.wantCores == 0 {
					wantProblems = append(wantProblems, key+": row not complete")
					continue
				}
				want = append(want, cpuwiki.Entry{Key: key, Vendor: c.vendor, Family: c.family, Model: c.models[i],
					Year: 2025, CoresPerSocket: c.wantCores, ThreadsPerSocket: c.wantThreads,
					SourcePage: c.title, Revision: revision})
			}
			got := builder.Build([]builder.Answer{{Mapping: mapping, Page: made}}, wanting(c.keys...), nil, today)
			if !slices.Equal(got.Rows, want) {
				t.Errorf("rows =\n%+v\nwant\n%+v", got.Rows, want)
			}
			var problems []string
			for _, problem := range got.Problems {
				problems = append(problems, problem.Subject+": "+string(problem.Kind))
			}
			if !slices.Equal(problems, wantProblems) {
				t.Errorf("problems = %q, want %q", problems, wantProblems)
			}
		})
	}
}

// TestEveryRowHasItsPage takes every row of the table for one that is missing. If its page has a mapping, the builder has
// to ask for that page, since a prefix that is forgotten in a mapping shows up nowhere else. A person may add a row from
// a page without a mapping.
func TestEveryRowHasItsPage(t *testing.T) {
	table, err := cpuwiki.BuiltIn()
	if err != nil {
		t.Fatalf("BuiltIn: %v", err)
	}
	for _, page := range builder.Pages {
		for _, e := range table.Entries() {
			if e.SourcePage == page.Title && !page.CanAnswer(e.Key) {
				t.Errorf("the mapping of the page %q lacks the prefix of the key %s", page.Title, e.Key)
			}
		}
	}
}
