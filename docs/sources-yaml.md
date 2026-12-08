# sources.yaml, version 1

`sources.yaml` names every data source fons can use. It is a public format: other tools,
starting with [de-arsenal](https://github.com/KooEric/de-arsenal), read the same file so a
source added once works everywhere. The JSON Schema is [schema/sources.schema.json](../schema/sources.schema.json).

```yaml
version: 1
sources:
  shop:
    kind: postgres
    url: postgres://app:${SHOP_PG_PASSWORD}@db.internal:5432/shop
  sales:
    kind: files
    url: /Users/me/exports/*.xlsx
  lake:
    kind: files
    url: s3://my-bucket/events/
  wh:
    kind: redshift
    url: redshift://me:${RS_PASSWORD}@cluster.abc.ap-northeast-2.redshift.amazonaws.com:5439/dev
  hive:
    kind: trino
    url: trino://me:${TRINO_PASSWORD}@trino.internal/hive/default
```

## Where it lives

| File | Scope |
|---|---|
| `$FONS_HOME/sources.yaml`, else `$XDG_CONFIG_HOME/fons/sources.yaml`, else `~/.config/fons/sources.yaml` | global |
| `.fons/sources.yaml` in the working directory | project; a name here wins over the same name in the global file |

fons writes both files with mode `0600`.

## Rules every reader follows

1. **Names** match `^[a-z][a-z0-9_]{0,62}$` and are not `main`, `memory`, `system`, `temp`,
   `information_schema` or `pg_catalog`. A name is used unquoted in SQL: `shop.public.users`.
2. **Secrets are references.** `${VAR}` is replaced with the environment variable when the
   source is used, never when it is saved. An unset variable is an error, not an empty string.
   fons refuses to save a URL that holds a literal password.
3. **Read-only.** Readers attach databases read-only, and run remote queries in a
   `READ ONLY` transaction.
4. **Unknown `version` is an error.** A reader never guesses the format.
5. **Unknown `kind` is skipped until used.** A newer tool may add kinds. A reader keeps the
   other sources working and reports the unknown kind only when that source is used.

## Kinds

| kind | url | How fons reads it |
|---|---|---|
| `files` | a path or glob ending in `.csv`, `.tsv`, `.json`, `.jsonl`, `.ndjson`, `.parquet`, `.xlsx` (optionally `.gz`/`.zst`), or a folder ending in `/` (Parquet, recursive). `s3://`, `gs://`, `r2://`, `https://` work too | a view over DuckDB `read_csv` / `read_json` / `read_parquet` / `read_xlsx` |
| `postgres` | `postgres://user:${VAR}@host:port/db` | DuckDB `postgres` extension, `READ_ONLY` |
| `mysql` | `mysql://user:${VAR}@host:port/db` | DuckDB `mysql` extension, `READ_ONLY` |
| `sqlite` | a file path, or `sqlite:<path>` | DuckDB `sqlite` extension, `READ_ONLY` |
| `duckdb` | a `.duckdb` file path | `ATTACH ... (READ_ONLY)` |
| `redshift` | `redshift://user:${VAR}@host:5439/db`, optional `?sslmode=` (default `require`) | Postgres wire protocol (pgx, simple protocol); query runs inside Redshift |
| `trino` | `trino://user:${VAR}@host[:443]/catalog[/schema]`; `trino+http://` without TLS (port 8080) | Trino client; query runs inside Trino. Hive, Iceberg and Delta tables are reached through its catalogs |
| `presto` | `presto://user:${VAR}@host[:443]/catalog[/schema]`; `presto+http://` without TLS | PrestoDB client; query runs inside Presto |
| `snowflake` | `snowflake://user:${VAR}@account/database[/schema]?warehouse=WH&role=ROLE`; other gosnowflake DSN parameters (`authenticator`, ...) pass through | the `fons-snowflake` plugin; query runs inside Snowflake |
| `spark` | `spark://host[:15002][/database]`, also `sc://`; other Spark Connect parameters (`token=${VAR}`, `use_ssl=true`, `user_id`, ...) go in the query string | the `fons-spark` plugin (Spark Connect); query runs inside Spark |

`redshift`, `trino`, `presto`, `snowflake` and `spark` are **remote kinds**: the query is written in that engine's
SQL and runs there; only results come back. Each query must be one read-only statement and
runs in a `READ ONLY` transaction. Add `readonly_tx=false` to the URL only for a server that
refuses explicit transactions; the statement check still applies. Snowflake and Spark have no
read-only transaction, so there the statement check is the guard (the plugin runs it again):
connect with a role or token that can only read.

Heavy drivers live in **plugins**, separate `fons-<kind>` executables that fons starts per query
(found in `$FONS_PLUGIN_DIR`, next to fons, or on PATH), so fons itself stays small. Release
archives and Homebrew include them. Today: `fons-snowflake` and `fons-spark`.

Later versions add kinds (`bigquery`, `databricks`, ...) without changing these (see rule 5).
