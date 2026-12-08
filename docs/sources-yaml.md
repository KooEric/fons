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
3. **Read-only.** Readers attach databases read-only.
4. **Unknown `version` or `kind` is an error.** A reader never guesses.

## Kinds

| kind | url | How fons reads it |
|---|---|---|
| `files` | a path or glob ending in `.csv`, `.tsv`, `.json`, `.jsonl`, `.ndjson`, `.parquet`, `.xlsx` (optionally `.gz`/`.zst`), or a folder ending in `/` (Parquet, recursive). `s3://`, `gs://`, `r2://`, `https://` work too | a view over DuckDB `read_csv` / `read_json` / `read_parquet` / `read_xlsx` |
| `postgres` | `postgres://user:${VAR}@host:port/db` | DuckDB `postgres` extension, `READ_ONLY` |
| `mysql` | `mysql://user:${VAR}@host:port/db` | DuckDB `mysql` extension, `READ_ONLY` |
| `sqlite` | a file path, or `sqlite:<path>` | DuckDB `sqlite` extension, `READ_ONLY` |
| `duckdb` | a `.duckdb` file path | `ATTACH ... (READ_ONLY)` |

Later versions add kinds (`snowflake`, `bigquery`, `spark`, ...) without changing these.
