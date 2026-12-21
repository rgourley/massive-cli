# Using the `massive` CLI (for coding agents)

`massive` is an unofficial command-line interface to the Massive market-data
API. Massive does not build or support it. Its
commands are generated from the API's OpenAPI spec, so the command set tracks
the API over time. Prefer this CLI for quick data pulls and exploration; it is
non-interactive and emits JSON when stdout is a pipe.

## Auth

Set a key one of three ways (checked in this order): `--api-key`, the
`MASSIVE_API_KEY` environment variable, or `massive config set`, which stores it
in the system keychain (or, without one, in the config file). Every endpoint
requires a key.

## Command shape

```
massive <asset-group> <command> <PATH-ARGS...> [--options]
```

If you already know the REST path (Massive's API is the Polygon.io API), call it
directly. The CLI adds the key, retries, paging, and output formats:

```
massive get /v2/aggs/ticker/AAPL/range/1/day/2026-11-02/2026-11-02
massive get "/v3/trades/AAPL?timestamp.gte=2026-11-02T14:30:00Z&limit=50000" --all --max 0 -o ndjson
massive get /v3/reference/tickers -p type=CS -p limit=5 --fields ticker,name
```

Otherwise, find a command with search, then read its contract. Both return JSON:

```
massive api search short interest          # REST, WebSocket, and flat-file matches
massive api describe stocks short-interest # arguments, options, filters, response fields
massive api list --group stocks
```

`--help` also works at each level. The groups are the markets (stocks,
options, indices, crypto, forex, futures), then etf, economy,
consumer-spending, reference, and `snapshot` across markets. Each market uses
the same names: `bars`, `prev`, `trades`, `quotes`, `snapshot`, `movers`,
`sma`. Company data is under stocks: `stocks details`, `stocks dividends`, and
the subgroups `stocks financials`, `stocks filings`, `stocks insiders`, and
`stocks analysts`. `massive api describe` takes the full command, e.g.
`massive api describe stocks filings 10-k`. Old names such as
`stocks aggregates` still run, so a script written for them keeps working.

A command that filters a list by ticker takes the ticker as a plain word:
`massive stocks news TSLA`, `massive stocks dividends AAPL`, or several with
commas, `massive stocks snapshots AAPL,MSFT`. `--ticker` and `--tickers` also
work. Give one form, not both.

## Plan

```
massive plan [--skip rest|websocket|files]
```

`massive plan` reports what the key can reach, so you do not have to call an
endpoint to learn it is refused. In a pipe it prints the JSON described here;
on a terminal it prints a table. It takes about 2 seconds. It probes the API: one request per REST group,
one WebSocket connection per market and feed, and one flat-file listing. Each
entry has `access`: `ok`, `refused`, `rate_limited`, `unavailable`, `error`, or
`no_credentials`. A WebSocket entry lists each channel as `ok` or `refused`.
The REST result covers one endpoint per group, named in `request`. Other
endpoints of the group can differ.

## Output contract

- Output is JSON on stdout when stdout is a pipe or a file. On a terminal the
  default is a table. `-o json` or `MASSIVE_OUTPUT=json` forces JSON. Errors go
  to stderr.
- Set `MASSIVE_ERROR_FORMAT=json` (or `massive --error-format json ...`) to get
  each error as one JSON object:
  `{"error": "auth", "message": "...", "exit_code": 4, "status": 403, "request_id": "..."}`.
  `error` is `error`, `usage`, `rate_limited`, `auth`, or `network`. Usage
  errors from argument parsing stay plain text.
- List endpoints return `{ "results": [ ... ], "next_url": ..., ... }`.
- Use `--fields a,b,c` to keep only those fields. This works on both list
  results and single-object responses; use it to keep responses small.
- `--output table` prints an aligned table (capped to 8 columns unless you
  pass `--fields`).
- `--output csv` prints CSV. A nested value becomes a JSON string.
- `--all` follows pagination; it is capped at 1000 results unless you pass
  `--max N` (`--max 0` removes the cap). `--max` also works without `--all`.
- A response that the CLI did not cut or merge keeps the API's `next_url`. A
  cut or merged response has `next_url: null`, and `"truncated": true` when
  more records exist. A note on stderr says so too.
- An empty result has zero records in every format. `-o csv` and `-o table`
  print `no records` on stderr and exit 0.
- `--output ndjson` prints one record per line as each page arrives. Use it with
  `--all` for a large pull.
- `--dry-run` prints `{method, url, curl}` and sends nothing. It needs no key.
- `--as curl|python|javascript` prints the request as code and sends nothing.
  Use it to move a working command into an application.
- Most commands' `--help` ends with an example built from the spec. A command
  whose path argument has no example in the spec shows none.
- A request retries on HTTP 429, a 5xx status, or a network error. `--retries N`
  sets the count (default 3, `0` turns retries off). The wait honors
  `Retry-After`. Each retry prints a `warning:` line on stderr.

## Dates

A date parameter accepts `today`, `yesterday`, `tomorrow`, or a relative form:
`5d`, `2w`, `3m`, `1y` (that many days, weeks, months, or years before today).
A leading `+` gives a later date: `+30d` is 30 days after today, for example
`--filter 'expiration_date.lte=+30d'`. A date out of range exits 2. This applies
to path arguments, options, and `--filter` values whose name is `from`, `to`,
`timestamp`, or contains `date`.

## Filters and operators

Plain query parameters are flags, e.g. `--limit`, `--sort`, `--adjusted`.
Comparison operators are passed with the repeatable `--filter`:

```
massive economy yields --filter 'date.gte=2024-01-01' --filter 'date.lte=2024-06-30'
```

Operators: `gt`, `gte`, `lt`, `lte`, `any_of`. A filter name that the endpoint
does not have exits 2 and lists the filters it has. `massive api describe`
lists them too.

## Quick commands

- `massive quote SYMBOL...` prints `SYMBOL PRICE CHANGE%` per line, with
  `(2h old)` when the price is older than 15 minutes. `-o json` gives the rows.
- `massive news [TICKER] [--limit N]` prints headlines as JSON in a pipe:
  `published_utc`, `publisher`, `title` (HTML entities decoded), `tickers`, `url`.
- `massive movers [--market crypto] [--all-types]` prints `{gainers, losers,
  excluded}` once in a pipe. Warrants, units, and rights are excluded by default.
- `massive chain UNDERLYING [--expiration D]` prints `{underlying, spot,
  timeframe, expiration, rows}` once in a pipe. Each row has `strike`, `call`,
  and `put`; each side has `price`, `source` (`quote mid`, `last trade`, `fmv`,
  `day close`), `iv`, `delta`, `oi`, `volume`.
- `massive chart A B C [RANGE]` with several symbols prints `{from, to,
  timespan, series}`; each point has `t`, `c`, and `pct` (change from the first close).
- `massive alert SYMBOL above|below|change-above|change-below VALUE
  [--timeout 30m]` blocks until the condition is true and prints one JSON
  object. Exit 0 when true, 1 at the timeout. Do not run it without --timeout.
- `massive backfill SYMBOL... [RANGE] --out FILE` writes bars for many symbols
  to one file and prints `{path, symbols, rows, empty}`. Run it again after a
  failure: finished symbols are not fetched again.
- `--every SECONDS` on any REST command runs it again until Ctrl-C.

## Doctor

`massive doctor` checks the install, config file, key, REST API, clock,
WebSocket, flat-file credentials, spec, and DuckDB. In a pipe it prints
`{"checks": [{"check", "status", "detail"}]}` with `status` `ok`, `warn`,
`fail`, or `skip`. It exits 1 when a check fails. Run it first when a command
fails for a reason that is not clear.

## Charts

`massive chart SYMBOL [RANGE]` takes `ytd`, a relative form (`5d`, `3m`, `1y`),
or a first day. In a pipe it prints `{symbol, timespan, multiplier, status,
bars}`. Each bar has `t` (epoch ms), `o`, `h`, `l`, `c`, `v`; a merged bar also
has `end_t` and `bars`. Use it for a quick price history across a range.
`--sma N` and `--ema N` (repeatable), `--rsi`, and `--macd` add fields to each
bar: `sma_N`, `ema_N`, `rsi_14`, `macd`, `macd_signal`, `macd_hist`. A field is
null when the bar has too little history before it. A merged bar gets the
values of its last bar.

## Quote board

`massive watch SYMBOL...` takes the REST symbol forms (`AAPL`,
`O:SPY271217C00700000`, `X:BTCUSD`, `C:EURUSD`, `I:SPX`). In a pipe it prints a
JSON array once and exits, in the order given: `symbol`, `name`, `type`,
`last`, `change`, `change_percent`, `high`, `low`, `volume`, `as_of` (epoch ms),
`source` (`trade`, `value`, `quote mid`, `session`, or `close`), `timeframe`
(`REAL-TIME` or `DELAYED`), and `market_status`. A symbol the API cannot price
has `error` (`NOT_ENTITLED`, `NOT_FOUND`) and `message` and no price. Use it to
check several symbols across markets in one call.

## WebSocket streams

```
massive ws <market> <channel> <SYMBOL...> [--feed real-time|delayed|business] [--count N] [--duration S]
```

Each event is one JSON object per line on stdout; status messages go to stderr.
Always pass `--count` or `--duration`, or the command runs until interrupted.
Both must be above 0. Ctrl-C or SIGTERM stops the stream and exits 130.
When the server refuses some of several subscriptions, a warning goes to
stderr and the others continue.
A closed stream reconnects and subscribes again, up to 5 consecutive failures;
`--no-reconnect` exits on the first one. A refused feed exits 4. Run
`massive plan` to see which feed a channel works on for this key.
`--forward URL` also POSTs each event as JSON to that http or https URL.
`massive ws replay FILE [--speed N] [--forward URL]` plays a recording back with
its original timing divided by `--speed`; `--speed 0` sends the events with no
waits.
`--out FILE` appends the events to a file (gzip for a `.gz` name) and prints
`{"path", "events"}` on stdout at the end.
`massive ws list` shows every channel; `massive ws describe <market> <channel>`
shows its event fields. Crypto and forex symbols use `FROM-TO` (`BTC-USD`).

## Flat files

```
massive files download <market> <dataset> --date D [--to D] [-d DIR] [--force]    # DIR/<S3 key>
massive files ls [PREFIX] [--recursive] [--max N]
massive files get <KEY> [-o PATH] [--force]
```

Flat files need `MASSIVE_S3_ACCESS_KEY_ID` and `MASSIVE_S3_SECRET_ACCESS_KEY`
(S3 credentials, not the API key). `ls` returns `{prefixes, objects, truncated}`;
`massive files datasets` gives each dataset's `s3_prefix`, for example
`us_stocks_sip/trades_v1/`. Files sit below it as `YYYY/MM/YYYY-MM-DD.csv.gz`.
`massive files describe <market> <dataset>` shows the CSV columns.
`files download` writes each file to DIR/<S3 key>, for example
`data/us_stocks_sip/day_aggs_v1/2025/11/2025-11-05.csv.gz`. It takes the same
date forms as REST, skips a file that exists with the listed size, and
continues an interrupted download. A day with no file (a closed market) is
left out of a range; a single day with no file exits 1.

## SQL over flat files

```
massive files query "<SQL>" --date D [--to D] [-o json|table|csv|ndjson]
```

Needs DuckDB (`pip install 'massive-cli[query]'`). A dataset is a table named
`<market>_<dataset>` with `-` as `_`: `stocks_day_aggregates`, `options_trades`,
`futures_trades_cme`. The command downloads the files of the date range to a
cache once. Each table has the CSV columns of `massive files describe`, plus
`file_date`. Prefer this to a download when the task needs an aggregate, a
filter, or a join over a day or more of data. `--date` is required when the SQL
names a dataset table. Trades and quotes files are several gigabytes per day,
so start with one day. Other SQL runs as is, for example
`select * from read_json('trades.ndjson')` over a recorded stream.

## MCP

`massive mcp` serves three tools over stdin and stdout: `search_commands`,
`describe_command`, and `run_command`. `run_command` runs the REST groups, `ws`,
`api`, `plan`, and `files datasets|describe|ls`. It refuses options that change
the host, the credentials, or a local path, and it caps `ws` at 1000 events and
60 seconds.

## Profiles

`massive --profile NAME ...` or `MASSIVE_PROFILE=NAME` uses the credentials
stored under that profile. `massive config list` shows the profiles and prints
no secret. An environment variable still wins over a stored value.

## Ticker formats

- Stocks: `AAPL`
- Options: `O:SPY251219C00650000`
- Crypto: `X:BTCUSD`
- Forex: `C:EURUSD`
- Indices: `I:SPX`

## Exit codes

`0` ok, `1` API/other error, `2` usage error (bad command or missing argument),
`3` rate limited, `4` auth or entitlement failure, `5` network error. Branch on
these rather than parsing stderr.

## Examples

```
massive stocks bars AAPL 1 day 2024-01-02 2024-01-31 --limit 5
massive stocks last-trade AAPL
massive stocks snapshot AAPL --fields ticker,todaysChangePerc
massive reference tickers --type CS --limit 5 --fields ticker,name -o table
massive economy yields --filter 'date.gte=2024-06-01' --limit 3
```

## Keeping current

`massive spec refresh` pulls the latest spec so new endpoints appear as
commands. `massive spec info` shows the active spec; `massive spec reset`
returns to the bundled snapshot.
