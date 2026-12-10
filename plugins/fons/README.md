# fons plugin for Claude Code

This plugin lets Claude look at and query the data sources you registered with fons:
CSV and Parquet files, Postgres, MySQL, SQLite, DuckDB, Redshift, Trino (and Hive through
it), Presto, Snowflake and Spark. Claude can read and cannot change anything.

It adds two things:

- the `fons` MCP server, started as `fons mcp`, with five read-only tools (`list_sources`,
  `list_tables`, `describe`, `peek`, `query`)
- a short skill that tells Claude which tool to call first and how to follow your source
  policies

## Install fons first

The plugin does not include the fons binary. Install it, then check that `fons` runs in the
shell you start Claude Code from:

```bash
brew install KooEric/fons/fons
# or
curl -fsSL https://raw.githubusercontent.com/KooEric/fons/main/install.sh | sh
fons version
```

Register at least one source:

```bash
fons add sales ./exports/sales.csv
fons add shop 'postgres://app:${SHOP_PG_PASSWORD}@db.internal/shop'
```

Then add the plugin:

```text
/plugin marketplace add KooEric/fons
/plugin install fons@fons
```

Ask in your own words:

> sales 파일에서 지난달 지역별 매출 합계 보여 줘.
> How many orders in shop were refunded this week, by payment method?
> shop의 customers 테이블에 어떤 컬럼이 있어?

If `/mcp` shows fons as failed, Claude Code could not find `fons` on its PATH. Put the
binary's folder on PATH, or replace the plugin with
`claude mcp add fons -- /absolute/path/to/fons mcp`.

## Where data goes

fons runs on your machine and connects only to the sources in your `sources.yaml`, and only
to the ones a query names. Rows travel from your source to fons, and from fons into the
conversation with Claude, where your Claude account's data settings apply.

- Columns whose names look personal or secret (email, phone, password, token, address, and
  similar) come back as `•••`. Per-source policies in `sources.yaml` can mask more columns,
  allow only some tables and cap rows or scanned rows.
- Results stop at 1,000 rows per call by default.
- fons never sends passwords or connection strings to Claude. Sources hold `${VAR}`
  references, and fons reads the environment itself.
- fons writes each tool call (client name, SQL, row count, time, outcome) to
  `~/.local/state/fons/audit.jsonl` on your machine. `fons log` shows it. Nothing leaves
  your machine from that file.
- The first Postgres, MySQL or SQLite query downloads a DuckDB extension from DuckDB's
  extension server. After that, fons makes no network calls of its own.

The plugin itself is a manifest, an MCP config and one Markdown skill. It stores nothing.
Limits and how they are enforced: [docs/mcp.md](https://github.com/KooEric/fons/blob/main/docs/mcp.md).
