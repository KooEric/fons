# fons plugin for Claude Code

This plugin lets Claude look at and query the data sources you registered with fons:
CSV and Parquet files, Postgres, MySQL, SQLite, DuckDB, Redshift, Trino (and Hive through
it), Presto, Snowflake and Spark. Claude can read and cannot change anything.

The plugin is one skill. It tells Claude how to use the five read-only fons tools
(`list_sources`, `list_tables`, `describe`, `peek`, `query`), how to follow your source
policies, and how to set fons up when the tools are missing.

## Setup

fons is a separate program. Install it with Homebrew, or see the other ways in the
[fons README](https://github.com/KooEric/fons#install):

```bash
brew install KooEric/fons/fons
fons version
```

Register a source and add fons as an MCP server:

```bash
fons add sales ./exports/sales.csv
claude mcp add --scope user fons -- fons mcp
```

Then add the plugin:

```text
/plugin marketplace add KooEric/fons
/plugin install fons@fons
```

If you skip the `claude mcp add` step, Claude notices the tools are missing, checks that
fons runs, and asks before adding the server for you.

Ask in your own words:

> sales 파일에서 지난달 지역별 매출 합계 보여 줘.
> How many orders in shop were refunded this week, by payment method?
> shop의 customers 테이블에 어떤 컬럼이 있어?

The fons marketplace also has `fons-mcp`, the same skill with the MCP server already
configured (`/plugin install fons-mcp@fons`). It needs `fons` on the PATH that Claude Code
sees.

## Where data goes

fons runs on your machine and connects only to the sources in your `sources.yaml`, and only
to the ones a query names. Rows travel from your source to fons, and from fons into the
conversation with Claude, where your Claude account's data settings apply.

- Columns whose names look personal or secret (email, phone, password, token, address, and
  similar) come back as `•••`. Per-source policies in `sources.yaml` can mask more columns,
  allow only some tables and cap rows or scanned rows.
- Results stop at 1,000 rows per call by default.
- fons never sends passwords or connection strings to Claude. A source refers to an
  environment variable for its password, and fons reads it itself.
- fons writes each tool call (client name, SQL, row count, time, outcome) to
  `~/.local/state/fons/audit.jsonl` on your machine. `fons log` shows it. Nothing leaves
  your machine from that file.
- The first Postgres, MySQL or SQLite query downloads a DuckDB extension from DuckDB's
  extension server. After that, fons makes no network calls of its own.

The plugin itself is a manifest and one Markdown skill. It stores nothing and runs nothing.
Limits and how they are enforced: [docs/mcp.md](https://github.com/KooEric/fons/blob/main/docs/mcp.md).
