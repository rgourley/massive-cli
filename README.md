# massive-cli

[![Release](https://img.shields.io/github/v/release/rgourley/massive-cli)](https://github.com/rgourley/massive-cli/releases)
[![Tests](https://github.com/rgourley/massive-cli/actions/workflows/test.yml/badge.svg)](https://github.com/rgourley/massive-cli/actions/workflows/test.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

> **Unofficial.** This is an independent tool. Massive does not build, support,
> or endorse it. For help, open an issue in this repository, not with Massive
> support.

massive-cli is a command-line tool for the [Massive](https://massive.com)
market data API. It installs one command, `massive`, that gets stocks, options,
crypto, forex, indices, and futures data in your terminal. It is one file with
nothing else to install, and it starts in a few milliseconds.

People get readable tables, charts, and live screens. Scripts and AI coding
agents get JSON.

![A candlestick chart of AAPL with 50- and 200-day moving averages and RSI](docs/images/chart.png)

## Why a CLI

One command works for a person and for an AI agent. In a terminal you see
tables and charts. When a script or an agent runs the same command, it gets
JSON. Agents that can run shell commands, such as Claude Code, Codex, and
Cursor, already know how to use a command line, so they need no extra setup.
They can also pipe the results into `jq` or Python. A CLI adds nothing to an
agent's context until it runs, and `--fields` returns only the fields the agent
asked for, so agents read fewer tokens.

To check this, I asked an AI agent 18 market data questions, 3 times each
(54 answers), with Claude Sonnet in December 2026:

| How the agent got the data | Correct | Steps | Tokens read |
|---|---|---|---|
| This CLI, with its agent guide | 54 of 54 | 2 | 49,600 |
| This CLI, with no guide | 54 of 54 | 4 | 108,700 |
| Direct API calls with `curl` | 53 of 54 | 2 | 48,600 |

Steps and tokens are medians for each answer. With the guide, the agent got
every answer right in 2 steps, and read less than half the tokens it needed
without the guide. `massive agent install` adds the guide.

Compared with Massive's MCP server on the same questions, agents read about 44%
fewer tokens with this CLI and its guide. The CLI needs an AI tool that can run
terminal commands, such as Claude Code or Cursor. For chat apps that can't, such
as Claude Desktop or ChatGPT, use Massive's MCP server.

## Install

```
brew install rgourley/tap/massive                  # macOS and Linux
scoop bucket add massive https://github.com/rgourley/scoop-bucket
scoop install massive                              # Windows
```

You can also download a file for your system from the
[releases page](https://github.com/rgourley/massive-cli/releases), or run it
with Docker:

```
docker run --rm -e MASSIVE_API_KEY ghcr.io/rgourley/massive-cli quote AAPL
```

## Set up

You need a Massive API key. Get one at
[massive.com/dashboard/keys](https://massive.com/dashboard/keys).

```
massive config set          # saves your key in the system keychain
massive plan                # shows what your key can reach
```

Some data needs a paid Massive plan. A "not entitled" error means your plan
does not include that data. It is not a bug.

To complete commands with the Tab key, run `massive completion install`.

## Quick start

```
massive                               # search for a command: type "moving average"
massive find apple                    # find a ticker from a name, then pick what to do
massive quote AAPL NVDA X:BTCUSD      # one price line for each symbol
massive chart AAPL                    # a chart; the arrow keys change the range
massive watch AAPL NVDA               # a live price board
massive chain SPY                     # a live options chain
massive movers                        # today's top gainers and losers
massive news TSLA                     # the latest headlines
```

If you leave out a ticker, the command asks for it. If you mistype one, it
suggests the closest match.

## Screens

Type `massive` to search for a command, or pick a ready-to-run example:

![The command search box with examples](docs/images/palette.png)

A live price board for stocks, crypto, and forex:

![A live quote board](docs/images/watch.png)

A live options chain with implied volatility and delta:

![An options chain for SPY](docs/images/chain.png)

Find a ticker from a company name, then choose what to do with it:

![Ticker search results for apple](docs/images/find.png)

## Data commands

Each market has its own group, and the groups use the same command names:

```
massive stocks prev AAPL                       # yesterday's prices
massive stocks bars AAPL 1 day 30d today       # daily prices for the last 30 days
massive crypto bars X:BTCUSD 1 hour 2d today
massive stocks details NVDA                    # company details
massive stocks dividends AAPL
massive stocks financials income AAPL
massive stocks filings 10-k AAPL
massive options contracts --underlying-ticker SPY
massive economy yields                         # US Treasury yields
```

Not sure which command you need? Search for it:

```
massive api search short interest
```

Run `massive --help` for every group, and `--help` on any command for its
options and an example.

## Charts and indicators

```
massive chart AAPL 1y --sma 50 --sma 200      # moving averages over the price
massive chart NVDA 6m --rsi --macd            # RSI and MACD below the chart
massive chart AAPL MSFT NVDA 1y               # compare several stocks
```

While a chart is open, the left and right arrows change the range from 1 day to
5 years. `s`, `e`, `i`, and `m` turn the SMA, EMA, RSI, and MACD on and off.
`q` quits.

## Output for scripts

In a terminal you get tables. When you pipe the output, you get JSON, so `jq`
and scripts work without extra options.

```
massive stocks prev AAPL -o csv               # also: -o json, -o table, -o ndjson
massive stocks prev AAPL --fields c,v         # only the fields you need
massive stocks trades AAPL --all              # follow every page
massive stocks prev AAPL --as python          # show the request as Python code
massive get /v2/aggs/ticker/AAPL/prev         # call any API path directly
```

Tables round numbers for reading. JSON and CSV keep the exact values.

## Live streams and alerts

```
massive ws stocks trades AAPL --count 10      # stream live trades
massive alert AAPL above 350 --notify         # wait until the price goes above 350
massive backfill AAPL MSFT 5y --out bars.csv  # save years of prices to a file
```

## Flat files

Flat files are daily bulk files of trades, quotes, and prices. They use
separate S3 keys from your Massive dashboard.

```
massive config set-s3                         # saves your S3 keys
massive files ls stocks                       # list the stock files
massive files download stocks day-aggregates --date 2025-11-05
massive files query "select ticker, close from stocks_day_aggregates limit 5" --date 2025-11-05
```

`files query` runs SQL with DuckDB. Install it first: `brew install duckdb`.

## AI coding agents

An agent with a shell, such as Claude Code, Codex, or Cursor, can use the CLI
directly. Give it the guide:

```
massive agent install claude      # for Claude Code
massive agent install agents-md   # adds a short guide to ./AGENTS.md
```

For an AI tool that cannot run commands, use Massive's official MCP server,
[mcp_massive](https://github.com/massive-com/mcp_massive). This CLI also has a
small MCP mode, `massive mcp`, with the client config
`{"command": "massive", "args": ["mcp"]}`.

## If something goes wrong

```
massive doctor      # checks your setup, key, connection, and clock
```

Errors go to stderr with a clear message. Set `MASSIVE_ERROR_FORMAT=json` to get
them as JSON.

## For developers

```
go build -o massive ./cmd/massive     # build (Go 1.27 or later)
go test ./...                         # run the tests offline
```

The data commands come from Massive's OpenAPI spec, so new API endpoints become
commands without code changes. `massive spec refresh` loads the latest spec.

To release, push a tag such as `v0.1.0`. GitHub Actions builds the files for
macOS, Linux, and Windows, signs them, and publishes the release, Homebrew,
Scoop, and Docker. To check a download:

```
gh attestation verify massive_<version>_darwin_arm64.tar.gz --repo rgourley/massive-cli
```

Scripts can depend on the exit codes, the JSON error format, and the names of
the built-in commands. A change to any of them gets a new major version.

## License

MIT. See [LICENSE](LICENSE). Massive and the Massive name belong to
Massive.com, Inc., which does not build or support this tool.
