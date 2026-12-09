#!/usr/bin/env python3
"""TPC-H data and a dbt-style repository on it, for the scale benchmark.

  python3 make_tpch.py db tpch.sqlite [--sf 0.1]   # needs the duckdb Python package
  python3 make_tpch.py repo OUT_DIR N               # N model files, a git repository

The repository holds six models whose meaning a question needs (net revenue leaves out
returned items, a repeat buyer has 20+ orders, ...), written as a team would: some rules only
in a HAVING or a comment. Filler models up to N use the same words with the same rules, as a
consistent codebase would. Questions: questions_tpch.json."""
import os, random, shutil, sqlite3, subprocess, sys

MODELS = {
    "net_revenue": """-- Net revenue: discounted line price, leaving out returned items (l_returnflag = 'R').
create table finance.net_revenue_yearly as
select substr(o.o_orderdate, 1, 4) as year,
       sum(l.l_extendedprice * (1 - l.l_discount)) as net_revenue
from lineitem l
join orders o on o.o_orderkey = l.l_orderkey
where l.l_returnflag <> 'R'
group by 1;
""",
    "active_customers": """-- Active customer: at least one order in the last six months of data (since 1998-02-01).
create table marts.active_customers as
select distinct o.o_custkey
from orders o
where o.o_orderdate >= '1998-02-01';
""",
    "repeat_buyers": """-- Repeat buyer: twenty or more orders, any status.
create table marts.repeat_buyers as
select o.o_custkey, count(*) as orders
from orders o
group by o.o_custkey
having count(*) >= 20;
""",
    "late_delivery": """-- Late delivery: received after the committed date. Only lines shipped by truck or rail count;
-- air and mail have their own SLA.
create table ops.late_delivery_rate as
select substr(l.l_shipdate, 1, 4) as year,
       avg(case when l.l_receiptdate > l.l_commitdate then 1.0 else 0 end) as late_rate
from lineitem l
where l.l_shipmode in ('TRUCK', 'RAIL')
group by 1;
""",
    "nation_revenue": """-- Revenue by customer nation, on the net revenue rule (no returned items).
create table finance.nation_revenue as
select n.n_name as nation, substr(o.o_orderdate, 1, 4) as year,
       sum(l.l_extendedprice * (1 - l.l_discount)) as net_revenue
from lineitem l
join orders o on o.o_orderkey = l.l_orderkey
join customer c on c.c_custkey = o.o_custkey
join nation n on n.n_nationkey = c.c_nationkey
where l.l_returnflag <> 'R'
group by 1, 2;
""",
    "order_value": """-- Average order value counts fulfilled orders only (status F).
create table finance.order_value as
select avg(o.o_totalprice) as avg_order_value
from orders o
where o.o_orderstatus = 'F';
""",
}
SUBJECTS = {
    "orders": "select o.o_orderpriority, count(*) as orders\nfrom orders o\nwhere o.o_orderstatus = '{status}'\ngroup by 1",
    "revenue": "select substr(o.o_orderdate, 1, 7) as month, sum(l.l_extendedprice * (1 - l.l_discount)) as revenue\nfrom lineitem l\njoin orders o on o.o_orderkey = l.l_orderkey\nwhere l.l_returnflag <> 'R'\ngroup by 1",
    "customers": "select c.c_mktsegment, count(*) as customers\nfrom customer c\ngroup by 1",
    "parts": "select p.p_brand, avg(p.p_retailprice) as avg_price\nfrom part p\ngroup by 1",
    "suppliers": "select s.s_nationkey, sum(s.s_acctbal) as balance\nfrom supplier s\ngroup by 1",
    "shipments": "select l.l_shipmode, count(*) as lines\nfrom lineitem l\nwhere l.l_linestatus = '{line}'\ngroup by 1",
    "stock": "select ps.ps_partkey, sum(ps.ps_availqty) as available\nfrom partsupp ps\ngroup by 1",
}
GRAINS = ["daily", "weekly", "monthly", "by_nation", "by_segment", "by_brand", "by_priority", "snapshot"]
LAYERS = ["stg", "int", "fct", "dim", "rpt"]


def make_db(path, sf):
    import duckdb
    if os.path.exists(path):
        os.remove(path)
    duck, lite = duckdb.connect(), sqlite3.connect(path)
    duck.execute(f"call dbgen(sf={sf})")
    for (table,) in duck.execute("show tables").fetchall():
        kinds = {c: t for c, t in duck.execute(f"select column_name, data_type from information_schema.columns "
                                                 f"where table_name = '{table}'").fetchall()}
        cur = duck.execute(f"select * from {table}")  # after the lookup: one result at a time per connection
        cols = [d[0] for d in cur.description]
        decl = lambda t: "INTEGER" if "INT" in t else "REAL" if t.startswith(("DECIMAL", "DOUBLE", "FLOAT")) else "TEXT"
        lite.execute(f"create table {table} ({', '.join(c + ' ' + decl(kinds[c]) for c in cols)})")
        while True:
            rows = cur.fetchmany(50_000)
            if not rows:
                break
            rows = [[v.isoformat() if hasattr(v, "isoformat") else float(v) if type(v).__name__ == "Decimal" else v
                     for v in r] for r in rows]
            lite.executemany(f"insert into {table} values ({', '.join('?' * len(cols))})", rows)
        print(table, lite.execute(f"select count(*) from {table}").fetchone()[0])
    lite.commit()


def make_repo(out, n):
    if os.path.exists(out):
        shutil.rmtree(out)
    models = os.path.join(out, "models")
    os.makedirs(models)
    for name, sql in MODELS.items():
        open(os.path.join(models, name + ".sql"), "w").write(sql)
    rng, have, i = random.Random(7), len(MODELS), 0
    while have < n:
        subject, grain, layer = rng.choice(sorted(SUBJECTS)), rng.choice(GRAINS), rng.choice(LAYERS)
        name = f"{layer}_{subject}_{grain}_{i:03d}"
        body = SUBJECTS[subject].format(status=rng.choice("FOP"), line=rng.choice("FO"))
        sql = f"-- {subject} {grain.replace('_', ' ')} for the {layer} layer.\ncreate table {layer}.{name} as\n{body};\n"
        open(os.path.join(models, name + ".sql"), "w").write(sql)
        have, i = have + 1, i + 1
    git = ["git", "-C", out, "-c", "user.email=bench@example.com", "-c", "user.name=bench"]
    subprocess.run(["git", "init", "-q", out], check=True)
    subprocess.run(git + ["add", "."], check=True)
    subprocess.run(git + ["commit", "-qm", f"{n} models"], check=True)


if __name__ == "__main__":
    if sys.argv[1] == "db":
        make_db(sys.argv[2], float(sys.argv[4]) if len(sys.argv) > 4 else 0.1)
    else:
        make_repo(sys.argv[2], int(sys.argv[3]))
