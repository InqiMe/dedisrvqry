package builder

import (
	"fmt"
	"strings"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/offer"
)

// mostListed is how many rows a commit's message lists. Hetzner rarely offers more than a few new processors in a week.
const mostListed = 50

// commitMessage returns the message for the commit of a run's files. It names each new row, so that the list of commits
// is enough to notice a wrong edit of Wikipedia, and says which rows have cores or threads that Hetzner didn't state.
//
// The commit is public, and GitHub acts on words such as "closes #1" in it. So the message holds no text as Hetzner or
// Wikipedia wrote it, only numbers, our own words and the rows' keys. The family rules build a key from a few lower-case
// letters, digits and hyphens.
func commitMessage(rows []cpuwiki.Entry, offered map[string][]offer.CPU) []byte {
	var b strings.Builder
	switch len(rows) {
	case 0:
		return []byte("Update the list of problems with processors\n")
	case 1:
		fmt.Fprintf(&b, "Add %s to the table of processors\n\n", rows[0].Key)
	default:
		fmt.Fprintf(&b, "Add %d rows to the table of processors\n\n", len(rows))
	}
	for _, row := range rows[:min(len(rows), mostListed)] {
		fmt.Fprintf(&b, "%s: %d cores, %d threads, %d", row.Key, row.CoresPerSocket, row.ThreadsPerSocket, row.Year)
		// A row that contradicts the stated counts never gets here. Hetzner states only the cores of some processors.
		statesCores, statesThreads := false, false
		for _, cpu := range offered[row.Key] {
			if cpu.Stated != nil {
				statesCores = true
				statesThreads = statesThreads || cpu.Stated.Threads != 0
			}
		}
		switch {
		case !statesCores:
			b.WriteString(", cores and threads not confirmed by Hetzner")
		case !statesThreads:
			b.WriteString(", threads not confirmed by Hetzner")
		}
		b.WriteString("\n")
	}
	if len(rows) > mostListed {
		fmt.Fprintf(&b, "and %d more in cpus.csv\n", len(rows)-mostListed)
	}
	return []byte(b.String())
}
