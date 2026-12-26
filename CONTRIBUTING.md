# Contributing

Bug reports and wishes are welcome, and there's
[a short form for each](https://github.com/InqiMe/dedisrvqry/issues/new/choose). If you found a vulnerability, please
report it privately, as [SECURITY.md](SECURITY.md) describes.

You need Go 1.27 or newer. Clone the repository, and then build and start the program in its folder:

```sh
go build .
./dedisrvqry
```

It asks Hetzner for its lists, and GitHub for the newest table of processors, as soon as it starts. The tests ask nobody,
except for the one with `-record` below.

## Running the tests

```sh
go test ./...
go vet ./...
go tool staticcheck ./...
gofmt -l .
```

The lists that the tests read are made up, in the form of Hetzner's and Cherry Servers'. Only the names of the
processors are real.

Some tests run only when you ask for them:

```sh
go test ./tests -run '^TestRecord$' -record
go test ./tests -run '^TestRecord$' -retrim
PLAYWRIGHT=<directory> go test ./tests -run '^TestDocsPageInBrowser$' -browser <directory for pictures>
go test ./tests -run '^TestOffersResponseTime$' -measure <directory of full recordings>
go test ./cpuwiki/tests -run '^TestSavedPages$' -pages <directory of saved Wikipedia pages>
```

Give every directory as an absolute path, because Go runs the tests in their own folder.

- `-record` asks Hetzner once at each address and writes the test data again from the answers. It first deletes the full
  answers that it saved the last time. What it writes into `tests/testdata/` is Hetzner's own list, so please don't
  commit it over the made-up files. If the table of processors lacks one of the new processors, the tests fail.
- `-retrim` writes the test data again from the full answers that `-record` saved in `tests/testdata/raw/`, without
  asking anybody.
- `-browser` uses the documentation page in Chromium and saves pictures of it. It needs `node` on your `PATH`, and
  `PLAYWRIGHT` naming the directory whose `node_modules` holds Playwright.
- `-measure` times a question without filters over full answers, such as those that `-record` saves in
  `tests/testdata/raw/`. Run it while your computer has nothing else to do, and without `-race`.
- `-pages` takes rows out of the table of processors and builds them again from the pages that you saved. It needs the
  revisions that the table named on 26 December 2026.

## The table of processors

The table is `cpuwiki/cpus.csv`. Once a week, a job on GitHub reads Hetzner's lists and looks on English Wikipedia for
each processor that the table lacks. It's the workflow "Update the table of processors", which runs
`go run ./cpuwiki/build` and pushes what changed. You can run the same command in the repository's folder. It asks
Hetzner for its two lists and Wikipedia for at most 22 pages, one a second. It also writes `cpuwiki/commit-message.txt`,
which only the workflow uses.

The job adds a row only when a table on Wikipedia gives the cores, the threads and the year, and when nobody has edited
the page for three days. It never changes or removes a row.

Anybody can edit Wikipedia, so the job looks for wrong edits:

- The cores and threads have to be those that Hetzner states. Hetzner states them in the regular line-up only.
- The numbers have to be possible, and the name may hold only letters, digits, spaces and hyphens.
- The page still has to give the rows that the table already has from it. A template can change every row of a page, and
  the three days don't cover that.

A wrong edit of a single new processor, with numbers that are possible, still gets through when only the auction offers
it, or when the job couldn't read the line-up. So please read the rows that the job adds. The message of its commit
lists them, and says "not confirmed by Hetzner" where Hetzner didn't state the cores or the threads.

What keeps a processor out of the table is in `cpuwiki/problems.csv`. The job fails once when a problem is new or has
changed. GitHub then marks the part called `push` as failed, but the reason is in the log of the part called `build`.
After that, the problem stays in the file and the job passes.

To start the job again, press "Run workflow" on the repository's Actions page. Don't use "Re-run jobs" there, because it
starts from the old commit. If the first run has already pushed something, Git refuses the second push.

| Problem | Subject | What it means | What you can do |
| --- | --- | --- | --- |
| `no family rule` | the processor's name | No rule turns the name into a key. | Add a rule. |
| `no row` | the key | None of the tables that the job reads has the processor. | Wait, or add another table to `cpuwiki/internal/builder/pages.go`. |
| `row not complete` | the key | The row lacks a value, or one that can't be right or isn't Hetzner's, or two rows differ. | Read the log, and add the row yourself. |
| `page changed` | the page's title | The page is gone, its tables look different, or it no longer gives a row as the table has it. | Correct the page's entry in `pages.go`, the row in `cpus.csv`, or Wikipedia. |
| `not answered` | the list, or `Wikipedia` | The last run got no answer. The job still passes. | Nothing. |
| `still not answered` | the list, or `Wikipedia` | At least two runs in a row got no answer. | Look at the log. |

A line goes away by itself when its problem is solved.

GitHub switches the job off when nothing has happened in the repository for 60 days. Then somebody has to enable it
again on the repository's Actions page.

### Adding a processor yourself

When a server's processor isn't in the table, the finder logs a warning that says `unmatched CPU` and gives the name.

1. If the warning says that no family rule applies, add a rule in `cpuwiki/match.go`, with a case in
   `tests/cpumatch_test.go`. Otherwise the warning names the processor's key.
2. Add a row with that key to `cpus.csv`, in the order of the keys. Take everything in it from one revision of one
   English Wikipedia page, and name the page and the revision in the row.
3. If the key has a line in `problems.csv`, take the line out.
4. Run the tests. They find a row that the finder can't use, and the finder would leave such a row out. Starting the
   finder doesn't check your row, because it soon replaces your table with the one from GitHub.

If a row differs from its page, change the row. If the page itself is wrong, correct it on Wikipedia first, and then
change the row together with its revision.

## Adding another list of servers

Read the provider's `robots.txt` and terms first. In the code, such a list is called a source.

1. Write a package under `internal/source/` that implements `source.Source`, and list it in `source.All`.
2. Add its host to `TestAllAsksOnlyTheseHosts` in `tests/source_test.go`, and its address with its interval to the table
   in [docs/what-it-downloads.md](docs/what-it-downloads.md).
3. Add the list's processors to the table, and one of them to `cpumatchTable` in `tests/cpumatch_test.go`. The program
   refuses a list in which no server has a disk, or no server has a processor that it knows.
4. Run the test with `-record`. It asks Hetzner again too.
5. Replace what it wrote into `tests/testdata/<source>/` with made-up data in the same form, and keep the new list of
   processor names in `tests/testdata/cpu-names/`.
6. The run also wrote Hetzner's own lists over the made-up ones, and Hetzner's names over the `hetzner-*.txt` files in
   `tests/testdata/cpu-names/`. Take all of those back with `git restore`.

`internal/source/cherryservers` already reads Cherry Servers' plans, but `source.All` leaves it out. Their `robots.txt`
at `https://api.cherryservers.com/robots.txt` forbids every address but `/doc/`, and they haven't agreed to be asked
yet.

## Updating Swagger UI

Swagger UI draws the documentation page. The comment at the top of `internal/apidocs/apidocs.go` names its version and
says how to take a newer one.
