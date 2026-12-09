#!/usr/bin/env python3
"""Copy shop.sqlite into Postgres schema `analytics` (timestamps/dates typed) to stand in for Redshift.
Usage: PGHOST=localhost PGUSER=bench PGPASSWORD=bench python3 load_pg.py shop.sqlite shop"""
import csv, os, sqlite3, subprocess, sys, tempfile
db, pgdb = sys.argv[1], sys.argv[2]
tmp = tempfile.mkdtemp()
con = sqlite3.connect(db)
ddl = ["DROP SCHEMA IF EXISTS analytics CASCADE;", "CREATE SCHEMA analytics;"]
tables = [r[0] for r in con.execute("select name from sqlite_master where type='table'")]
for t in tables:
    cols = con.execute(f"pragma table_info({t})").fetchall()
    defs = []
    for _, name, typ, *_ in cols:
        if name.endswith("_at"): pg = "timestamp"
        elif name.endswith("_on") or name.endswith("_date"): pg = "date"
        elif typ == "INTEGER": pg = "bigint"
        elif typ == "REAL": pg = "double precision"
        else: pg = "text"
        defs.append(f"{name} {pg}")
    ddl.append(f"CREATE TABLE analytics.{t} ({', '.join(defs)});")
env = os.environ
psql = ["psql", "-q", "-v", "ON_ERROR_STOP=1", pgdb]
subprocess.run(psql + ["-c", "\n".join(ddl)], check=True, env=env)
for t in tables:
    path = os.path.join(tmp, f"{t}.csv")
    with open(path, "w", newline="") as f:
        w = csv.writer(f)
        for row in con.execute(f"select * from {t}"):
            w.writerow(["" if v is None else v for v in row])
    subprocess.run(psql + ["-c", f"\\copy analytics.{t} from '{path}' csv null ''"], check=True, env=env)
    print(t, "ok")
subprocess.run(psql + ["-c", "ANALYZE;"], check=True, env=env)
# Redshift's catalog views that fons reads for a redshift:// source (as in .github/workflows/ci.yml).
subprocess.run(psql + ["-c", """
create or replace view public.svv_tables as select table_schema::text, table_name::text, table_type::text from information_schema.tables;
create or replace view public.svv_columns as select table_schema::text, table_name::text, column_name::text, data_type::text, is_nullable::text, ordinal_position from information_schema.columns;
"""], check=True, env=env)
