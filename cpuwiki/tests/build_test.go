package tests

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"
	"github.com/InqiMe/dedisrvqry/internal/offer"

	"github.com/InqiMe/wikitables"
)

const (
	title    = "List of made-up processors"
	revision = 1001
)

// today is the time of every run in these tests that doesn't say another one.
var today = time.Date(2026, time.December, 26, 4, 23, 0, 0, time.UTC)

const day = 24 * time.Hour

// madePage returns a page with one table in one section.
func madePage(title string, headings, header []string, rows ...wikitables.Row) *wikitables.Page {
	table := wikitables.Table{Section: 1, Rows: rows}
	for _, name := range header {
		table.Columns = append(table.Columns, wikitables.Column{Header: []string{name}})
	}
	return &wikitables.Page{
		Title:    title,
		Revision: revision,
		Modified: today.Add(-30 * day),
		Sections: []wikitables.Section{{}, {Headings: headings}},
		Tables:   []wikitables.Table{table},
	}
}

// plainPage returns a page with the columns that plainTable reads.
func plainPage(rows ...wikitables.Row) *wikitables.Page {
	return madePage(title, []string{"Processors"}, []string{"Model", "Cores", "Date"}, rows...)
}

// hybridPage returns a page with the columns that hybridTable reads.
func hybridPage(rows ...wikitables.Row) *wikitables.Page {
	return madePage(title, []string{"Processors"}, []string{"Model", "Cores", "Cores", "Date"}, rows...)
}

func row(cells ...string) wikitables.Row {
	var made wikitables.Row
	for _, text := range cells {
		made.Cells = append(made.Cells, wikitables.Cell{Text: text})
	}
	return made
}

func column(name string) builder.Column {
	return builder.Column{Header: []string{name}}
}

// asWritten names the model with the first cell as it stands.
func asWritten(_ string, cells []string) (string, []string) {
	return "Family", []string{cells[0]}
}

// afterGroup puts the group label, without its part in parentheses, in front of the cell.
func afterGroup(group string, cells []string) (string, []string) {
	start, _, _ := strings.Cut(group, " (")
	return "Family", []string{start + " " + cells[0]}
}

// cellAsFamily takes the family from the cell, and always names the same model.
func cellAsFamily(_ string, cells []string) (string, []string) {
	return cells[0], []string{"Core i7-6700"}
}

// bothSockets reads Epyc's "7402(P)" as two models.
func bothSockets(_ string, cells []string) (string, []string) {
	model := "EPYC " + strings.TrimSuffix(cells[0], "(P)")
	return "Family", []string{model, model + "P"}
}

func plainTable() builder.Table {
	date := column("Date")
	return builder.Table{
		Headings: []string{"Processors"},
		Model:    []builder.Column{column("Model")},
		Name:     asWritten,
		Cores:    []builder.Column{column("Cores")},
		Date:     &date,
	}
}

// hybridTable reads the P-cores from the first column "Cores" and the E-cores from the second.
func hybridTable() builder.Table {
	table := plainTable()
	table.Cores = append(table.Cores, builder.Column{Header: []string{"Cores"}, Occurrence: 1})
	return table
}

func namedBy(name func(string, []string) (string, []string)) builder.Table {
	table := plainTable()
	table.Name = name
	return table
}

func undatedTable() builder.Table {
	table := plainTable()
	table.Date = nil
	return table
}

// answered returns the page as Wikipedia's answer for a mapping with the given table, which can answer every key.
func answered(page *wikitables.Page, table builder.Table) builder.Answer {
	return builder.Answer{Page: page, Mapping: builder.Page{
		Title: page.Title, Vendor: "intel", Prefixes: []string{""}, FirstYear: 2015, Tables: []builder.Table{table}}}
}

// wanting asks for the keys without any counts of Hetzner's.
func wanting(keys ...string) map[string][]offer.CPU {
	wanted := map[string][]offer.CPU{}
	for _, key := range keys {
		wanted[key] = nil
	}
	return wanted
}

func entry(key, model string, cores, threads, year int) cpuwiki.Entry {
	return cpuwiki.Entry{Key: key, Vendor: "intel", Family: "Family", Model: model, Year: year,
		CoresPerSocket: cores, ThreadsPerSocket: threads, SourcePage: title, Revision: revision}
}

func TestBuild(t *testing.T) {
	skylake := row("Core i7-6700", "4 (8)", "September 2015")
	skylakeEntry := entry("core-i7-6700", "Core i7-6700", 4, 8, 2015)
	grouped := row("5412U", "24 (48)", "2023")
	grouped.Group = "Xeon Gold (5400 and 6400)"
	otherPage := plainPage(skylake)
	otherPage.Title, otherPage.Revision = "Another page", 2002

	cases := []struct {
		name    string
		answers []builder.Answer
		keys    []string
		want    []cpuwiki.Entry
	}{
		{name: "cores and threads in one cell",
			answers: []builder.Answer{answered(plainPage(skylake), plainTable())}, keys: []string{"core-i7-6700"},
			want: []cpuwiki.Entry{skylakeEntry}},
		{name: "P-cores and E-cores are added up",
			answers: []builder.Answer{answered(hybridPage(row("Core i7-13700", "8 (16)", "8 (8)", "2023")), hybridTable())},
			keys:    []string{"core-i7-13700"},
			want:    []cpuwiki.Entry{entry("core-i7-13700", "Core i7-13700", 16, 24, 2023)}},
		{name: "a part without E-cores",
			answers: []builder.Answer{answered(hybridPage(row("Core i5-12500", "6 (12)", "—", "2022")), hybridTable())},
			keys:    []string{"core-i5-12500"},
			want:    []cpuwiki.Entry{entry("core-i5-12500", "Core i5-12500", 6, 12, 2022)}},
		{name: "the first of two dates",
			answers: []builder.Answer{answered(
				plainPage(row("Core i7-6700", "4 (8)", "Apr 20, 2022\nJun 25, 2026 (10th ann. ed.)")), plainTable())},
			keys: []string{"core-i7-6700"},
			want: []cpuwiki.Entry{entry("core-i7-6700", "Core i7-6700", 4, 8, 2022)}},
		{name: "a release in this year",
			answers: []builder.Answer{answered(plainPage(row("Core i7-6700", "4 (8)", "January 2026")), plainTable())},
			keys:    []string{"core-i7-6700"},
			want:    []cpuwiki.Entry{entry("core-i7-6700", "Core i7-6700", 4, 8, 2026)}},
		{name: "two models in one cell",
			answers: []builder.Answer{answered(plainPage(row("7402(P)", "24 (48)", "2019")), namedBy(bothSockets))},
			keys:    []string{"epyc-7402", "epyc-7402p"},
			want: []cpuwiki.Entry{
				entry("epyc-7402", "EPYC 7402", 24, 48, 2019),
				entry("epyc-7402p", "EPYC 7402P", 24, 48, 2019),
			}},
		{name: "the group label reaches Name",
			answers: []builder.Answer{answered(plainPage(grouped), namedBy(afterGroup))}, keys: []string{"xeon-gold-5412u"},
			want: []cpuwiki.Entry{entry("xeon-gold-5412u", "Xeon Gold 5412U", 24, 48, 2023)}},
		{name: "a model that is not asked for",
			answers: []builder.Answer{answered(plainPage(skylake, row("Core i7-7700", "4 (8)", "2017")), plainTable())},
			keys:    []string{"core-i7-6700"},
			want:    []cpuwiki.Entry{skylakeEntry}},
		{name: "odd cells in a row that is not asked for",
			answers: []builder.Answer{answered(plainPage(skylake, row("Core i7-7700", "four", "soon")), plainTable())},
			keys:    []string{"core-i7-6700"},
			want:    []cpuwiki.Entry{skylakeEntry}},
		{name: "the same facts twice",
			answers: []builder.Answer{answered(plainPage(skylake, skylake), plainTable())}, keys: []string{"core-i7-6700"},
			want: []cpuwiki.Entry{skylakeEntry}},
		{name: "the same facts on two pages",
			answers: []builder.Answer{answered(plainPage(skylake), plainTable()), answered(otherPage, plainTable())},
			keys:    []string{"core-i7-6700"},
			want:    []cpuwiki.Entry{skylakeEntry}},
		{name: "the entries are sorted by key",
			answers: []builder.Answer{answered(
				plainPage(row("Core i7-7700", "4 (8)", "2017"), row("Core i5-12500", "6 (12)", "2022"), skylake), plainTable())},
			keys: []string{"core-i7-7700", "core-i7-6700", "core-i5-12500"},
			want: []cpuwiki.Entry{
				entry("core-i5-12500", "Core i5-12500", 6, 12, 2022),
				skylakeEntry,
				entry("core-i7-7700", "Core i7-7700", 4, 8, 2017),
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := builder.Build(c.answers, wanting(c.keys...), nil, today)
			if !slices.Equal(got.Rows, c.want) {
				t.Errorf("rows =\n%+v\nwant\n%+v", got.Rows, c.want)
			}
			if len(got.Problems) > 0 || len(got.Waiting) > 0 {
				t.Errorf("problems %v and waiting %v, want none", got.Problems, got.Waiting)
			}
		})
	}
}

// A page that was edited lately only holds up the keys that no other page has a row for. The reason is all that a person
// learns about such a key, so it has to name the page's age.
func TestBuildWaits(t *testing.T) {
	young := plainPage(row("Core i7-6700", "4 (8)", "2015"), row("Core i7-7700", "4 (8)", "2017"))
	young.Title, young.Modified = "Another page", today.Add(-71*time.Hour)
	answers := []builder.Answer{
		answered(young, plainTable()),
		answered(plainPage(row("Core i7-6700", "4 (8)", "2015")), plainTable()),
	}
	got := builder.Build(answers, wanting("core-i7-6700", "core-i7-7700"), nil, today)
	if want := []cpuwiki.Entry{entry("core-i7-6700", "Core i7-6700", 4, 8, 2015)}; !slices.Equal(got.Rows, want) {
		t.Errorf("rows = %+v, want %+v", got.Rows, want)
	}
	if len(got.Problems) > 0 {
		t.Errorf("problems = %v, want none", got.Problems)
	}
	if len(got.Waiting) != 1 || got.Waiting[0].Error() != "core-i7-7700 waits: Another page was edited 71h0m0s ago" {
		t.Errorf("waiting = %v, want core-i7-7700 alone", got.Waiting)
	}
}

// Hetzner's line-up states the counts of a server, and the auction states none.
func TestBuildChecksStatedCounts(t *testing.T) {
	const name = "Intel Core i7-6700"
	auction := offer.CPU{Name: name}
	stated := func(name string, cores, threads int) offer.CPU {
		return offer.CPU{Name: name, Stated: &offer.CPUCounts{Cores: cores, Threads: threads}}
	}
	cases := []struct {
		name     string
		offered  []offer.CPU
		wantRows int
	}{
		{"the same counts", []offer.CPU{auction, stated(name, 4, 8)}, 1},
		{"the same cores, and no threads", []offer.CPU{stated(name, 4, 0)}, 1},
		{"the counts of two processors", []offer.CPU{stated("2x "+name, 8, 16)}, 1},
		{"other cores", []offer.CPU{auction, stated(name, 6, 8)}, 0},
		{"other threads", []offer.CPU{auction, stated(name, 4, 4)}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			answers := []builder.Answer{answered(plainPage(row("Core i7-6700", "4 (8)", "2015")), plainTable())}
			got := builder.Build(answers, map[string][]offer.CPU{"core-i7-6700": c.offered}, nil, today)
			if len(got.Rows) != c.wantRows || len(got.Problems) != 1-c.wantRows {
				t.Fatalf("rows = %v and problems = %v, want %d rows", got.Rows, got.Problems, c.wantRows)
			}
			if c.wantRows == 0 && got.Problems[0].Kind != builder.RowNotComplete {
				t.Errorf("the problem is %q, want %q", got.Problems[0].Kind, builder.RowNotComplete)
			}
		})
	}
}

// The table has a row for the i7-6700 already, and the i7-7700 is wanted. An edit of a template can change every row of a
// page without a new revision, and the old rows then show it.
func TestBuildComparesOldRows(t *testing.T) {
	old := entry("core-i7-6700", "Core i7-6700", 4, 8, 2015)
	old.Revision = 1000
	fromAnotherPage := entry("core-i7-6700", "Core i7-6700", 2, 2, 2016)
	fromAnotherPage.SourcePage = "Another page"
	same := row("Core i7-6700", "4 (8)", "2015")
	cases := []struct {
		name string
		old  cpuwiki.Entry
		rows []wikitables.Row // The page's rows for the i7-6700.
		fits bool
	}{
		{"the same row", old, []wikitables.Row{same}, true},
		{"a row without the threads that a person read in the text", old,
			[]wikitables.Row{row("Core i7-6700", "4", "2015")}, true},
		{"rows that differ, of which a person has chosen one", old,
			[]wikitables.Row{row("Core i7-6700", "4 (8)", "2016"), same, row("Core i7-6700", "4 (8)", "2017")}, true},
		{"an old row from another page", fromAnotherPage, []wikitables.Row{same}, true},
		{"other cores", old, []wikitables.Row{row("Core i7-6700", "8", "2015")}, false},
		{"other threads", old, []wikitables.Row{row("Core i7-6700", "4 (4)", "2015")}, false},
		{"another year", old, []wikitables.Row{row("Core i7-6700", "4 (8)", "2016")}, false},
		{"an unreadable cell", old, []wikitables.Row{row("Core i7-6700", "four", "2015")}, false},
		{"no row any more", old, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page := plainPage(append(c.rows, row("Core i7-7700", "4 (8)", "2017"))...)
			got := builder.Build([]builder.Answer{answered(page, plainTable())}, wanting("core-i7-7700"),
				[]cpuwiki.Entry{c.old}, today)
			if c.fits {
				want := []cpuwiki.Entry{entry("core-i7-7700", "Core i7-7700", 4, 8, 2017)}
				if !slices.Equal(got.Rows, want) || len(got.Problems) > 0 {
					t.Errorf("rows = %+v and problems = %v, want %+v and none", got.Rows, got.Problems, want)
				}
				return
			}
			if len(got.Rows) > 0 || len(got.Waiting) != 1 {
				t.Errorf("rows = %+v and waiting = %v, want none and the i7-7700", got.Rows, got.Waiting)
			}
			if len(got.Problems) != 1 || got.Problems[0].Subject != title || got.Problems[0].Kind != builder.PageChanged ||
				!strings.Contains(got.Problems[0].Reason.Error(), "core-i7-6700") {
				t.Errorf("problems = %v, want the page and its row core-i7-6700", got.Problems)
			}
		})
	}
}

// Each case holds exactly one problem, apart from the last one, which holds two. All problems are compared, so that no
// case passes through a second problem that it holds by accident.
func TestBuildProblems(t *testing.T) {
	skylake := row("Core i7-6700", "4 (8)", "September 2015")
	wanted := []string{"core-i7-6700"}

	twoTables := plainPage(skylake)
	twoTables.Tables = append(twoTables.Tables, twoTables.Tables[0])
	unreadable := plainPage(skylake)
	unreadable.Tables = append(unreadable.Tables, wikitables.Table{Section: 1,
		Err: &wikitables.TableError{Row: 3, Column: 4, Reason: "two cells cover this slot"}})
	templated := plainPage(skylake)
	templated.Tables[0].Templates = []string{"Template:Made-up processors"}
	templateTable := plainTable()
	templateTable.Template = "Template:Made-up processors"
	anotherTitle := answered(plainPage(skylake), plainTable())
	anotherTitle.Page.Title = "Another page"
	redirected := answered(plainPage(skylake), plainTable())
	redirected.Page, redirected.Err = nil, errors.New("it redirects")

	// The two cores columns stand under different headings and end in the same label.
	grouped := hybridPage(row("Core i7-6700", "8 (16)", "8 (8)", "2015"))
	grouped.Tables[0].Columns[1].Header = []string{"P-core", "Cores"}
	grouped.Tables[0].Columns[2].Header = []string{"E-core", "Cores"}
	pCoresOnly := plainTable()
	pCoresOnly.Cores = []builder.Column{{Header: []string{"P-core", "Cores"}}}
	pCoresTwice := plainTable()
	pCoresTwice.Cores = append(pCoresTwice.Cores, pCoresTwice.Cores[0])

	const pageChanged = title + ": page changed"
	const notComplete = "core-i7-6700: row not complete"
	cases := []struct {
		name   string
		answer builder.Answer
		keys   []string
		want   []string
		words  []string
	}{
		{name: "no page", answer: redirected, keys: wanted,
			want: []string{pageChanged}, words: []string{"it redirects"}},
		{name: "a page with another title", answer: anotherTitle, keys: wanted,
			want: []string{pageChanged}, words: []string{"Another page"}},
		{name: "no table with the columns",
			answer: answered(madePage(title, []string{"Processors"}, []string{"Model", "Cores"}, row("Core i7-6700", "4 (8)")),
				plainTable()),
			keys: wanted, want: []string{pageChanged}, words: []string{"Processors", "0 tables"}},
		{name: "two tables with the columns", answer: answered(twoTables, plainTable()), keys: wanted,
			want: []string{pageChanged}, words: []string{"2 tables"}},
		{name: "an unreadable table beside the wanted one", answer: answered(unreadable, plainTable()), keys: wanted,
			want: []string{pageChanged}, words: []string{"two cells cover this slot"}},
		{name: "a table that a template writes", answer: answered(templated, plainTable()), keys: wanted,
			want: []string{pageChanged}, words: []string{"Template:Made-up processors"}},
		{name: "a table that no template writes", answer: answered(plainPage(skylake), templateTable), keys: wanted,
			want: []string{pageChanged}, words: []string{"Template:Made-up processors"}},
		{name: "more cores columns than the mapping names",
			answer: answered(hybridPage(row("Core i7-6700", "8 (16)", "8 (8)", "2015")), plainTable()), keys: wanted,
			want: []string{pageChanged}, words: []string{"Processors", "has 2 columns", "names 1"}},
		{name: "a cores column under another heading", answer: answered(grouped, pCoresOnly), keys: wanted,
			want: []string{pageChanged}, words: []string{"Processors", "has 2 columns", `"Cores"`, "names 1"}},
		{name: "a cores column named twice",
			answer: answered(hybridPage(row("Core i7-6700", "8 (16)", "8 (8)", "2015")), pCoresTwice), keys: wanted,
			want: []string{pageChanged}, words: []string{"Processors", `"Cores"`, "twice"}},

		{name: "a date without a year",
			answer: answered(plainPage(row("Core i7-6700", "4 (8)", "soon")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"soon"`}},
		{name: "a year before the page's first processor",
			answer: answered(plainPage(row("Core i7-6700", "4 (8)", "2014")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"2014", "2015 to 2026"}},
		{name: "a year in the future",
			answer: answered(plainPage(row("Core i7-6700", "4 (8)", "January 2027")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"2027", "2015 to 2026"}},
		{name: "a table without dates", answer: answered(plainPage(skylake), undatedTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"date"}},
		{name: "a cores cell that is no count",
			answer: answered(plainPage(row("Core i7-6700", "8 cores", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"8 cores"`}},
		{name: "a count of no cores",
			answer: answered(plainPage(row("Core i7-6700", "0 (0)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"0 (0)"`}},
		{name: "threads in one of two cores cells",
			answer: answered(hybridPage(row("Core i7-6700", "8 (16)", "8", "2015")), hybridTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"8 (16)"`, `"8"`}},
		{name: "no cores in any cell",
			answer: answered(hybridPage(row("Core i7-6700", "—", "—", "2015")), hybridTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"—"}},
		{name: "a row without threads",
			answer: answered(plainPage(row("Core i7-6700", "4", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"threads"}},
		{name: "fewer threads than cores",
			answer: answered(plainPage(row("Core i7-6700", "16 (8)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"16 (8)"`}},
		{name: "two rows with different years",
			answer: answered(plainPage(skylake, row("Core i7-6700", "4 (8)", "2016")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"differ", "2015", "2016"}},
		{name: "a second row that isn't complete",
			answer: answered(plainPage(skylake, row("Core i7-6700", "4", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"threads"}},
		{name: "more cores than any processor has",
			answer: answered(plainPage(row("Core i7-6700", "9999 (9999)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"9999 cores"}},
		{name: "three threads a core",
			answer: answered(plainPage(row("Core i7-6700", "4 (12)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"4 (12)"`}},

		// Each of these names gives the wanted key, since Normalize drops what is too much in it.
		{name: "a clock speed in the model",
			answer: answered(plainPage(row("Core i7-6700 4915112345678 GHz", "4 (8)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"ghz"`}},
		{name: "the maker in the model",
			answer: answered(plainPage(row("Intel Core i7-6700", "4 (8)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{`"intel"`}},
		{name: "a sign in the model",
			answer: answered(plainPage(row("Core i7-6700™", "4 (8)", "2015")), plainTable()), keys: wanted,
			want: []string{notComplete}, words: []string{"letters, digits, spaces and hyphens"}},
		{name: "an endless model",
			answer: answered(plainPage(row("Core i7-6700"+strings.Repeat(" cpu", 100), "4 (8)", "2015")), plainTable()),
			keys:   wanted, want: []string{notComplete}, words: []string{"412 bytes"}},
		{name: "a family that a spreadsheet reads as a formula",
			answer: answered(plainPage(row("-9", "4 (8)", "2015")), namedBy(cellAsFamily)), keys: wanted,
			want: []string{notComplete}, words: []string{`"-9"`}},

		{name: "two keys without a row",
			answer: answered(plainPage(skylake), plainTable()), keys: []string{"core-i7-8700", "core-i7-7700"},
			want: []string{"core-i7-7700: no row", "core-i7-8700: no row"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := builder.Build([]builder.Answer{c.answer}, wanting(c.keys...), nil, today)
			if len(got.Rows) > 0 {
				t.Errorf("rows = %+v, want none", got.Rows)
			}
			var problems []string
			var reasons strings.Builder
			for _, problem := range got.Problems {
				problems = append(problems, problem.Subject+": "+string(problem.Kind))
				reasons.WriteString(problem.Reason.Error() + "\n")
			}
			if !slices.Equal(problems, c.want) {
				t.Errorf("problems = %q, want %q", problems, c.want)
			}
			for _, word := range c.words {
				if !strings.Contains(reasons.String(), word) {
					t.Errorf("the reasons don't contain %q:\n%s", word, reasons.String())
				}
			}
		})
	}
}
