# Contributing

You need Go 1.27 or newer. Clone the repository, and then build and start the program in its folder:

```sh
go build .
./dedisrvqry
```

It asks Hetzner for its lists as soon as it starts. The tests don't, except for the one with `-record` below.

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
```

Give every directory as an absolute path, because Go runs the tests in `tests/`.

- `-record` asks Hetzner once at each address and writes the test data again from the answers. It first deletes the full
  answers that it saved the last time. What it writes into `tests/testdata/` is Hetzner's own list, so please don't
  commit it over the made-up files. If the table of processors lacks one of the new processors, the tests fail.
- `-retrim` writes the test data again from the full answers that `-record` saved in `tests/testdata/raw/`, without
  asking anybody.
- `-browser` uses the documentation page in Chromium and saves pictures of it. It needs `node` on your `PATH`, and
  `PLAYWRIGHT` naming the directory whose `node_modules` holds Playwright.
- `-measure` times a question without filters over full answers, such as those that `-record` saves in
  `tests/testdata/raw/`. Run it while your computer has nothing else to do, and without `-race`.

## Adding a processor

The table of processors is `internal/cpudata/cpus.csv`. When a server's processor isn't in it, the program logs a
warning that says `unmatched CPU` and gives the name.

1. If the warning says that no family rule applies, add a rule in `internal/cpumatch`, with a case in
   `tests/cpumatch_test.go`. Otherwise the warning names the processor's key.
2. Add a row with that key to `cpus.csv`. Take everything in it from one revision of one English Wikipedia page, and
   name the page and the revision in the row.

If a row differs from its page, change the row. If the page itself is wrong, correct it on Wikipedia first, and then
change the row together with its revision.

## Adding another list of servers

Read the provider's `robots.txt` and terms first. In the code, such a list is called a source.

1. Write a package under `internal/source/` that implements `source.Source`, and list it in `source.All`.
2. Add its host to `TestAllAsksOnlyTheseHosts` in `tests/source_test.go`, and its address with its interval to the table
   in [docs/requests-to-hetzner.md](docs/requests-to-hetzner.md).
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
