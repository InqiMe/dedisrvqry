package builder

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/offer"

	"github.com/InqiMe/wikitables"
)

// Page says which tables of one Wikipedia page give rows for the table of processors.
type Page struct {
	// Title is the page's title as Wikipedia writes it, such as "Template:AMD Ryzen 5000 Series".
	Title string
	// Vendor is "intel" or "amd".
	Vendor string
	// Prefixes are the beginnings of the keys that the page can have a row for, such as "xeon-e5-". A page is only asked
	// for when a key with one of them lacks a row.
	Prefixes []string
	// FirstYear is the release year of the first processors in the page's tables. An earlier one in a row is a wrong edit.
	// It is 0 when no table gives a date.
	FirstYear int
	Tables    []Table
}

// CanAnswer reports whether the page can have a row for key.
func (p Page) CanAnswer(key string) bool {
	return slices.ContainsFunc(p.Prefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

// Table finds one table of a page and says what its columns hold.
type Table struct {
	// Headings is the end of the section headings above the table. A template's own page needs none.
	Headings []string
	// Template is the title of the template that writes the table, and empty when the page's own wikitext does.
	Template string
	// Model names the cells from which Name puts the model together.
	Model []Column
	// Name returns the marketing family and the full names of the models in a row, two for Epyc's "7402(P)".
	Name func(group string, cells []string) (family string, models []string)
	// Cores names the cell with the cores, or the P-core and the E-core cell of a hybrid part. Every column of the table
	// under a cores header has to be named: each column whose header ends in the same label as one of these, such as
	// "Cores (Threads)", must be among them, so that no part of a sum is left out. No column may be named twice, since it
	// would be counted twice.
	Cores []Column
	// Date names the cell with the release date. It is nil when the table has none.
	Date *Column
}

// Column names a column by the end of its column header and by its place, counted from 0, among the columns whose
// header ends that way. For a column of Table.Cores, the mapping has to name every column of the table that ends in the
// header's last label, also one under another heading.
type Column struct {
	Header     []string
	Occurrence int
}

// Answer is what Wikipedia gave for a mapped page.
type Answer struct {
	Mapping Page
	Page    *wikitables.Page
	// Err says why there is no page to read, such as a redirect. Page is nil then.
	Err error
}

// Kind says what is wrong with a subject, in the words that the list of problems uses.
type Kind string

const (
	NoFamilyRule     Kind = "no family rule"
	NoRow            Kind = "no row"
	RowNotComplete   Kind = "row not complete"
	PageChanged      Kind = "page changed"
	NotAnswered      Kind = "not answered"
	StillNotAnswered Kind = "still not answered"
)

// Problem is something that keeps a processor out of the table.
type Problem struct {
	// Subject is a processor's name or key, a page's title, the name of a list of servers, or "Wikipedia".
	Subject string
	Kind    Kind
	// Reason is for the log. The list of problems doesn't hold it.
	Reason error
}

// Report is what the builder found out.
type Report struct {
	// Rows are the new rows, sorted by key.
	Rows     []cpuwiki.Entry
	Problems []Problem
	// InOrder names each page that was read and fits its mapping, and each list of servers and Wikipedia if they
	// answered.
	InOrder []string
	// Waiting has a line for each key that lacks a row and has a page that couldn't be used this time. Nobody can say yet
	// whether such a key has a problem.
	Waiting []error
}

// settled is how old a page's revision has to be before its rows are used, so that the page's readers have the time to
// repair a wrong edit. A repair is a new revision, and it starts the time again. An edit of a template that the page
// uses makes no new revision of the page. That is why readPage compares the page with the rows it gave before.
const settled = 3 * 24 * time.Hour

// Build looks in the answers for a row for each wanted key, which comes with the processors that Hetzner offers under
// it. Every key ends in one of the report's three lists: with a row, with a problem, or waiting for a page. The old rows
// are those that the table has already.
func Build(answers []Answer, wanted map[string][]offer.CPU, old []cpuwiki.Entry, now time.Time) Report {
	var report Report
	found := map[string]foundRow{}
	var unusable []Answer // The answers whose rows can't be used this time, with the reason in Err.
	for _, answer := range answers {
		if answer.Err == nil {
			if age := now.Sub(answer.Page.Modified); age < settled {
				answer.Err = fmt.Errorf("%s was edited %s ago", answer.Mapping.Title, age.Round(time.Hour))
				unusable = append(unusable, answer)
				continue
			}
			var rows []foundRow
			if rows, answer.Err = readPage(answer, wanted, old, now.Year()); answer.Err == nil {
				report.InOrder = append(report.InOrder, answer.Mapping.Title)
				for _, row := range rows {
					if row.err == nil {
						row.err = checkNew(row.entry, wanted[row.entry.Key])
					}
					found[row.entry.Key] = row.beside(found[row.entry.Key])
				}
				continue
			}
		}
		report.Problems = append(report.Problems, Problem{answer.Mapping.Title, PageChanged, answer.Err})
		answer.Err = fmt.Errorf("%s has changed", answer.Mapping.Title)
		unusable = append(unusable, answer)
	}
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		row, isFound := found[key]
		missing := slices.IndexFunc(unusable, func(answer Answer) bool { return answer.Mapping.CanAnswer(key) })
		switch {
		case isFound && row.err == nil:
			report.Rows = append(report.Rows, row.entry)
		case missing >= 0:
			report.Waiting = append(report.Waiting, fmt.Errorf("%s waits: %w", key, unusable[missing].Err))
		case isFound:
			report.Problems = append(report.Problems, Problem{key, RowNotComplete, row.err})
		default:
			report.Problems = append(report.Problems, Problem{key, NoRow, errors.New("no mapped table has a row for it")})
		}
	}
	return report
}

// checkNew returns why the entry can't become a new row. It has to be complete, and to have the cores and threads that
// Hetzner states for the offered processors, if it states any.
func checkNew(e cpuwiki.Entry, offered []offer.CPU) error {
	switch {
	case e.ThreadsPerSocket == 0:
		return errors.New("its table doesn't give the threads")
	case e.Year == 0:
		return errors.New("its table has no release date")
	}
	for _, cpu := range offered {
		if cpu.Stated == nil {
			continue
		}
		// Hetzner counts all processors of the server.
		sockets := cpuwiki.Normalize(cpu.Name).Sockets
		cores, threads := e.CoresPerSocket*sockets, e.ThreadsPerSocket*sockets
		if cores != cpu.Stated.Cores || cpu.Stated.Threads != 0 && threads != cpu.Stated.Threads {
			return fmt.Errorf("it gives %d cores and %d threads for %q, and Hetzner states %d and %d (0 for none)",
				cores, threads, cpu.Name, cpu.Stated.Cores, cpu.Stated.Threads)
		}
	}
	return nil
}

// foundRow is a page's row for a key, or why that row can't be used. The entry has its key in either case. Its threads
// and its year are 0 when the page's table doesn't give them.
type foundRow struct {
	entry cpuwiki.Entry
	err   error
}

// beside returns what is known of a key after r, when other was known before. Other is the zero value for the key's
// first row. Two rows only stand for the key together when both are complete and say the same.
func (r foundRow) beside(other foundRow) foundRow {
	if other.entry.Key == "" || r.err != nil {
		return r
	}
	if other.err != nil {
		return other
	}
	// The same facts can stand on two pages.
	facts := r.entry
	facts.SourcePage, facts.Revision = other.entry.SourcePage, other.entry.Revision
	if facts != other.entry {
		other.err = fmt.Errorf("two rows differ: %+v and %+v", other.entry, r.entry)
	}
	return other
}

// confirms reports whether r says what the old row for the same key says. The page's text can have given the old row the
// threads or the year that its table lacks.
func (r foundRow) confirms(old cpuwiki.Entry) bool {
	facts := r.entry
	facts.Revision = old.Revision
	if facts.ThreadsPerSocket == 0 {
		facts.ThreadsPerSocket = old.ThreadsPerSocket
	}
	if facts.Year == 0 {
		facts.Year = old.Year
	}
	return r.err == nil && facts == old
}

// readPage returns the page's rows for the wanted keys. It returns an error with a line for each table that doesn't fit
// the mapping. It also returns an error when the page no longer gives an old row that names it as the table has it, since
// the page's new rows can't be trusted then either.
func readPage(answer Answer, wanted map[string][]offer.CPU, old []cpuwiki.Entry, thisYear int) ([]foundRow, error) {
	page := answer.Page
	if page.Title != answer.Mapping.Title {
		return nil, fmt.Errorf("the page %q came instead", page.Title)
	}
	confirmed := map[string]bool{} // By the keys of the old rows that name the page.
	for _, e := range old {
		if e.SourcePage == page.Title {
			confirmed[e.Key] = false
		}
	}
	var rows []foundRow
	var misfits []error
	for _, mapping := range answer.Mapping.Tables {
		table, columns, err := findTable(page, mapping)
		if err != nil {
			misfits = append(misfits, err)
			continue
		}
		for _, row := range table.Rows {
			texts := make([]string, len(columns))
			for i, column := range columns {
				texts[i] = row.Cells[column].Text
			}
			family, models := mapping.Name(row.Group, texts[:len(mapping.Model)])
			for _, model := range models {
				key := cpuwiki.Normalize(model).Key
				_, isWanted := wanted[key]
				_, isOld := confirmed[key]
				// The other cells of a row that nobody asks for are never read, so an odd one there stops nothing.
				if !isWanted && !isOld {
					continue
				}
				found := foundRow{entry: cpuwiki.Entry{Key: key, Vendor: answer.Mapping.Vendor, Family: family, Model: model,
					SourcePage: page.Title, Revision: page.Revision}}
				found.err = found.readFacts(mapping, texts, answer.Mapping.FirstYear, thisYear)
				if isWanted {
					rows = append(rows, found)
				}
				if isOld {
					// A person can have settled a key with two rows, so one of them is enough.
					confirmed[key] = confirmed[key] || slices.ContainsFunc(old, found.confirms)
				}
			}
		}
	}
	if len(misfits) > 0 {
		return nil, errors.Join(misfits...)
	}
	for _, key := range slices.Sorted(maps.Keys(confirmed)) {
		if !confirmed[key] {
			misfits = append(misfits, fmt.Errorf("the page doesn't give the row %s as the table has it", key))
		}
	}
	return rows, errors.Join(misfits...)
}

// readFacts checks the names in r's entry and reads the cores, the threads and the year into it. The texts stand in the
// order of the mapping's columns: the model's, then the cores', then the date.
func (r *foundRow) readFacts(mapping Table, texts []string, firstYear, thisYear int) error {
	for _, name := range []string{r.entry.Family, r.entry.Model} {
		if err := checkName(name); err != nil {
			return err
		}
	}
	var err error
	r.entry.CoresPerSocket, r.entry.ThreadsPerSocket, err = readCores(texts[len(mapping.Model):][:len(mapping.Cores)])
	if err == nil && mapping.Date != nil {
		r.entry.Year, err = readYear(texts[len(texts)-1], firstYear, thisYear)
	}
	return err
}

// nameText matches the characters of a processor's name. The letter at its start also keeps a spreadsheet from taking
// the name for a formula.
var nameText = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 -]*$`)

// checkName refuses a family or model that says more than a processor's name, since a page's readers can write anything
// into a cell. Normalize drops words such as a clock speed before it makes the key, so the key doesn't show them.
func checkName(name string) error {
	if len(name) > 60 {
		return fmt.Errorf("the name that begins with %.60q is %d bytes long", name, len(name))
	}
	if !nameText.MatchString(name) {
		return fmt.Errorf("the name %q holds something else than letters, digits, spaces and hyphens", name)
	}
	for _, word := range []string{"cpu", "processor", "ghz", "intel", "amd"} {
		if strings.Contains(strings.ToLower(name), word) {
			return fmt.Errorf("the name %q holds %q, which is no part of a model", name, word)
		}
	}
	return nil
}

// findTable returns the page's table that fits the mapping, and where in it the mapping's columns stand: the model's,
// then the cores', then the date.
func findTable(page *wikitables.Page, mapping Table) (*wikitables.Table, []int, error) {
	columns := slices.Concat(mapping.Model, mapping.Cores)
	if mapping.Date != nil {
		columns = append(columns, *mapping.Date)
	}
	var table *wikitables.Table
	var indexes []int
	matches := 0
	for _, candidate := range page.FindTables(mapping.Headings...) {
		// An unreadable table shows no columns, so it could be the wanted one. It is a problem even beside a table that
		// fits.
		if candidate.Err != nil {
			return nil, nil, fmt.Errorf("a table under %q is unreadable: %w", mapping.Headings, candidate.Err)
		}
		if found, ok := findColumns(candidate, columns); ok {
			table, indexes = candidate, found
			matches++
		}
	}
	if matches != 1 {
		return nil, nil, fmt.Errorf("%d tables under %q have the mapping's columns, want 1", matches, mapping.Headings)
	}
	var templates []string
	if mapping.Template != "" {
		templates = []string{mapping.Template}
	}
	if !slices.Equal(table.Templates, templates) {
		return nil, nil, fmt.Errorf("the table under %q is written by the templates %q, and the mapping names %q",
			mapping.Headings, table.Templates, templates)
	}
	// A column named twice would be added twice, and it would fill the place of another one in the count below.
	coreIndexes := indexes[len(mapping.Model):][:len(mapping.Cores)]
	for i, index := range coreIndexes {
		if slices.Contains(coreIndexes[:i], index) {
			return nil, nil, fmt.Errorf("the table under %q: the mapping names the cores column %q twice",
				mapping.Headings, mapping.Cores[i].Header)
		}
	}
	// A cores column that the mapping leaves out would be missing from the sum without a word, such as a hybrid part's
	// E-cores. The columns are counted by the last label of their header, so that one under another heading counts too.
	named := map[string]int{}
	for _, column := range mapping.Cores {
		named[column.Header[len(column.Header)-1]]++
	}
	for _, label := range slices.Sorted(maps.Keys(named)) {
		if found := len(table.FindColumns(label)); found != named[label] {
			return nil, nil, fmt.Errorf(
				"the table under %q has %d columns that end in %q, and the mapping names %d of them for the cores",
				mapping.Headings, found, label, named[label])
		}
	}
	return table, indexes, nil
}

// findColumns returns where each column stands in the table, and false when the table lacks one of them.
func findColumns(table *wikitables.Table, columns []Column) ([]int, bool) {
	indexes := make([]int, len(columns))
	for i, column := range columns {
		found := table.FindColumns(column.Header...)
		if column.Occurrence >= len(found) {
			return nil, false
		}
		indexes[i] = found[column.Occurrence]
	}
	return indexes, true
}

var (
	// coresCell matches "8 (16)" and "8". Its numbers are short enough that strconv.Atoi can't fail on them.
	coresCell = regexp.MustCompile(`^(\d{1,4})(?: \((\d{1,4})\))?$`)
	digits    = regexp.MustCompile(`\d+`)
)

// mostCores is more than any processor of the mapped makers has, whose largest had 288 cores in 2026. A larger number is
// a wrong edit.
const mostCores = 512

// readCores adds up the cores and threads of a row's cores cells. A cell reads "8 (16)", or "8" when the table doesn't
// give the threads, and "—" adds nothing. The threads are 0 when no cell gives them. The errors quote the beginning of a
// cell only, since a cell can be of any length.
func readCores(cells []string) (cores, threads int, err error) {
	given, withThreads := 0, 0
	for _, cell := range cells {
		if cell == "—" {
			continue
		}
		parts := coresCell.FindStringSubmatch(cell)
		if parts == nil {
			return 0, 0, fmt.Errorf("the cores cell %.60q is no count", cell)
		}
		given++
		cellCores, _ := strconv.Atoi(parts[1])
		cores += cellCores
		if parts[2] != "" {
			withThreads++
			cellThreads, _ := strconv.Atoi(parts[2])
			// Every core of Intel and AMD runs one or two threads.
			if cellThreads < cellCores || cellThreads > 2*cellCores {
				return 0, 0, fmt.Errorf("the cores cell %q doesn't give one or two threads a core", cell)
			}
			threads += cellThreads
		}
	}
	if cores == 0 || cores > mostCores {
		return 0, 0, fmt.Errorf("the cores cells %q give %d cores, want 1 to %d", cells, cores, mostCores)
	}
	if withThreads != 0 && withThreads != given {
		return 0, 0, fmt.Errorf("only some of the cores cells %q give threads", cells)
	}
	return cores, threads, nil
}

// readYear returns the year in the first line of a date cell, which is its first number from 1995 to 2099. It has to lie
// between firstYear and thisYear. A later line can give the date of a later edition.
func readYear(cell string, firstYear, thisYear int) (int, error) {
	line, _, _ := strings.Cut(cell, "\n")
	for _, number := range digits.FindAllString(line, -1) {
		year, err := strconv.Atoi(number)
		if err != nil || year < 1995 || year > 2099 {
			continue
		}
		if year < firstYear || year > thisYear {
			return 0, fmt.Errorf("the date cell %.60q names the year %d, want %d to %d", cell, year, firstYear, thisYear)
		}
		return year, nil
	}
	return 0, fmt.Errorf("the date cell %.60q has no year in its first line", cell)
}
