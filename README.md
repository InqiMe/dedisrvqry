# dedisrvqry

dedisrvqry helps you find a dedicated server at Hetzner. Hetzner publishes two lists, the server auction and the regular
line-up, and with this program you can search both at once. For example, you can ask for the cheapest server in Germany
with an AMD processor, or for every server with at least 64 GB of RAM and 12 cores that costs up to 100 euros a month.

You search on a page in your browser, or from your own programs through a REST API.

<p>
  <img src="images/question.png" alt="The search form in the browser: country DE, cpu_vendor amd, sort price and limit 1, with the Execute button below" width="400">
  <img src="images/answer.png" alt="The answer: a server with an AMD Ryzen 7 7700, 8 cores and 48 GB of RAM in Germany for 54.30 euros. The answer is written out further down" width="400">
</p>

The first picture shows the question, and the second shows the answer. This server is made up, and the real form has
more fields. Hetzner has nothing to do with this project.

## Getting started

You need [Go](https://go.dev/dl/) 1.27 or newer. Install the program and start it:

```sh
go install github.com/InqiMe/dedisrvqry@latest
~/go/bin/dedisrvqry
```

If Go puts programs into a different folder on your computer, start it from there. If the program stops with "address
already in use", something else is using port 8080. Then start it with `~/go/bin/dedisrvqry -listen 127.0.0.1:8081`, and
write 8081 instead of 8080 in the addresses below.

Now go to <http://127.0.0.1:8080/docs/> in your browser. Open `GET /v1/offers`, press "Try it out" and fill in what
you're looking for. For a country or a processor's maker, press "Add string item" first. Then press "Execute".

As soon as it starts, the program downloads Hetzner's lists, and the newest table of processors from GitHub. If your
answer is empty, the lists may not have arrived yet, so try again in a moment. <http://127.0.0.1:8080/v1/health> tells
you whether the lists could be read.

Only your own computer can reach the program. If others should use it too, read
[Running it for others](docs/running-it-for-others.md).

## What you can search for

You can filter by price, country and RAM, and by the processor: Intel or AMD, its number of cores, and the year it came
out. You can also search only the auction, or only the regular line-up. The results are sorted by price unless you
choose RAM, cores or the processor's year.

You get up to 50 servers at a time. `limit` raises that to 200 at most, and `offset` skips the ones you've already seen.
All the fields are on the page in your browser and in [`openapi.yaml`](openapi.yaml).

The program looks up the cores and the year in a table made from Wikipedia. It comes with one and downloads the newest
one from GitHub once a day, so most new processors reach you without a new installation. If a processor isn't in the
table yet, you'll still see its server, unless you filter by cores, year or the processor's maker.

Every week, a job on GitHub looks up new processors on Wikipedia and adds them to the table. If one of them is wrong,
[please report it](https://github.com/InqiMe/dedisrvqry/issues/new/choose).

## Using it from your own programs

Here is the search from the pictures, sent with `curl`:

```sh
curl -s 'http://127.0.0.1:8080/v1/offers?country=DE&cpu_vendor=amd&sort=price&limit=1'
```

The answer below uses the made-up lists from the tests, so yours will look different. It really arrives on a single line
and is only split up here to make it readable. Four servers match, as `total` shows, but `limit=1` returns only the
first.

```json
{"offers": [{
   "source": "hetzner-auction", "provider": "hetzner", "id": "9000005",
   "cpu": {"name": "AMD Ryzen 7 7700", "sockets": 1, "matched": {
     "key": "ryzen-7700", "vendor": "amd", "family": "Ryzen 7", "model": "Ryzen 7 7700", "year": 2023,
     "cores_per_socket": 8, "threads_per_socket": 16}},
   "cores": 8, "threads": 16, "ram_gb": 48, "disks": [{"count": 2, "size_gb": 1600, "kind": "ssd"}],
   "location": {"country": "DE", "site": "FSN9-DC91"},
   "price": {"amount": "54.30", "currency": "EUR"}, "setup_fee": {"amount": "0.00", "currency": "EUR"},
   "availability": {"available": true, "quantity": null, "lead_time_hours": null},
   "fetched_at": "2030-01-01T00:00:00Z"}],
 "total": 4, "limit": 1, "offset": 0}
```

The API has two more addresses. `/v1/health` tells you whether Hetzner's lists could be read, and `/v1/cpus` shows the
table of processors with the Wikipedia page behind each one.

## Prices

`price` is the monthly price in euros, without VAT and including the server's IPv4 address. You pay `setup_fee` once. If
Hetzner writes "from" before a price, you see the price of the base configuration.

Auction prices drop over time, so check Hetzner's own page before you order: the
[server auction](https://www.hetzner.com/sb/) or the
[regular line-up](https://www.hetzner.com/dedicated-rootserver/).

## How often it contacts Hetzner and GitHub

While it runs, the program downloads the auction every 10 minutes and the regular line-up every 6 hours. Your searches
use the copy in its memory and never go to Hetzner. Once a day, the program also downloads the newest table of
processors from this project's page on GitHub. If it can't reach GitHub, it still works, with the table that it has.

The addresses, and what happens when nobody answers, are in
[What the program downloads](docs/what-it-downloads.md).

## Contributing

If something is wrong or missing, [there's a short form](https://github.com/InqiMe/dedisrvqry/issues/new/choose) for it.
[CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the tests, add a processor to the table, or add another list of
servers.

## Licence

The code is under the [MIT licence](LICENSE). Two parts come from others:

- The table of processors, `cpuwiki/cpus.csv`, is adapted from English Wikipedia and is under
  [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). It names the page and the revision of each entry.
- Swagger UI draws the page in your browser and is under the
  [Apache License 2.0](internal/apidocs/swagger-ui/LICENSE). Its notice and
  [the licences of the libraries in it](internal/apidocs/swagger-ui/THIRD-PARTY-NOTICES.txt) are in the same folder.
