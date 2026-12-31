# dedisrvqry

dedisrvqry helps you find a dedicated server at Hetzner. Hetzner publishes two lists, the server auction and the regular
line-up, and with this program you can search both at once. For example, you can ask for the cheapest server in Germany
with an AMD processor, or for every server with at least 64 GB of RAM and 12 cores that costs up to 200 euros a month.
Hetzner's lists don't say how old a processor is. The program looks that up, so you can leave the old ones out.

You search on a page in your browser, or from your own programs through a REST API. Either way, the answer is JSON and
not a table, as the second picture shows. The program runs on your own computer, and you don't need an account at
Hetzner. If you have Go 1.27 or newer, [two commands](#getting-started) install and start it.

<p>
  <img src="images/question.png" alt="The search form in the browser: country DE, cpu_vendor amd, sort price and limit 1, with the Execute button below" width="400">
  <img src="images/answer.png" alt="The answer as JSON: a server from the auction with the id 9000005, an AMD Ryzen 7 7700 from 2023, 8 cores, 48 GB of RAM and two SSDs of 1600 GB, in Germany, for 54.30 euros. Four servers match, and the limit of 1 shows the first" width="400">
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
answer is empty, the lists may not have arrived yet. Open <http://127.0.0.1:8080/v1/health>, where `status` should be
`ok`. If it is, no server matches your search, so allow a higher price or ask for less.

The program runs until you press Ctrl+C. To get a newer version later, run the `go install` command again.

Only your own computer can reach the program. If others should use it too, read
[Running it for others](docs/running-it-for-others.md).

## What you can search for

You can filter by price, country and RAM, and by the processor: Intel or AMD, its number of cores, and the year it came
out. You can also search only the auction, or only the regular line-up. The results are sorted by price unless you
choose RAM, cores or the processor's year.

For a server with at least 64 GB of RAM and 12 cores, up to 200 euros a month and with a processor from 2020 or later,
fill in 64 for `ram_gb_min`, 12 for `cores_min`, 200 for `price_max` and 2020 for `cpu_year_min`.

You can't filter by disks, but the answer lists those of each server. The program doesn't read whether a server has a
graphics card, so look on Hetzner's page if you need one.

You get up to 50 servers at a time. `limit` raises that to 200 at most, and `offset` skips the ones you've already seen.
All the fields are on the page in your browser and in [`openapi.yaml`](openapi.yaml).

The cores and the year come from a table of processors made from Wikipedia. The program brings this table along, and
downloads the newest one from GitHub once a day. That way it learns about most new processors by itself. Some need a
newer version of the program. If a processor isn't in the table yet, you'll still see its server, unless you filter by
cores, year or the processor's maker.

Every week, a job on GitHub looks up new processors on Wikipedia and adds them to the table. If one of them is wrong,
[please report it](https://github.com/InqiMe/dedisrvqry/issues/new/choose). You need a GitHub account for that.

## Finding the server at Hetzner

The program only searches, and you order on Hetzner's own page. `source` in the answer says which page that is:

- `hetzner-auction` is the [server auction](https://www.hetzner.com/sb/). There you can filter by price and RAM, and
  search for the name of the processor. The `id` is Hetzner's own number for the server. You also find it in the first
  column of [Hetzner's auction list as text](https://www.hetzner.com/_resources/app/data/app/live_data_sb.md).
- `hetzner-dedicated` is the [regular line-up](https://www.hetzner.com/dedicated-rootserver/). The `id` is the name of
  the server and where it stands, such as `MA11@Finland`. On Hetzner's page, look for the name before the `@`.

Check there whether you can still order the server. The program's copy of the auction can be ten minutes old, and the
copy of the regular line-up six hours, or older if Hetzner didn't answer. Somebody else may have taken the server since
then. A sold server disappears from the auction's list, and the regular line-up's list doesn't say what is in stock. So
the answer says `"available": true` for every server, and the filter `available` doesn't help you here.

## Using it from your own programs

Here is the search for 64 GB of RAM and 12 cores from above, sent with `curl`:

```sh
curl -s 'http://127.0.0.1:8080/v1/offers?ram_gb_min=64&cores_min=12&price_max=200&cpu_year_min=2020&limit=1'
```

The answer below uses the made-up lists from the tests, so yours will look different. It really arrives on a single line
and is only split up here to make it readable. Three offers match, as `total` shows, but `limit=1` returns only the
first. A server that is offered in two countries, such as this one, counts once for each.

```json
{"offers": [{
   "source": "hetzner-dedicated", "provider": "hetzner", "id": "MA11@Finland",
   "cpu": {"name": "AMD Ryzen 9 7900", "sockets": 1, "matched": {
     "key": "ryzen-7900", "vendor": "amd", "family": "Ryzen 9", "model": "Ryzen 9 7900", "year": 2023,
     "cores_per_socket": 12, "threads_per_socket": 24}},
   "cores": 12, "threads": 24, "ram_gb": 96, "disks": [{"count": 2, "size_gb": 800, "kind": "nvme"}],
   "location": {"country": "FI", "site": "Finland"},
   "price": {"amount": "83.00", "currency": "EUR"}, "setup_fee": {"amount": "27.00", "currency": "EUR"},
   "availability": {"available": true, "quantity": null, "lead_time_hours": null},
   "fetched_at": "2000-01-01T00:00:00Z"}],
 "total": 3, "limit": 1, "offset": 0}
```

The API has two more addresses. `/v1/health` tells you whether Hetzner's lists could be read, and `/v1/cpus` shows the
table of processors with the Wikipedia page behind each one.

## Prices

`price` is the monthly price in euros, without VAT and including the server's IPv4 address. You pay `setup_fee` once. If
Hetzner writes "from" before a price, you see the price of the base configuration. Auction prices drop over time, so
Hetzner's page can show a lower one.

## How often it contacts Hetzner and GitHub

Your searches use the copy in the program's memory and never go to Hetzner.
[What the program downloads](docs/what-it-downloads.md) lists the addresses, how often the program asks each of them,
and what happens when nobody answers.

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
