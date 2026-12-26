# What the program downloads

The program downloads two lists that Hetzner publishes, the server auction and the regular line-up. From GitHub it
downloads [the newest table of processors](#the-table-of-processors-from-github). It downloads all three as soon as it
starts, and then keeps them up to date for as long as it runs. It downloads nothing else and doesn't follow redirects.

These are the addresses at Hetzner:

| Address | How often | What is read from it |
| --- | --- | --- |
| `https://www.hetzner.com/_resources/app/data/app/live_data_sb.json` | every 10 minutes | the server auction |
| `https://www.hetzner.com/_resources/app/data/app/live_data_sb.md` | every 10 minutes, right after the JSON file, but only when that can't be used | the server auction |
| `https://www.hetzner.com/_resources/app/data/app/live_data_finder.md` | every 6 hours | the regular line-up |

The JSON file can't be used when it is gone (404 or 410), when it doesn't parse, or when it holds no valid offer. The
Markdown file calls NVMe drives "SSD", so those drives then show as `ssd`.

Every request, also the one to GitHub, carries the User-Agent `dedisrvqry (https://github.com/InqiMe/dedisrvqry)`.

## The weekly job on GitHub

This repository has a job that adds new processors to the program's table. It runs on GitHub's computers, not on yours.
Once a week, it asks for the same two lists under the same User-Agent, each of them once. It asks for the Markdown file
of the auction only when the JSON file can't be used. If Hetzner refuses, the job doesn't ask again before the next week.

## When Hetzner doesn't answer

If a list can't be read, the program keeps the offers it already has and tries again later. It first waits for the usual
interval, and doubles the wait after each further failure, up to six hours. If Hetzner answers 429 or 503 and names a
time in `Retry-After`, the program waits that long instead, but never less than the interval.

The offers are only kept in memory, so the program downloads them again after a restart.

## The table of processors from GitHub

Hetzner's lists name the processor of a server, but not the year it came out. The program looks that up in a table, with
the number of cores. New processors are added to the table in this project's repository on GitHub, and the program
fetches it from there:

| Address | How often | What is read from it |
| --- | --- | --- |
| `https://raw.githubusercontent.com/InqiMe/dedisrvqry/main/cpuwiki/cpus.csv` | every 24 hours | the table of processors |

The request says nothing about you or your searches. GitHub sees the IP address that it comes from, as with every
download. The program only reads the file as a table and never runs anything from it. There is no switch that turns this
request off. You can block the address instead. The program then keeps the table that it came with, and writes a warning
to its log every day.

The new table counts at once, also for the servers that the program has already read. It is only kept in memory. After a
restart, the program begins with the table that it came with and downloads the newest one again.

If GitHub doesn't answer, or sends something that can't be right, the program keeps the table that it has, writes a
warning to its log, and asks again a day later. If that happens right after the start, it asks once more an hour later,
because the computer's network may not have been ready. A table can't be right if it has fewer than half as many
processors as the one that the program came with, or if its file is larger than 1 MiB.

Everything else goes on as usual. A computer that never reaches GitHub uses the table that the program came with. Servers
with newer processors then still show up, but without cores and year, so a search for either misses them. A newer version
of the program brings a newer table.
