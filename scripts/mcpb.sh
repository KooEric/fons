#!/bin/sh
# Pack one platform's fons binary as an MCP Bundle (.mcpb): a zip with manifest.json and
# server/fons, which runs `fons mcp`, plus the driver plugins (fons-snowflake, fons-spark)
# found next to the binary. Used by the release workflow and the MCP Registry.
#   scripts/mcpb.sh 0.1.0 darwin arm64 ./fons   ->  fons_0.1.0_darwin_arm64.mcpb
set -eu
version="$1" os="$2" arch="$3" binary="$4"
out="fons_${version}_${os}_${arch}.mcpb"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/server"
cp "$binary" "$work/server/fons"
chmod 0755 "$work/server/fons"
# fons finds plugins in its own folder, so they go next to it.
for plugin in "$(dirname "$binary")"/fons-*; do
  [ -f "$plugin" ] && [ -x "$plugin" ] || continue
  cp "$plugin" "$work/server/"
  chmod 0755 "$work/server/$(basename "$plugin")"
done
cp LICENSE "$work/"

cat > "$work/manifest.json" <<JSON
{
  "manifest_version": "0.3",
  "name": "fons",
  "display_name": "fons",
  "version": "$version",
  "description": "Read-only SQL over the data sources you registered with fons: files, Postgres, MySQL, SQLite, DuckDB, Redshift, Trino, Presto, Snowflake and Spark.",
  "long_description": "fons gives an agent five read-only tools (list_sources, list_tables, describe, peek, query) over the sources in your fons sources.yaml. Only one read-only statement runs per call, sensitive-looking columns are masked, results are capped and secrets never appear in replies. Register sources first with the fons CLI (fons add).",
  "author": {"name": "KooEric", "url": "https://github.com/KooEric"},
  "repository": {"type": "git", "url": "https://github.com/Meerkatia/fons"},
  "homepage": "https://github.com/Meerkatia/fons",
  "documentation": "https://github.com/Meerkatia/fons/blob/main/docs/mcp.md",
  "license": "Apache-2.0",
  "keywords": ["sql", "duckdb", "postgres", "redshift", "trino", "hive", "snowflake", "spark", "data"],
  "server": {
    "type": "binary",
    "entry_point": "server/fons",
    "mcp_config": {
      "command": "\${__dirname}/server/fons",
      "args": ["mcp"],
      "env": {}
    }
  },
  "tools": [
    {"name": "list_sources", "description": "List registered data sources"},
    {"name": "list_tables", "description": "List tables of a source"},
    {"name": "describe", "description": "Columns and types of a table"},
    {"name": "peek", "description": "A few rows, sensitive columns masked"},
    {"name": "query", "description": "Run one read-only SELECT"}
  ],
  "compatibility": {"platforms": ["$( [ "$os" = darwin ] && echo darwin || echo linux )"]}
}
JSON
(cd "$work" && zip -qr - manifest.json server LICENSE) > "$out"
echo "$out"
