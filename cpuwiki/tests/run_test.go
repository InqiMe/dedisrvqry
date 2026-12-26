package tests

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"
)

// The small table that these tests give the builder: smallTable, the rows that a test expects, and lastRow.
const (
	smallTable = "# A comment that stays.\n" +
		"key,vendor,family,model,year,cores_per_socket,threads_per_socket,source_page,revision\n" +
		"epyc-7313,amd,Epyc,Epyc 7313,2021,16,32,Epyc,1\n"
	lastRow = "xeon-w-2245,intel,Xeon W,Xeon W-2245,2019,8,16,List of Intel Xeon processors (Cascade Lake–based),1\n"

	noProblems = "# Another comment that stays.\nsubject,problem,since\n"
)

const (
	threadrippers   = "Template:AMD Ryzen Threadripper 7000 series"
	haswell         = "List of Intel Xeon processors (Haswell-based)"
	skylake         = "List of Intel Xeon processors (Skylake-based)"
	cascadeLake     = "List of Intel Xeon processors (Cascade Lake–based)"
	threadripperRow = "threadripper-7960x,amd,Ryzen Threadripper,Ryzen Threadripper 7960X,2023,24,48," + threadrippers + ",1001\n"
	cascadeLakeRow  = "xeon-w-2235,intel,Xeon W,Xeon W-2235,2019,6,12," + cascadeLake + ",1001\n"
)

// cascadeLakePage has cascadeLakeRow and lastRow. It stands beside another page for the prefix "xeon-w-".
var cascadeLakePage = madeUpPage{
	rows: map[string][][]string{"Xeon W-22xx (uniprocessor)": {
		{"Xeon W-2235", "6 (12)", "2019"},
		{"Xeon W-2245", "8 (16)", "2019"},
	}}}

// threadripperPage has the row of the Threadripper 7960X with the given date.
func threadripperPage(age time.Duration, date string) madeUpPage {
	return madeUpPage{age: age, rows: map[string][][]string{"": {{"Ryzen Threadripper", "7960X", "24 (48)", date}}}}
}

// directoryWith writes the builder's two files into a new directory.
func directoryWith(t *testing.T, table, problems string) string {
	t.Helper()
	directory := t.TempDir()
	for name, content := range map[string]string{"cpus.csv": table, "problems.csv": problems} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// run runs the builder on the directory, and adds its log to that of w. The pauses between its requests take no real
// time.
func run(t *testing.T, directory string, w *web, now time.Time) (err error) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		logger := slog.New(slog.NewTextHandler(io.MultiWriter(t.Output(), &w.log), nil))
		err = builder.Run(t.Context(), directory, w, now, logger)
	})
	return err
}

// checkFile compares a file of the directory with what it should hold.
func checkFile(t *testing.T, directory, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(directory, name))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s holds\n%s\nwant\n%s", name, got, want)
	}
}

func TestRun(t *testing.T) {
	cases := []struct {
		name string
		// known are the lines in the list of problems before the run.
		known   string
		offered []string
		// inLineUp is a further processor in Hetzner's regular line-up, with its counts.
		inLineUp string
		pages    map[string]madeUpPage

		wantAsked    []string
		wantRows     string
		wantProblems string
		wantNew      bool
		wantLog      string
	}{
		{name: "a page that was edited two days ago",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(2*day, "2023")},
			wantAsked: []string{threadrippers}, wantLog: "edited 48h0m0s ago"},
		{name: "the same page two days later",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			wantAsked: []string{threadrippers}, wantRows: threadripperRow},
		{name: "a known problem whose page was edited two days ago",
			known:     "threadripper-7960x,no row,2026-12-01\n",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(2*day, "2023")},
			wantAsked: []string{threadrippers}, wantProblems: "threadripper-7960x,no row,2026-12-01\n"},
		{name: "a known problem whose page can't be read",
			known:        "threadripper-7960x,no row,2026-12-01\n",
			offered:      []string{"AMD Ryzen Threadripper 7960X"},
			pages:        map[string]madeUpPage{threadrippers: {changed: true}},
			wantAsked:    []string{threadrippers},
			wantProblems: "threadripper-7960x,no row,2026-12-01\n" + threadrippers + ",page changed,2026-12-26\n",
			wantNew:      true},
		{name: "a known problem whose row is there now",
			known:     "threadripper-7960x,no row,2026-12-01\nryzen-pro-3600,no row,2026-12-10\n",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			wantAsked: []string{threadrippers}, wantRows: threadripperRow,
			wantProblems: "ryzen-pro-3600,no row,2026-12-10\n", wantLog: "Model:Ryzen Threadripper 7960X"},
		{name: "a known problem that becomes another one",
			known:     "threadripper-7960x,no row,2026-12-01\n",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2027")},
			wantAsked: []string{threadrippers}, wantProblems: "threadripper-7960x,row not complete,2026-12-26\n",
			wantNew: true, wantLog: "names the year 2027"},
		{name: "known problems that are solved without a request to Wikipedia",
			known: "AMD EPYC 7313,no family rule,2026-12-01\nepyc-7313,row not complete,2026-12-01\n"},
		{name: "a known page that fits again",
			known:     threadrippers + ",page changed,2026-12-01\n",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			wantAsked: []string{threadrippers}, wantRows: threadripperRow},
		{name: "one page that has changed and one that fits",
			offered:   []string{"Intel Xeon W-2145", "Intel Xeon W-2235"},
			pages:     map[string]madeUpPage{skylake: {changed: true}, cascadeLake: cascadeLakePage},
			wantAsked: []string{skylake, cascadeLake}, wantRows: cascadeLakeRow,
			wantProblems: skylake + ",page changed,2026-12-26\n", wantNew: true},
		{name: "one page that is missing and one that fits",
			offered:   []string{"Intel Xeon W-2145", "Intel Xeon W-2235"},
			pages:     map[string]madeUpPage{skylake: {status: http.StatusNotFound}, cascadeLake: cascadeLakePage},
			wantAsked: []string{skylake, cascadeLake}, wantRows: cascadeLakeRow,
			wantProblems: skylake + ",page changed,2026-12-26\n", wantNew: true},
		{name: "one page that has moved and one that fits",
			offered:   []string{"Intel Xeon W-2145", "Intel Xeon W-2235"},
			pages:     map[string]madeUpPage{skylake: {status: http.StatusTemporaryRedirect}, cascadeLake: cascadeLakePage},
			wantAsked: []string{skylake, cascadeLake}, wantRows: cascadeLakeRow,
			wantProblems: skylake + ",page changed,2026-12-26\n", wantNew: true},
		{name: "Wikipedia refuses the second of three pages",
			offered: []string{"Intel Xeon E3-1270 v3"},
			pages: map[string]madeUpPage{
				haswell: {rows: map[string][][]string{"Xeon E3-12xx v3 (uniprocessor)": {{"Xeon E3-1270 v3", "4 (8)", "2013"}}}},
				skylake: {status: http.StatusForbidden}},
			wantAsked: []string{haswell, skylake}, wantProblems: "Wikipedia,not answered,2026-12-26\n"},
		{name: "a name without a family rule, and a key that no page can have a row for",
			offered:      []string{"Intel Xeon E7-8890 v4", "Intel Pentium G4560", "Intel Pentium G4560"},
			wantProblems: "Intel Pentium G4560,no family rule,2026-12-26\nxeon-e7-8890v4,no row,2026-12-26\n",
			wantNew:      true},
		{name: "a processor whose cores are others in Hetzner's line-up",
			offered:   []string{"AMD Ryzen Threadripper 7960X"},
			inLineUp:  "AMD Ryzen Threadripper 7960X (32 cores / 64 threads)",
			pages:     map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			wantAsked: []string{threadrippers}, wantProblems: "threadripper-7960x,row not complete,2026-12-26\n",
			wantNew: true, wantLog: "Hetzner states 32 and 64"},
		{name: "a page that no longer gives a row of the table",
			offered: []string{"Intel Xeon W-2235"},
			pages: map[string]madeUpPage{cascadeLake: {rows: map[string][][]string{"Xeon W-22xx (uniprocessor)": {
				{"Xeon W-2235", "6 (12)", "2019"}, {"Xeon W-2245", "10 (20)", "2019"}}}}},
			wantAsked: []string{skylake, cascadeLake}, wantProblems: cascadeLake + ",page changed,2026-12-26\n",
			wantNew: true, wantLog: "the row xeon-w-2245"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := directoryWith(t, smallTable+lastRow, noProblems+c.known)
			w := &web{t: t, names: c.offered, inLineUp: c.inLineUp, page: func(title string) (int, []byte) {
				return c.pages[title].answer(t, title)
			}}
			err := run(t, directory, w, today)
			if c.wantNew != errors.Is(err, builder.ErrNewProblem) || !c.wantNew && err != nil {
				t.Errorf("Run gave %v, want a new problem: %v", err, c.wantNew)
			}
			if w.hetznerRequests != 2 || !slices.Equal(w.asked, c.wantAsked) {
				t.Errorf("%d requests to Hetzner, and Wikipedia was asked for %q, want 2 and %q",
					w.hetznerRequests, w.asked, c.wantAsked)
			}
			checkFile(t, directory, "cpus.csv", smallTable+c.wantRows+lastRow)
			checkFile(t, directory, "problems.csv", noProblems+c.wantProblems)
			// The files don't hold the reasons, so a person finds them in the log or nowhere.
			if !strings.Contains(w.log.String(), c.wantLog) {
				t.Errorf("the log doesn't contain %q:\n%s", c.wantLog, w.log.String())
			}
		})
	}
}

// A problem is reported once, so a second run that meets it again has to end without an error.
func TestRunMeetsAProblemTwice(t *testing.T) {
	directory := directoryWith(t, smallTable+lastRow, noProblems)
	const line = "Intel Pentium G4560,no family rule,2026-12-26\n"
	w := &web{t: t, names: []string{"Intel Pentium G4560"}}
	if err := run(t, directory, w, today); !errors.Is(err, builder.ErrNewProblem) {
		t.Errorf("the first run gave %v, want %v", err, builder.ErrNewProblem)
	}
	checkFile(t, directory, "problems.csv", noProblems+line)
	if err := run(t, directory, w, today.Add(7*day)); err != nil {
		t.Errorf("the second run gave %v, want no error", err)
	}
	checkFile(t, directory, "problems.csv", noProblems+line)
}

// One refusal is no news, and a lasting one is news once. A line-up in which every price is unreadable counts as none.
func TestRunWithoutAnAnswer(t *testing.T) {
	for _, subject := range []string{"hetzner-auction", "hetzner-dedicated", "Wikipedia"} {
		t.Run(subject, func(t *testing.T) {
			directory := directoryWith(t, smallTable+lastRow, noProblems)
			pageStatus := 0
			w := &web{t: t, names: []string{"AMD Ryzen Threadripper 7960X"}, page: func(title string) (int, []byte) {
				page := threadripperPage(4*day, "2023")
				page.status = pageStatus
				return page.answer(t, title)
			}}
			for week, want := range []struct {
				status int
				err    error
				line   string
			}{
				{http.StatusForbidden, nil, subject + ",not answered,2026-12-26\n"},
				{http.StatusForbidden, builder.ErrNewProblem, subject + ",still not answered,2026-12-26\n"},
				{http.StatusForbidden, nil, subject + ",still not answered,2026-12-26\n"},
				{0, nil, ""},
			} {
				switch subject {
				case "hetzner-auction":
					w.auctionStatus = want.status
				case "hetzner-dedicated":
					w.withoutPrices = want.status != 0
				case "Wikipedia":
					pageStatus = want.status
				}
				if err := run(t, directory, w, today.Add(time.Duration(week)*7*day)); !errors.Is(err, want.err) {
					t.Errorf("run %d gave %v, want %v", week+1, err, want.err)
				}
				checkFile(t, directory, "problems.csv", noProblems+want.line)
				// Without the line-up, the auction's processors still get their rows.
				rows := ""
				if want.status == 0 || subject == "hetzner-dedicated" {
					rows = threadripperRow
				}
				checkFile(t, directory, "cpus.csv", smallTable+rows+lastRow)
			}
		})
	}
}

// A run that can't add its rows safely leaves both files as they are.
func TestRunRefusesTable(t *testing.T) {
	cases := []struct {
		name, table string
		wantAsked   int
	}{
		{"a row that Read leaves out", smallTable + "xeon-w-2245,intel,Xeon W,Xeon W-2245,1994,8,16,Cascade Lake,1\n", 0},
		// The new row would go on in the last line.
		{"no line break at the end", smallTable[:len(smallTable)-1], 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			const known = "ryzen-pro-3600,no row,2026-12-10\n"
			directory := directoryWith(t, c.table, noProblems+known)
			w := &web{t: t, names: []string{"AMD Ryzen Threadripper 7960X"}, page: func(title string) (int, []byte) {
				return threadripperPage(4*day, "2023").answer(t, title)
			}}
			if err := run(t, directory, w, today); err == nil || errors.Is(err, builder.ErrNewProblem) {
				t.Errorf("Run gave %v, want an error about the table", err)
			}
			if len(w.asked) != c.wantAsked {
				t.Errorf("Wikipedia was asked for %q, want %d pages", w.asked, c.wantAsked)
			}
			checkFile(t, directory, "cpus.csv", c.table)
			checkFile(t, directory, "problems.csv", noProblems+known)
		})
	}
}
