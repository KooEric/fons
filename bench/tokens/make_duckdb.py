#!/usr/bin/env python3
"""Copy the benchmark SQLite database into a DuckDB file (for libra, which reads DuckDB files
without extensions). Needs the duckdb Python package: uv run --with duckdb make_duckdb.py."""
import csv, os, sqlite3, sys, tempfile

import duckdb

src, dst = sys.argv[1], sys.argv[2]
if os.path.exists(dst):
    os.remove(dst)
lite, duck = sqlite3.connect(src), duckdb.connect(dst)
for (table,) in lite.execute("select name from sqlite_master where type='table'"):
    cur = lite.execute(f'select * from "{table}"')
    cols = [c[0] for c in cur.description]
    types = {r[1]: r[2] or "VARCHAR" for r in lite.execute(f'pragma table_info("{table}")')}
    duck.execute(f'create table "{table}" (' + ", ".join(f'"{c}" {types[c]}' for c in cols) + ")")
    with tempfile.NamedTemporaryFile("w", suffix=".csv", newline="", delete=False) as f:
        csv.writer(f).writerows(cur)
    duck.execute(f"copy \"{table}\" from '{f.name}' (header false, nullstr '')")
    os.remove(f.name)
    print(table, duck.execute(f'select count(*) from "{table}"').fetchone()[0])
