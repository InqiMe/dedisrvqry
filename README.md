# dedisrvqry

dedisrvqry finds dedicated servers at Hetzner. It searches the server auction and the regular line-up at once, by price,
country and RAM, and by the processor's maker, cores and age. Hetzner's own lists don't say how old a processor is.

The program runs on your own computer, and you don't need an account at Hetzner. You search on a page in your browser,
or from your own programs. Here the page asks for servers in Germany with an AMD processor, and the cheapest comes first:

<p>
  <img src="images/question.png" alt="The form in the browser. The field country holds DE, and the field cpu_vendor holds amd. Below them is the button Execute." width="400">
</p>

The answer is JSON, a text format for programs, and not a table. You can't order with the program, and it doesn't know
any other provider. You can't filter by disks either, and it doesn't say whether a server has a graphics card. Hetzner
has nothing to do with this project.

## Getting started

You need [Go](https://go.dev/dl/) 1.27 or newer. Install the program and start it:

```sh
go install github.com/InqiMe/dedisrvqry@latest
~/go/bin/dedisrvqry
```

The program writes a few lines, such as `msg=listening`, and keeps running. Leave the window open, and press Ctrl+C when
you're done. To get a newer version later, run the `go install` command again.

If Go puts programs into a different folder on your computer, start it from there. In the Command Prompt of Windows, it
should be `%USERPROFILE%\go\bin\dedisrvqry.exe`, going by Go's documentation, but we haven't tried the program there. If
it stops with "address already in use", something else is using port 8080. Then start it with
`~/go/bin/dedisrvqry -listen 127.0.0.1:8081`, and write 8081 instead of 8080 in the addresses on this page.

Now go to <http://127.0.0.1:8080/docs/> in your browser. Open `GET /v1/offers`, press "Try it out" and fill in what
you're looking for. For a country or a processor's maker, press "Add string item" first. Type `DE` or `FI`, and `amd` or
`intel`, because "Germany" and "AMD" are refused. Then press "Execute". Your result appears under "Server response". The
part below it, named "Responses", holds only examples.

As soon as it starts, the program downloads Hetzner's lists, and the newest table of processors from GitHub. If your
answer is empty, the lists may not have arrived yet. Open <http://127.0.0.1:8080/v1/health>, where `status` should be
`ok`. If it is, no server matches your search, so allow a higher price or ask for less.

Only your own computer can reach the program. If others should use it too, read
[Running it for others](docs/running-it-for-others.md).

## What you can search for

Besides price, country, RAM and the processor, you can choose only the auction or only the regular line-up. The results
are sorted by price unless you choose RAM, cores or the processor's year.

For a server with at least 64 GB of RAM and 12 cores, up to 200 euros a month and with a processor from 2020 or later,
fill in 64 for `ram_gb_min`, 12 for `cores_min`, 200 for `price_max` and 2020 for `cpu_year_min`.

You get up to 50 servers at a time. `limit` raises that to 200 at most, and `offset` skips the ones you've already seen.
`total` in the answer says how many match. A server that is offered in two countries counts once for each.

The cores and the year come from a table of processors made from Wikipedia. New processors are added to it once a week,
and the program downloads the newest table once a day. Some new processors need a newer version of the program. If a
processor isn't in the table yet, you'll still see its server, unless you filter by cores, year or the processor's maker.
If one in the table is wrong, [please report it](https://github.com/InqiMe/dedisrvqry/issues/new/choose).

## Finding the server at Hetzner

You order on Hetzner's own page. `source` in the answer says which page that is:

- `hetzner-auction` is the [server auction](https://www.hetzner.com/sb/). The `id` is Hetzner's own number for the
  server. Type it into the search field there, and you get exactly this server.
- `hetzner-dedicated` is the [regular line-up](https://www.hetzner.com/dedicated-rootserver/). The `id` is the name of
  the server and where it stands, such as `MA11@Finland`. On Hetzner's page, look for the name before the `@`.

Check there whether you can still order the server. The program's copy of the auction can be ten minutes old, and the
copy of the regular line-up six hours, or older if Hetzner didn't answer. A sold server disappears from the auction's
list, and the regular line-up's list doesn't say what is in stock. So the answer says `"available": true` for every
server, and the filter `available` doesn't help you here.

## Prices

`price` is the monthly price in euros, without VAT and including the server's IPv4 address. You pay `setup_fee` once. If
Hetzner writes "from" before a price, you see the price of the base configuration. Auction prices drop over time, so
Hetzner's page can show a lower one.

## Using it from your own programs

While the program runs, this asks for the cheapest server in Germany with an AMD processor:

```sh
curl -s 'http://127.0.0.1:8080/v1/offers?country=DE&cpu_vendor=amd&limit=1'
```

The answer arrives on a single line and is only split up here to make it readable. This server and its price are made
up:

```json
{"offers": [{
   "source": "hetzner-auction", "provider": "hetzner", "id": "9000005",
   "cpu": {"name": "AMD Ryzen 7 7700", "sockets": 1, "matched": {
     "key": "ryzen-7700", "vendor": "amd", "family": "Ryzen 7", "model": "Ryzen 7 7700",
     "year": 2023, "cores_per_socket": 8, "threads_per_socket": 16}},
   "cores": 8, "threads": 16, "ram_gb": 48,
   "disks": [{"count": 2, "size_gb": 1600, "kind": "ssd"}],
   "location": {"country": "DE", "site": "FSN9-DC91"},
   "price": {"amount": "54.30", "currency": "EUR"},
   "setup_fee": {"amount": "0.00", "currency": "EUR"},
   "availability": {"available": true, "quantity": null, "lead_time_hours": null},
   "fetched_at": "2000-01-01T00:00:00Z"}],
 "total": 4, "limit": 1, "offset": 0}
```

Every field on the page in your browser is a parameter of the address. To give several countries or both makers, repeat
the parameter, as in `country=DE&country=FI`. [`openapi.yaml`](openapi.yaml) describes all parameters and answers.

The API has two more addresses. `/v1/health` tells you whether Hetzner's lists could be read, and `/v1/cpus` shows the
table of processors with the Wikipedia page behind each one.

Searches use the copy in the program's memory and never go to Hetzner. [What the program downloads](docs/what-it-downloads.md)
lists the addresses, how often the program asks each of them, and what happens when nobody answers.

## Contributing

If something is wrong or missing, [there's a short form](https://github.com/InqiMe/dedisrvqry/issues/new/choose) for it.
You need a GitHub account to send it. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the tests, add a processor
to the table, or add another list of servers.

## Licence

The code is under the [MIT licence](LICENSE). Two parts come from others:

- The table of processors, `cpuwiki/cpus.csv`, is adapted from English Wikipedia and is under
  [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). It names the page and the revision of each entry.
- Swagger UI draws the page in your browser and is under the
  [Apache License 2.0](internal/apidocs/swagger-ui/LICENSE). Its notice and
  [the licences of the libraries in it](internal/apidocs/swagger-ui/THIRD-PARTY-NOTICES.txt) are in the same folder.
