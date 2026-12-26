# What the program asks Hetzner for

The program downloads two lists that Hetzner publishes, the server auction and the regular line-up. It does so as soon
as it starts, and then keeps them up to date for as long as it runs. It downloads nothing else and doesn't follow
redirects.

| Address | How often | What is read from it |
| --- | --- | --- |
| `https://www.hetzner.com/_resources/app/data/app/live_data_sb.json` | every 10 minutes | the server auction |
| `https://www.hetzner.com/_resources/app/data/app/live_data_sb.md` | every 10 minutes, right after the JSON file, but only when that can't be used | the server auction |
| `https://www.hetzner.com/_resources/app/data/app/live_data_finder.md` | every 6 hours | the regular line-up |

The JSON file can't be used when it is gone (404 or 410), when it doesn't parse, or when it holds no valid offer. The
Markdown file calls NVMe drives "SSD", so those drives then show as `ssd`.

Every request carries the User-Agent `dedicated-server-offer-finder/0.1`.

## When Hetzner doesn't answer

If a list can't be read, the program keeps the offers it already has and tries again later. It first waits for the usual
interval, and doubles the wait after each further failure, up to six hours. If Hetzner answers 429 or 503 and names a
time in `Retry-After`, the program waits that long instead, but never less than the interval.

The offers are only kept in memory, so the program downloads them again after a restart.
