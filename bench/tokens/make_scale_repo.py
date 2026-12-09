#!/usr/bin/env python3
"""A dbt-style repository with N models for the scale check: the real models of repo/, one
more whose meaning lives in a HAVING condition and a comment (repeat_buyers), and filler
models that use the same words (orders, revenue, customers), so a context that is cut off
or chosen badly shows.

  python3 make_scale_repo.py OUT_DIR 200
"""
import os, random, shutil, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPEAT = """-- Repeat buyer: a customer with at least three delivered orders, ever.
-- Returned and cancelled orders do not count toward the three.
create table marts.repeat_buyers as
select o.customer_id, count(*) as delivered_orders
from orders o
where o.status = 'delivered'
group by o.customer_id
having count(*) >= 3;
"""
SUBJECTS = ["orders", "revenue", "customers", "refunds", "items", "products", "tickets", "inventory"]
GRAINS = ["daily", "weekly", "monthly", "by_country", "by_channel", "by_brand", "by_category", "cohort"]
LAYERS = ["stg", "int", "fct", "dim", "rpt"]
BODIES = {
    "orders": "select date_trunc('day', cast(created_at as timestamp)) as day, count(*) as orders\nfrom orders\nwhere status = '{status}'\ngroup by 1",
    # Revenue fillers keep the repository's own rule (delivered orders), as a consistent
    # codebase would; a filler that redefined revenue would make the question ambiguous.
    "revenue": "select channel, sum(total_amount) as revenue\nfrom orders\nwhere status = 'delivered'\ngroup by 1",
    "customers": "select c.country, count(distinct o.customer_id) as customers\nfrom orders o\njoin customers c on c.id = o.customer_id\nwhere o.status = '{status}'\ngroup by 1",
    "refunds": "select r.order_id, sum(r.amount) as refunded\nfrom refunds r\ngroup by 1",
    "items": "select i.order_id, sum(i.quantity) as units\nfrom order_items i\ngroup by 1",
    "products": "select p.category, count(*) as products, avg(p.unit_cost) as avg_cost\nfrom products p\ngroup by 1",
    "tickets": "select t.category, count(*) as tickets\nfrom support_tickets t\ngroup by 1",
    "inventory": "select s.product_id, min(s.on_hand) as low_stock\nfrom inventory_snapshots s\ngroup by 1",
}


def main(out, n):
    if os.path.exists(out):
        shutil.rmtree(out)
    models = os.path.join(out, "models")
    shutil.copytree(os.path.join(HERE, "repo", "models"), models)
    open(os.path.join(models, "repeat_buyers.sql"), "w").write(REPEAT)
    rng = random.Random(7)
    have = len(os.listdir(models))
    i = 0
    while have < n:
        subject, grain, layer = rng.choice(SUBJECTS), rng.choice(GRAINS), rng.choice(LAYERS)
        name = f"{layer}_{subject}_{grain}_{i:03d}"
        body = BODIES[subject].format(status=rng.choice(["shipped", "pending", "delivered", "returned"]))
        sql = f"-- {subject} {grain.replace('_', ' ')} for the {layer} layer.\ncreate table {layer}.{name} as\n{body};\n"
        open(os.path.join(models, name + ".sql"), "w").write(sql)
        have, i = have + 1, i + 1
    git = ["git", "-C", out, "-c", "user.email=bench@example.com", "-c", "user.name=bench"]
    subprocess.run(["git", "init", "-q", out], check=True)
    subprocess.run(git + ["add", "."], check=True)
    subprocess.run(git + ["commit", "-qm", f"{n} models"], check=True)


if __name__ == "__main__":
    main(sys.argv[1], int(sys.argv[2]))
