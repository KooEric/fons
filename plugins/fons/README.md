# fons plugin for Claude Code

This plugin lets Claude look at and query the data sources you registered with fons:
CSV and Parquet files, Postgres, MySQL, SQLite, DuckDB, Redshift, Trino (and Hive through
it), Presto, Snowflake and Spark. Claude can read and cannot change anything.

The plugin is one skill. It tells Claude which fons commands to run (`fons ls`,
`fons tables`, `fons peek`, `fons sql`), how to keep the number of commands low, and how to
follow your source policies. Claude runs them in the shell, so the plugin needs Claude Code
with shell access.

## Setup

fons is a separate program. Install it with Homebrew, or see the other ways in the
[fons README](https://github.com/KooEric/fons#install), and register a source:

```bash
brew install KooEric/fons/fons
fons add sales ./exports/sales.csv
fons sql "select count(*) from sales"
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

If you would rather give Claude the fons MCP tools than shell commands, use the `fons-mcp`
plugin from the same repository instead.

## Where data goes

fons runs on your machine and connects only to the sources in your `sources.yaml`, and only
to the ones a query names. Rows travel from your source to fons, and from fons into the
conversation with Claude, where your Claude account's data settings apply.

- Columns whose names look personal or secret (email, phone, password, token, address, and
  similar) come back as `•••`. Per-source policies in `sources.yaml` can mask more columns,
  allow only some tables and cap rows or scanned rows.
- Results stop at 1,000 rows per query by default.
- fons never sends passwords or connection strings to Claude. A source refers to an
  environment variable for its password, and fons reads it itself.
- fons writes each query (CLI or MCP client, SQL, row count, time, outcome) to
  `~/.local/state/fons/audit.jsonl` on your machine. `fons log` shows it. Nothing leaves
  your machine from that file.
- The first Postgres, MySQL or SQLite query downloads a DuckDB extension from DuckDB's
  extension server. After that, fons makes no network calls of its own.

The plugin itself is a manifest and one Markdown skill. It stores nothing and runs nothing
on its own. Policies and masking: [docs/sources-yaml.md](https://github.com/KooEric/fons/blob/main/docs/sources-yaml.md#policy).
