// Package builder adds the processors to cpuwiki/cpus.csv that Hetzner offers and the table lacks, with what English
// Wikipedia says about them. It writes a row only when a table on Wikipedia gives all of it. What keeps a processor out
// goes into cpuwiki/problems.csv, which is also the builder's memory: a problem that is listed there is no news.
package builder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
	"github.com/InqiMe/dedisrvqry/internal/httpclient"
	"github.com/InqiMe/dedisrvqry/internal/offer"
	"github.com/InqiMe/dedisrvqry/internal/source"

	"github.com/InqiMe/wikitables"
)

// ErrNewProblem says that a run has written its files, and that a problem in them is new or has changed.
var ErrNewProblem = errors.New("a problem is new or has changed, see problems.csv")

const wikipedia = "Wikipedia"

// agent follows Wikimedia's User-Agent policy: a bot says so in its name, and gives a way to reach its operator.
var agent = wikitables.Agent{Name: "dedisrvqry-cpu-table-bot", Contact: "https://github.com/InqiMe/dedisrvqry"}

// Run reads Hetzner's lists, looks on Wikipedia for each processor without a row, and writes cpus.csv and problems.csv
// in the directory. The message for a commit of the two goes into commit-message.txt beside them. Run's requests go
// through transport, and now is the time that decides how old a page is.
//
// It returns ErrNewProblem after a run that a person should look at. After any other error, no file has changed, unless
// the disk refused one of them. The new rows can then be in cpus.csv without their problems in problems.csv.
func Run(ctx context.Context, directory string, transport http.RoundTripper, now time.Time, logger *slog.Logger) error {
	tableName, problemsName := filepath.Join(directory, "cpus.csv"), filepath.Join(directory, "problems.csv")
	tableFile, err := os.ReadFile(tableName)
	if err != nil {
		return err
	}
	problemsFile, err := os.ReadFile(problemsName)
	if err != nil {
		return err
	}
	table, err := readTable(tableFile)
	if err != nil {
		return err
	}
	known, err := readProblems(problemsFile)
	if err != nil {
		return err
	}
	pages, err := wikitables.NewClient(agent, transport)
	if err != nil {
		return err
	}

	report, wanted := findKeys(ctx, source.All(httpclient.New(transport), logger), table)
	answers, err := fetchPages(ctx, pages, slices.Collect(maps.Keys(wanted)))
	if err != nil {
		report.Problems = append(report.Problems, Problem{wikipedia, NotAnswered, err})
		// Without all of its pages, nothing can be said about a key that a page can have a row for.
		answers = nil
		maps.DeleteFunc(wanted, func(key string, _ []offer.CPU) bool {
			return slices.ContainsFunc(Pages, func(page Page) bool { return page.CanAnswer(key) })
		})
	} else if len(answers) > 0 {
		report.InOrder = append(report.InOrder, wikipedia)
	}
	built := Build(answers, wanted, table.Entries(), now)
	report.Rows = built.Rows
	report.Problems = append(report.Problems, built.Problems...)
	report.InOrder = append(report.InOrder, built.InOrder...)
	report.Waiting = built.Waiting
	report.log(logger)

	if tableFile, table, err = addRows(tableFile, table, report.Rows); err != nil {
		return err
	}
	known, isNews := report.update(known, table, now.Format(time.DateOnly))
	if err := os.WriteFile(tableName, tableFile, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(problemsName, writeProblems(problemsFile, known), 0o644); err != nil {
		return err
	}
	message := commitMessage(report.Rows, wanted)
	if err := os.WriteFile(filepath.Join(directory, "commit-message.txt"), message, 0o644); err != nil {
		return err
	}
	if isNews {
		return ErrNewProblem
	}
	return nil
}

// findKeys returns the offered processors that have no row in the table, by their keys. Its report says which lists
// answered, and which names have no key.
//
// Every list is asked for once a week, also when the one before it was refused. A second request in a week is no burden,
// and the processors of one list shouldn't wait for the other.
func findKeys(ctx context.Context, lists []source.Source, table *cpuwiki.Table) (Report, map[string][]offer.CPU) {
	var report Report
	offered := map[string][]offer.CPU{} // By name.
	for _, list := range lists {
		offers, err := list.Fetch(ctx)
		if err == nil && !offer.AnyValid(offers) {
			err = errors.New("no offer in the list is valid")
		}
		if err != nil {
			report.Problems = append(report.Problems, Problem{list.Name(), NotAnswered, err})
			continue
		}
		report.InOrder = append(report.InOrder, list.Name())
		for _, o := range offers {
			if o.Validate() == nil {
				offered[o.CPU.Name] = append(offered[o.CPU.Name], o.CPU)
			}
		}
	}
	wanted := map[string][]offer.CPU{}
	for _, name := range slices.Sorted(maps.Keys(offered)) {
		switch found := table.Match(name); {
		case found.Key == "":
			report.Problems = append(report.Problems,
				Problem{name, NoFamilyRule, errors.New("no family rule applies to the name")})
		case found.Entry == nil:
			wanted[found.Key] = append(wanted[found.Key], offered[name]...)
		}
	}
	return report, wanted
}

// fetchPages asks Wikipedia for each mapped page that can have a row for one of the keys. A page that is gone is part of
// the answers. An error means that Wikipedia refused or didn't answer, and then no further page is asked for.
func fetchPages(ctx context.Context, client *wikitables.Client, keys []string) ([]Answer, error) {
	var answers []Answer
	for _, mapping := range Pages {
		if !slices.ContainsFunc(keys, mapping.CanAnswer) {
			continue
		}
		answer := Answer{Mapping: mapping}
		document, err := client.Fetch(ctx, mapping.Title)
		var redirect *wikitables.RedirectError
		var status *wikitables.StatusError
		switch {
		case err == nil:
			answer.Page, answer.Err = wikitables.Parse(document)
		case errors.As(err, &redirect), errors.As(err, &status) && status.Status == http.StatusNotFound:
			answer.Err = err
		default:
			return nil, err
		}
		answers = append(answers, answer)
	}
	return answers, nil
}

// log writes what the run found. The files don't hold the reasons, so the log is where a person finds them, also those
// of the known problems.
func (r Report) log(logger *slog.Logger) {
	for _, row := range r.Rows {
		logger.Info("new row", "row", fmt.Sprintf("%+v", row))
	}
	for _, reason := range r.Waiting {
		logger.Info("no row yet", "reason", reason)
	}
	for _, problem := range r.Problems {
		logger.Warn(string(problem.Kind), "subject", problem.Subject, "reason", problem.Reason)
	}
}

// update returns the known problems after the run, and whether one of them is news. The table is the one with the run's
// new rows. A subject that the run didn't look at keeps its line.
func (r Report) update(known []knownProblem, table *cpuwiki.Table, today string) (after []knownProblem, isNews bool) {
	hasRow := map[string]bool{}
	for _, e := range table.Entries() {
		hasRow[e.Key] = true
	}
	after = slices.DeleteFunc(slices.Clone(known), func(line knownProblem) bool {
		switch line.kind {
		case NoFamilyRule:
			return cpuwiki.Normalize(line.subject).Key != ""
		case NoRow, RowNotComplete:
			return hasRow[line.subject]
		default:
			return slices.Contains(r.InOrder, line.subject)
		}
	})
	for _, problem := range r.Problems {
		i := slices.IndexFunc(after, func(line knownProblem) bool { return line.subject == problem.Subject })
		switch {
		case i < 0:
			after = append(after, knownProblem{problem.Subject, problem.Kind, today})
			// A single refusal is usually over by the next run, so only the second one in a row is news.
			isNews = isNews || problem.Kind != NotAnswered
		case problem.Kind == NotAnswered:
			isNews = isNews || after[i].kind == NotAnswered
			after[i].kind = StillNotAnswered
		case after[i].kind != problem.Kind:
			after[i].kind, after[i].since = problem.Kind, today
			isNews = true
		}
	}
	return after, isNews
}
