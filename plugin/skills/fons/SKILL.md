---
name: fons
description: Look at and query the person's registered data sources (CSV/Parquet files, Postgres, MySQL, SQLite, DuckDB, Redshift, Trino or Presto including Hive tables) read-only through the fons MCP tools. Use when they ask what is in a table, how many rows match, or to compare numbers across sources.
---

# fons

The fons MCP server exposes the sources in the person's `sources.yaml`, read-only.
The `fons` CLI must be installed and on PATH (`brew install KooEric/fons/fons`, the
install script in the README, or `go install github.com/KooEric/fons/cmd/fons@latest`).
If the tools are missing, say so and point to that; do not try to install it yourself.

## Steps

Every call adds its reply to the context, so use few calls.

1. `list_sources` to see names and kinds, unless you already know the source name. Remote
   kinds (`redshift`, `trino`, `presto`, `snowflake`, `spark`) are marked remote.
2. For a local source, `list_tables` with `columns=true` shows every table and its columns
   in one call. For a remote one, `list_tables` (with `schema` for a large catalog), then
   `describe` the tables you need, several comma-separated in one call. Prefer this to
   guessing column names.
3. `peek` a few rows only when the shape of the values matters.
4. `query` with one SELECT:
   - Local kinds and files: DuckDB SQL, tables named `<source>.<schema>.<table>`, file
     sources by `<source>`. One query can join several local sources.
   - Remote kinds: pass `source=<name>` and write that engine's SQL (Redshift, Trino or
     Presto) with `schema.table` names, no source prefix. A remote query cannot join a
     local source.
5. Aggregate in SQL instead of pulling rows; results are capped and sensitive-looking
   columns come back masked as `•••`. Say when a result was truncated or masked.
6. A reply starting `policy of source ...` is the person's rule (allowed tables, masked
   columns, scan limit). Follow it: pick allowed tables, select masked columns only as they
   are, filter on partitions. Do not try to get around it; tell the person what it blocked.

## Never

- Ask for or print credentials. Sources hold `${VAR}` references; fons reads them itself.
- Try to write, create or change anything: the tools refuse it and the person did not
  ask for it.
- Register new sources: that is the person's step (`fons add <name> <location>`).
