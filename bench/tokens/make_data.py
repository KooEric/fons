#!/usr/bin/env python3
"""Build the benchmark database: a made-up online shop in one SQLite file.

Deterministic (fixed seed), stdlib only. Usage: python3 make_data.py shop.sqlite
"""
import random, sqlite3, sys, datetime as dt, os

R = random.Random(20261209)
out = sys.argv[1] if len(sys.argv) > 1 else "shop.sqlite"
if os.path.exists(out):
    os.remove(out)
db = sqlite3.connect(out)
c = db.cursor()

COUNTRIES = [("KR", "Seoul", 0.30), ("KR", "Busan", 0.08), ("JP", "Tokyo", 0.15), ("JP", "Osaka", 0.05),
             ("US", "New York", 0.12), ("US", "Seattle", 0.06), ("DE", "Berlin", 0.08), ("GB", "London", 0.08),
             ("SG", "Singapore", 0.05), ("AU", "Sydney", 0.03)]
SEGMENTS = ["consumer", "consumer", "consumer", "small_business", "enterprise"]
CHANNELS = [("web", 0.45), ("ios", 0.25), ("android", 0.2), ("marketplace", 0.1)]
CATS = {"electronics": ["phones", "audio", "laptops", "accessories"], "home": ["kitchen", "furniture", "lighting"],
        "fashion": ["shoes", "outerwear", "bags"], "beauty": ["skincare", "makeup"], "sports": ["outdoor", "fitness"],
        "books": ["fiction", "business"], "toys": ["kids", "games"]}
BRANDS = ["Northwind", "Aurel", "Kestrel", "Mosaic", "Quill", "Tamarind", "Vela", "Juniper", "Halcyon", "Orbit",
          "Lumen", "Cobalt"]
FIRST = ["Min", "Ji", "Hana", "Yuki", "Kenji", "Emma", "Liam", "Noah", "Mia", "Lukas", "Sofia", "Arjun", "Wei", "Chloe"]
LAST = ["Kim", "Lee", "Park", "Sato", "Tanaka", "Smith", "Brown", "Muller", "Wilson", "Tan", "Nguyen", "Garcia"]

def pick(weighted):
    x, acc = R.random(), 0.0
    for item in weighted:
        acc += item[-1]
        if x <= acc:
            return item
    return weighted[-1]

def ts(d):
    return d.strftime("%Y-%m-%d %H:%M:%S")

START = dt.datetime(2024, 1, 1)
END = dt.datetime(2025, 12, 31)
SPAN = (END - START).total_seconds()

c.executescript("""
CREATE TABLE customers (id INTEGER PRIMARY KEY, email TEXT, full_name TEXT, phone TEXT, country TEXT, city TEXT,
  segment TEXT, marketing_opt_in INTEGER, signup_at TEXT, last_login_at TEXT, referral_code TEXT, notes TEXT);
CREATE TABLE products (id INTEGER PRIMARY KEY, sku TEXT, name TEXT, category TEXT, subcategory TEXT, brand TEXT,
  list_price REAL, unit_cost REAL, weight_kg REAL, is_active INTEGER, created_at TEXT, description TEXT);
CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER, status TEXT, channel TEXT, created_at TEXT,
  shipped_at TEXT, delivered_at TEXT, coupon_code TEXT, shipping_fee REAL, discount_total REAL, total_amount REAL,
  currency TEXT, shipping_address TEXT, user_agent TEXT);
CREATE TABLE order_items (id INTEGER PRIMARY KEY, order_id INTEGER, product_id INTEGER, quantity INTEGER,
  unit_price REAL, discount REAL);
CREATE TABLE refunds (id INTEGER PRIMARY KEY, order_id INTEGER, amount REAL, reason TEXT, created_at TEXT, approved_by TEXT);
CREATE TABLE web_events (id INTEGER PRIMARY KEY, session_id TEXT, customer_id INTEGER, event_type TEXT, page_url TEXT,
  referrer TEXT, user_agent TEXT, ip_address TEXT, properties TEXT, occurred_at TEXT);
CREATE TABLE inventory_snapshots (id INTEGER PRIMARY KEY, product_id INTEGER, warehouse TEXT, on_hand INTEGER,
  reserved INTEGER, snapshot_date TEXT);
CREATE TABLE support_tickets (id INTEGER PRIMARY KEY, customer_id INTEGER, order_id INTEGER, subject TEXT, body TEXT,
  priority TEXT, status TEXT, opened_at TEXT, closed_at TEXT);
CREATE TABLE marketing_campaigns (id INTEGER PRIMARY KEY, name TEXT, channel TEXT, budget REAL, started_on TEXT, ended_on TEXT);
CREATE TABLE campaign_attributions (id INTEGER PRIMARY KEY, campaign_id INTEGER, order_id INTEGER, weight REAL);
CREATE TABLE suppliers (id INTEGER PRIMARY KEY, name TEXT, country TEXT, contact_email TEXT, lead_time_days INTEGER);
CREATE TABLE schema_migrations (version TEXT, applied_at TEXT);
""")

customers = []
for i in range(1, 6001):
    co, city, _ = pick(COUNTRIES)
    fn, ln = R.choice(FIRST), R.choice(LAST)
    signup = START + dt.timedelta(seconds=R.random() * SPAN * 0.9)
    customers.append((i, f"{fn.lower()}.{ln.lower()}{i}@example.com", f"{fn} {ln}",
                      f"+{R.randint(10, 99)}-{R.randint(100, 999)}-{R.randint(1000, 9999)}", co, city,
                      R.choice(SEGMENTS), R.randint(0, 1), ts(signup),
                      ts(signup + dt.timedelta(days=R.randint(0, 300))), f"REF{R.randint(10000, 99999)}",
                      R.choice(["", "", "", "VIP - handle with care", "prefers email contact", "asked for invoice copies"])))
c.executemany("INSERT INTO customers VALUES (?,?,?,?,?,?,?,?,?,?,?,?)", customers)

products = []
pid = 0
for cat, subs in CATS.items():
    for sub in subs:
        for _ in range(25):
            pid += 1
            brand = R.choice(BRANDS)
            price = round(R.uniform(5, 400 if cat == "electronics" else 150), 2)
            margin = R.uniform(0.15, 0.6) + (0.1 if brand in ("Aurel", "Vela") else 0)
            products.append((pid, f"SKU-{pid:05d}", f"{brand} {sub[:-1] if sub.endswith('s') else sub} {R.randint(100, 999)}",
                             cat, sub, brand, price, round(price * (1 - min(margin, 0.8)), 2),
                             round(R.uniform(0.1, 12), 2), 1 if R.random() > 0.05 else 0,
                             ts(START - dt.timedelta(days=R.randint(1, 700))),
                             f"The {brand} {sub} you'll love. Durable, well reviewed, and shipped fast. Model {R.randint(1000, 9999)}."))
c.executemany("INSERT INTO products VALUES (?,?,?,?,?,?,?,?,?,?,?,?)", products)

orders, items, refunds, attribs = [], [], [], []
oid = iid = rid = aid = 0
UAS = ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.1 Safari/605.1.15",
       "Mozilla/5.0 (iPhone; CPU iPhone OS 17_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148",
       "Mozilla/5.0 (Linux; Android 14; SM-S918N) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"]
for cu in customers:
    signup = dt.datetime.strptime(cu[8], "%Y-%m-%d %H:%M:%S")
    n = min(int(R.expovariate(1 / 3.2)), 30)
    for _ in range(n):
        oid += 1
        created = signup + dt.timedelta(seconds=R.random() * (END - signup).total_seconds())
        if R.random() < 0.08:  # a bump in November (sales season)
            created = created.replace(month=11, day=min(created.day, 28))
            if created < signup:
                created = signup
        status = R.choices(["delivered", "shipped", "cancelled", "returned", "pending"], [78, 6, 8, 5, 3])[0]
        channel = pick(CHANNELS)[0]
        shipped = created + dt.timedelta(hours=R.randint(6, 72)) if status in ("delivered", "shipped", "returned") else None
        base_days = {"web": 3, "ios": 3, "android": 3, "marketplace": 6}[channel]
        delivered = shipped + dt.timedelta(days=base_days + R.random() * 3) if status in ("delivered", "returned") else None
        subtotal = 0.0
        for _ in range(R.randint(1, 4)):
            iid += 1
            p = R.choice(products)
            q = R.choices([1, 2, 3, 5], [70, 20, 7, 3])[0]
            disc = round(p[6] * R.choice([0, 0, 0, 0.1, 0.2]), 2)
            items.append((iid, oid, p[0], q, p[6], disc))
            subtotal += (p[6] - disc) * q
        fee = 0.0 if subtotal > 50 else 4.99
        coupon = R.choice([None, None, None, "WELCOME10", "BF2025", "VIP15"])
        disc_total = round(subtotal * 0.1, 2) if coupon else 0.0
        total = round(subtotal + fee - disc_total, 2)
        orders.append((oid, cu[0], status, channel, ts(created), ts(shipped) if shipped else None,
                       ts(delivered) if delivered else None, coupon, fee, disc_total, total, "USD",
                       f"{R.randint(1, 999)} Main St, {cu[5]}, {cu[4]}", R.choice(UAS)))
        if status == "returned" or (status == "delivered" and R.random() < (0.06 if cu[4] == "DE" else 0.025)):
            rid += 1
            refunds.append((rid, oid, total if status == "returned" else round(total * 0.5, 2),
                            R.choice(["damaged", "wrong item", "late delivery", "changed mind"]),
                            ts(created + dt.timedelta(days=R.randint(5, 30))), R.choice(["ops-bot", "jane", "tom"])))
        if R.random() < 0.3:
            aid += 1
            attribs.append((aid, R.randint(1, 12), oid, round(R.random(), 2)))
c.executemany("INSERT INTO orders VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)", orders)
c.executemany("INSERT INTO order_items VALUES (?,?,?,?,?,?)", items)
c.executemany("INSERT INTO refunds VALUES (?,?,?,?,?,?)", refunds)
c.executemany("INSERT INTO campaign_attributions VALUES (?,?,?,?)", attribs)

ev = []
for i in range(1, 120001):
    cid = R.randint(1, 6000) if R.random() < 0.6 else None
    t = START + dt.timedelta(seconds=R.random() * SPAN)
    et = R.choices(["page_view", "add_to_cart", "checkout", "search", "purchase"], [60, 15, 8, 12, 5])[0]
    ev.append((i, f"s{R.randint(1, 40000):06d}", cid, et, f"https://shop.example.com/{R.choice(['p', 'c', 'search'])}/{R.randint(1, 500)}",
               R.choice(["https://www.google.com/", "", "https://instagram.com/", "https://news.example.org/"]),
               R.choice(UAS), f"10.{R.randint(0, 255)}.{R.randint(0, 255)}.{R.randint(0, 255)}",
               f'{{"ab_bucket":"{R.choice("ABC")}","viewport":"{R.choice(["390x844", "1440x900"])}","q":"{R.choice(["", "shoes", "headphones", "lamp"])}"}}',
               ts(t)))
c.executemany("INSERT INTO web_events VALUES (?,?,?,?,?,?,?,?,?,?)", ev)

inv = []
k = 0
for d in range(0, 730, 30):
    day = (START + dt.timedelta(days=d)).strftime("%Y-%m-%d")
    for p in products:
        for w in ("ICN1", "NRT1"):
            k += 1
            inv.append((k, p[0], w, R.randint(0, 500), R.randint(0, 40), day))
c.executemany("INSERT INTO inventory_snapshots VALUES (?,?,?,?,?,?)", inv)

tk = []
for i in range(1, 3001):
    o = R.choice(orders)
    opened = dt.datetime.strptime(o[4], "%Y-%m-%d %H:%M:%S") + dt.timedelta(days=R.randint(1, 20))
    tk.append((i, o[1], o[0], R.choice(["Where is my order?", "Refund request", "Item damaged", "Change address"]),
               "Hello, I ordered recently and " + R.choice(["it has not arrived yet.", "the box was crushed.", "I need a different size.", "I was charged twice."]) + " Please help. Thanks!",
               R.choice(["low", "normal", "high"]), R.choice(["open", "closed", "closed", "closed"]), ts(opened),
               ts(opened + dt.timedelta(hours=R.randint(1, 200)))))
c.executemany("INSERT INTO support_tickets VALUES (?,?,?,?,?,?,?,?,?)", tk)

c.executemany("INSERT INTO marketing_campaigns VALUES (?,?,?,?,?,?)",
              [(i, f"Campaign {i}", R.choice(["search", "social", "email"]), R.randint(1, 50) * 1000.0,
                f"2025-{(i % 12) + 1:02d}-01", f"2025-{(i % 12) + 1:02d}-28") for i in range(1, 13)])
c.executemany("INSERT INTO suppliers VALUES (?,?,?,?,?)",
              [(i, f"Supplier {i}", R.choice(["CN", "KR", "VN", "DE"]), f"sales{i}@supplier.example", R.randint(3, 40)) for i in range(1, 41)])
c.executemany("INSERT INTO schema_migrations VALUES (?,?)", [(f"2024{i:04d}", "2024-01-01") for i in range(1, 60)])
db.commit()
for t in ("customers", "products", "orders", "order_items", "refunds", "web_events", "inventory_snapshots", "support_tickets"):
    print(t, c.execute(f"SELECT count(*) FROM {t}").fetchone()[0])
