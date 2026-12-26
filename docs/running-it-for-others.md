# Running it for others

When you start the program, only your own computer can reach it, at `127.0.0.1:8080`. To let other computers use it,
give it another address with `-listen`:

```sh
~/go/bin/dedisrvqry -listen :8080
```

This opens the program to every network that the computer is on. The program has no login and no encryption of its own,
so do this only in a network that you trust.

To put it on the internet, use a reverse proxy that adds both. If the proxy runs on the same computer, start the program
without `-listen`. The proxy then reaches it at `127.0.0.1:8080`, and nobody outside can go around the proxy.

## Checking that it works

Open `/v1/health`. Its `status` is one of these:

| `status` | What it means | HTTP status |
| --- | --- | --- |
| `ok` | Both of Hetzner's lists could be read the last time. | 200 |
| `degraded` | There are offers, but a list couldn't be read the last time, or hasn't been read yet. | 200 |
| `starting` | There are no offers yet, and a list is still being read for the first time. | 503 |
| `failing` | Neither list could be read, and there are no offers. | 503 |

`degraded` comes with 200, so a monitor has to read `status` as well. If a list couldn't be read, its `last_error` says
why. `/v1/health` is only about Hetzner's lists. Whether the program could download the newest table of processors is in
its log.

The program writes its log to standard error. If you save the log to a file, you also have to rotate it. You'll find a
warning there when the program can't read a list, drops an offer that isn't valid, doesn't know a processor, or has to
read the auction from its Markdown file.

Two more warnings are about the table of processors, which the program downloads
[from GitHub once a day](what-it-downloads.md#the-table-of-processors-from-github):

- `the CPU table wasn't updated`: The program goes on with the table that it has. `next_attempt` in the warning says when
  it tries again, which is a day later, or an hour later right after a start. If the computer isn't allowed to reach
  GitHub, you'll see this warning every day. Nothing is broken then, but new processors only reach you when you install
  the program again.
- `left out CPUs that this version of the program can't use`: The newest table has processors that need a newer version.
  The program uses all the others. Install it again to get the missing ones too.
