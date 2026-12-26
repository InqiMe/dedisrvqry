package tests

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki/internal/builder"
)

// The workflow commits the two files with the message that the builder writes, and that message is public. Hetzner's
// lists and Wikipedia's pages hold text that others write, so none of it may stand in the message as it came.
func TestRunWritesCommitMessage(t *testing.T) {
	const add = "Add threadripper-7960x to the table of processors\n\n"
	var manyNames, manyLines []string
	var manyRows [][]string
	for i := range 60 {
		name := fmt.Sprintf("Xeon W-%d", 2300+i)
		manyNames = append(manyNames, "Intel "+name)
		manyRows = append(manyRows, []string{name, "6 (12)", "2019"})
		if i < 50 {
			manyLines = append(manyLines,
				fmt.Sprintf("xeon-w-%d: 6 cores, 12 threads, 2019, cores and threads not confirmed by Hetzner\n", 2300+i))
		}
	}
	// The page still has to give the row that the table has from it.
	manyRows = append(manyRows, []string{"Xeon W-2245", "8 (16)", "2019"})

	cases := []struct {
		name     string
		offered  []string
		inLineUp string
		pages    map[string]madeUpPage
		wantNew  bool
		want     string
	}{
		{name: "a processor whose cores the line-up states",
			offered:  []string{"AMD Ryzen Threadripper 7960X"},
			inLineUp: "AMD Ryzen Threadripper 7960X (24 cores / 48 threads)",
			pages:    map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			want:     add + "threadripper-7960x: 24 cores, 48 threads, 2023\n"},
		{name: "a processor in the auction alone",
			offered: []string{"AMD Ryzen Threadripper 7960X"},
			pages:   map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			want:    add + "threadripper-7960x: 24 cores, 48 threads, 2023, cores and threads not confirmed by Hetzner\n"},
		{name: "a line-up that no longer states the cores as it did",
			inLineUp: "AMD Ryzen Threadripper 7960X (24-core)",
			pages:    map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			want:     add + "threadripper-7960x: 24 cores, 48 threads, 2023, cores and threads not confirmed by Hetzner\n"},
		{name: "a line-up that states the cores alone",
			inLineUp: "AMD Ryzen Threadripper 7960X (24 cores)",
			pages:    map[string]madeUpPage{threadrippers: threadripperPage(4*day, "2023")},
			want:     add + "threadripper-7960x: 24 cores, 48 threads, 2023, threads not confirmed by Hetzner\n"},
		{name: "a problem and no new row",
			offered: []string{"Intel Pentium G4560"},
			wantNew: true,
			want:    "Update the list of problems with processors\n"},
		{name: "text that a stranger wrote",
			offered: []string{
				"AMD Ryzen Threadripper 7960X CPU @ 4.2GHz",
				"AMD Ryzen Threadripper 7970X",
				"`touch a` $(touch b)\n\nCloses #1, @octocat",
			},
			pages: map[string]madeUpPage{threadrippers: {rows: map[string][][]string{"": {
				{"Ryzen Threadripper", "7960X", "24 (48)", "2023 $(touch c)"},
				{"Ryzen Threadripper", "7970X @4 GHz", "32 (64)", "2023"},
			}}}},
			wantNew: true,
			want:    add + "threadripper-7960x: 24 cores, 48 threads, 2023, cores and threads not confirmed by Hetzner\n"},
		{name: "more rows than a message lists",
			offered: manyNames,
			pages:   map[string]madeUpPage{cascadeLake: {rows: map[string][][]string{"Xeon W-22xx (uniprocessor)": manyRows}}},
			want: "Add 60 rows to the table of processors\n\n" + strings.Join(manyLines, "") +
				"and 10 more in cpus.csv\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory := directoryWith(t, smallTable+lastRow, noProblems)
			w := &web{t: t, names: c.offered, inLineUp: c.inLineUp, page: func(title string) (int, []byte) {
				return c.pages[title].answer(t, title)
			}}
			err := run(t, directory, w, today)
			if c.wantNew != errors.Is(err, builder.ErrNewProblem) || !c.wantNew && err != nil {
				t.Errorf("Run gave %v, want a new problem: %v", err, c.wantNew)
			}
			checkFile(t, directory, "commit-message.txt", c.want)
		})
	}
}
