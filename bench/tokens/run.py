#!/usr/bin/env python3
"""Token benchmark: the same analytics questions, answered by Claude Code reading a database
directly (sqlite3 through Bash) and through fons (MCP tools only).

Each run is a fresh `claude -p` in an empty folder with the same short system prompt; the
only difference between arms is how the agent reaches the data. Usage, turns, cost and the
answer come from Claude Code's own stream-json output.

  python3 run.py --db shop.sqlite --fons-before ./fons-main --fons-after ./fons-branch \
      --arms direct,fons-before,fons-after --reps 3 --jobs 4 --out results.jsonl

Change questions (questions_verify.json): each run gets a git repository whose last commit
changes one model; the agent reports what the change does to the model's result. Arms:
direct (sqlite3 + git through Bash) and libra (libra diff on a fons source + arche runs;
Bash limited to libra, git and cat).

  python3 run.py --db shop.sqlite --questions questions_verify.json --repo repo \
      --arms direct,libra --fons-after ./fons --libra libra --duckdb shop.duckdb \
      --arche ../arche/skills/arche/scripts --reps 3 --out runs/verify.jsonl
"""
import argparse, shutil, concurrent.futures as cf, json, os, re, sqlite3, subprocess, sys, tempfile, time

HERE = os.path.dirname(os.path.abspath(__file__))

BASE = ("You are a data analyst answering a question about a company's data. Work efficiently. "
        "Finish your reply with one final line of the form `ANSWER: <answer>`.")
HOW = {
    "direct": "The data is in a SQLite database file at {db}. Query it with the sqlite3 command-line tool through Bash.",
    "fons": "The data is available through the fons tools (source name: {source}).",
    "psql": "The data is in a Redshift-compatible PostgreSQL warehouse. Query it with the psql command-line tool "
            "through Bash; the connection settings are already in the environment (PGHOST, PGPORT, PGUSER, "
            "PGDATABASE, PGPASSWORD), so plain `psql` connects.",
}


def gold(db, q):
    if "change" in q:
        return verify_gold(db, q)
    row = sqlite3.connect(db).execute(q["gold"]).fetchone()
    return list(row)


def model_query(sql):
    """The SELECT inside a `create table x as select ...` model file."""
    return re.sub(r"(?is)^.*?create\s+(?:table|view)\s+\S+\s+as\s+", "", sql).strip().rstrip(";")


def changed_sql(q, repo):
    old = open(os.path.join(repo, q["file"])).read()
    assert old.count(q["change"][0]) == 1, q["id"]
    return old, old.replace(q["change"][0], q["change"][1])


def verify_gold(db, q):
    """What the change does to the model's result, computed outside the agent's reach."""
    con = sqlite3.connect(db)
    old, new = changed_sql(q, q["_repo"])
    sides = []
    for sql in (old, new):
        cur = con.execute(model_query(sql))
        cols = [c[0] for c in cur.description]
        rows = [dict(zip(cols, r)) for r in cur.fetchall()]
        sides.append({tuple(r[k] for k in q["key"]): r for r in rows})
    b, a = sides
    m = q.get("metric")
    facts = {"rows_before": len(b), "rows_after": len(a)}
    if m:
        facts["metric_delta"] = round(sum(r[m] or 0 for r in a.values()) - sum(r[m] or 0 for r in b.values()), 2)
        facts["changed_rows"] = sum(1 for k in b.keys() & a.keys() if abs((b[k][m] or 0) - (a[k][m] or 0)) > 1e-6)
    return [facts[x] for x in q["ask"]]


def git(work, *a):
    subprocess.run(["git", "-c", "user.email=bench@example.com", "-c", "user.name=bench", *a],
                   cwd=work, check=True, capture_output=True)


def change_repo(q, repo, work):
    """A git repository in `work`: the base models, then one commit with the change."""
    shutil.copytree(repo, work, dirs_exist_ok=True)
    git(work, "init", "-q")
    git(work, "add", ".")
    git(work, "commit", "-qm", "Analytics models")
    _, new = changed_sql(q, repo)
    open(os.path.join(work, q["file"]), "w").write(new)
    git(work, "commit", "-qam", q["message"])


def arche_runs(q, args):
    """arche runs of the base and changed commit plus changes.json, made once per question."""
    out = os.path.join(args.arche_cache, q["id"])
    head, base = os.path.join(out, "head"), os.path.join(out, "base")
    if os.path.exists(os.path.join(head, "changes.json")):
        return head, base
    work = tempfile.mkdtemp(prefix="fonsbench-arche-")
    change_repo(q, args.repo, work)
    script = lambda name: os.path.join(args.arche, name)
    git(work, "checkout", "-q", "HEAD~1")
    subprocess.run([sys.executable, script("arche.py"), work, "--out", base], check=True, capture_output=True)
    git(work, "checkout", "-q", "-")
    subprocess.run([sys.executable, script("arche.py"), work, "--out", head, "--from", base], check=True, capture_output=True)
    subprocess.run([sys.executable, script("changes.py"), "--out", head, "--base", "HEAD~1", "--head", "HEAD",
                    "--base-out", base], cwd=work, check=True, capture_output=True)
    return head, base


def numbers(s):
    s = re.sub(r"(?<=\d),(?=\d{3}\b)", "", s)
    return [float(x) for x in re.findall(r"-?\d+(?:\.\d+)?", s)]


def score(answer, expected, tol):
    if answer is None:
        return False
    for want, t in zip(expected, tol):
        if t == "ids":
            ids = set(re.findall(r"\d+", answer))
            if not set(str(want).split(",")) <= ids:
                return False
        elif t is None:
            if str(want).lower() not in answer.lower():
                return False
        elif not any(abs(n - float(want)) <= t + 1e-9 for n in numbers(answer)):
            return False
    return True


REPO_NOTE = ("The company's analytics code, SQL models that define its metrics, is in the current folder. "
             "Answer with the company's definitions.")
FONS_REPO_NOTE = "Answer with the company's definitions."


VERIFY_NOTE = "The company's analytics code, SQL models, is in the current folder, a git repository."
LIBRA_HOW = ("The warehouse is the fons source `shop`. To see how a change to a model alters its result, use "
             "libra through Bash: `libra diff MODEL.sql --git REF --source shop --key COL [--key COL ...] "
             "--arche {head} --arche-base {base}` runs the model at REF and as it is now inside the warehouse "
             "and reports row counts, key checks, per-column totals and changed-row counts, and the code "
             "lines that likely caused them (from arche runs of both commits). Only aggregates come back.")


def verify_setup(arm, q, args, work):
    change_repo(q, args.repo, work)
    if arm == "direct":
        sp = BASE + " " + HOW["direct"].format(db=os.path.abspath(args.db)) + " " + VERIFY_NOTE
        return ["--tools", "Bash", "--allowedTools", "Bash", "--system-prompt", sp], {}
    assert arm == "libra", arm
    head, base = arche_runs(q, args)
    home = os.path.join(work, ".fons-home")
    os.makedirs(home, exist_ok=True)
    env = {"FONS_HOME": home, "XDG_STATE_HOME": os.path.join(work, ".state"),
           "PATH": os.path.dirname(os.path.abspath(args.libra)) + os.pathsep + os.environ["PATH"]}
    if not args.libra_sqlite:
        subprocess.run([args.fons_after, "add", "shop", os.path.abspath(args.duckdb)], env={**os.environ, **env},
                       check=True, capture_output=True)
    how = LIBRA_HOW.format(head=head, base=base)
    if args.libra_sqlite:
        # The models are SQLite SQL (a D1 app): libra runs them in SQLite itself.
        how = (how.replace("The warehouse is the fons source `shop`.", "The data is the SQLite file "
                           f"{os.path.abspath(args.db)}; its SQL is SQLite's.")
                  .replace("--source shop", f"--engine sqlite --database {os.path.abspath(args.db)}")
               + " A one-row summary model has no key: leave --key out and libra compares column totals.")
    sp = BASE + " " + VERIFY_NOTE + " " + how
    return ["--tools", "Bash", "--allowedTools", "Bash(libra:*),Bash(git:*),Bash(cat:*)",
            "--system-prompt", sp], env


def readonly_copy(db):
    """A read-only copy of db in a folder of its own, for one shell run. The shell agent can
    write wherever it likes; with the shared file it once saved views into it that later
    runs used, so each run gets a fresh copy it cannot change."""
    d = tempfile.mkdtemp(prefix="fonsbench-db-")
    path = os.path.join(d, os.path.basename(db))
    shutil.copyfile(db, path)
    os.chmod(path, 0o444)
    os.chmod(d, 0o555)
    return path


def arm_setup(arm, args, work, q=None):
    """Returns (claude args, env) for one arm."""
    if q is not None and "change" in q:
        return verify_setup(arm, q, args, work)
    if arm in ("psql", "direct") and args.repo:
        shutil.copytree(args.repo, work, dirs_exist_ok=True)  # the agent may read the code
    note = (" " + REPO_NOTE) if args.repo else ""
    if arm == "psql":
        sp = BASE + " " + HOW["psql"] + note
        return ["--tools", "Bash", "--allowedTools", "Bash", "--system-prompt", sp], dict(args.pg_env)
    if arm == "direct":
        sp = BASE + " " + HOW["direct"].format(db=readonly_copy(args.db)) + note
        return ["--tools", "Bash", "--allowedTools", "Bash", "--system-prompt", sp], {}
    binary = {"fons-before": args.fons_before, "fons-after": args.fons_after, "fons-json": args.fons_after,
              "fons-arche": args.fons_after}[arm]
    home = os.path.join(work, "fons-home")
    os.makedirs(home, exist_ok=True)
    env = {"FONS_HOME": home, "XDG_STATE_HOME": os.path.join(work, "state")}
    if args.pg:
        env["PGPASSWORD"] = args.pg_env["PGPASSWORD"]
        target = f"redshift://{args.pg_env['PGUSER']}:${{PGPASSWORD}}@{args.pg_env['PGHOST']}:{args.pg_env['PGPORT']}/{args.pg_env['PGDATABASE']}?sslmode=disable"
    else:
        target = os.path.abspath(args.db)
    subprocess.run([binary, "add", args.source, target], env={**os.environ, **env},
                   check=True, capture_output=True)
    if args.policy:
        add_policy(home, args.source, args.policy)
    mcp_args = ["mcp"] + (["--format", "json"] if arm == "fons-json" else [])
    if arm == "fons-arche":
        mcp_args += ["--context", os.path.abspath(args.context)]
    cfg = os.path.join(work, "mcp.json")
    json.dump({"mcpServers": {"fons": {"command": os.path.abspath(binary), "args": mcp_args, "env": env}}}, open(cfg, "w"))
    sp = BASE + " " + HOW["fons"].format(source=args.source) + ((" " + FONS_REPO_NOTE) if args.repo else "")
    return ["--tools", "", "--allowedTools", "mcp__fons", "--mcp-config", cfg, "--system-prompt", sp], {}


def add_policy(home, source, policy_file):
    """Puts a policy (a YAML mapping in policy_file) on the source in this run's sources.yaml."""
    import yaml
    path = os.path.join(home, "sources.yaml")
    doc = yaml.safe_load(open(path))
    doc["sources"][source]["policy"] = yaml.safe_load(open(policy_file))
    yaml.safe_dump(doc, open(path, "w"), sort_keys=False)


def audit_summary(work, binary):
    """What fons's audit record says this run read and refused (aggregates only)."""
    env = {**os.environ, "FONS_HOME": os.path.join(work, "fons-home"), "XDG_STATE_HOME": os.path.join(work, "state")}
    p = subprocess.run([binary, "log", "--since", "24h", "--json"], env=env, capture_output=True, text=True)
    rows = [json.loads(l) for l in p.stdout.splitlines() if l.startswith("{")]
    if not rows and p.stdout.strip().startswith("["):
        rows = json.loads(p.stdout)
    return rows


def run_session(arm, qs, rep, args):
    """--session: every question, one after another, in one Claude Code session (--resume), as a
    person asking several questions in a row would. The fixed cost (system prompt, tool
    definitions, fons instructions) is then paid once and read from the cache after."""
    work = tempfile.mkdtemp(prefix=f"fonsbench-{arm}-")
    extra, env = arm_setup(arm, args, work, qs[0])
    recs, session, spent = [], None, 0.0
    for i, q in enumerate(qs):
        rec, session = run_one(arm, q, rep, args, work=work, setup=(extra, env), resume=session, order=i)
        # A resumed session reports its cost so far; keep each question's own share.
        total = rec["cost_usd"] or 0.0
        rec["cost_usd"], spent = round(total - spent, 6), total
        recs.append(rec)
    return recs


def run_one(arm, q, rep, args, work=None, setup=None, resume=None, order=None):
    fresh = work is None
    if fresh:
        work = tempfile.mkdtemp(prefix=f"fonsbench-{arm}-")
    extra, env = setup or arm_setup(arm, args, work, q)
    cmd = ["claude", "-p", q["question"], "--output-format", "stream-json", "--verbose", "--model", args.model,
           "--strict-mcp-config", "--setting-sources", "project",
           "--max-turns", str(args.max_turns)] + extra
    if fresh:
        cmd.append("--no-session-persistence")
    if resume:
        cmd += ["--resume", resume]
    t0 = time.time()
    base = {k: v for k, v in os.environ.items() if k != "CLAUDECODE"}  # allow running from inside Claude Code
    if "PATH" in env:
        base["PATH"] = env["PATH"]
    if os.environ.get("BENCH_ANTHROPIC_KEY"):
        # Cloud sessions may not pass ANTHROPIC_API_KEY through; use a differently named var and
        # talk to the public API directly instead of the host's managed provider.
        # Inherited CLAUDE_CODE_* / session vars can route billing to the host session's org,
        # so start from a minimal environment.
        keep = ("PATH", "HOME", "LANG", "LC_ALL", "TERM", "TMPDIR", "HTTPS_PROXY", "https_proxy",
                "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy", "NODE_EXTRA_CA_CERTS",
                "SSL_CERT_FILE", "REQUESTS_CA_BUNDLE")
        base = {k: v for k, v in base.items() if k in keep}
        base["ANTHROPIC_API_KEY"] = os.environ["BENCH_ANTHROPIC_KEY"]
    p = subprocess.run(cmd, cwd=work, capture_output=True, text=True, env={**base, **env}, timeout=args.timeout)
    events = [json.loads(l) for l in p.stdout.splitlines() if l.startswith("{")]
    final = next((e for e in reversed(events) if e.get("type") == "result"), {})
    tool_chars, tool_calls = 0, 0
    for e in events:
        if e.get("type") == "user":
            for c in (e.get("message", {}).get("content") or []):
                if isinstance(c, dict) and c.get("type") == "tool_result":
                    tool_calls += 1
                    body = c.get("content")
                    tool_chars += len(body if isinstance(body, str) else json.dumps(body))
    u = final.get("usage", {})
    text = final.get("result") or ""
    ans = None
    for line in reversed(text.splitlines()):
        if "ANSWER:" in line:
            ans = line.split("ANSWER:", 1)[1].strip().strip("`*")
            break
    rec = {
        "arm": arm, "question": q["id"], "rep": rep, "model": args.model,
        "ok": score(ans, q["expected"], q["tol"]), "answer": ans, "expected": q["expected"],
        "turns": final.get("num_turns"), "tool_calls": tool_calls, "tool_result_chars": tool_chars,
        "input_tokens": u.get("input_tokens", 0), "cache_creation_input_tokens": u.get("cache_creation_input_tokens", 0),
        "cache_read_input_tokens": u.get("cache_read_input_tokens", 0), "output_tokens": u.get("output_tokens", 0),
        "cost_usd": final.get("total_cost_usd"), "seconds": round(time.time() - t0, 1),
        "api_seconds": round((final.get("duration_api_ms") or 0) / 1000, 1),
        "error": None if final else (p.stderr[-500:] or "no result"),
    }
    rec["total_input_tokens"] = rec["input_tokens"] + rec["cache_creation_input_tokens"] + rec["cache_read_input_tokens"]
    if arm.startswith("fons"):
        binary = args.fons_before if arm == "fons-before" else args.fons_after
        rec["audit"] = audit_summary(work, binary)
    with open(os.path.join(args.transcripts, f"{arm}-{q['id']}-{rep}.jsonl"), "w") as f:
        f.write(p.stdout)
    if not fresh:
        rec["session_order"] = order
        return rec, final.get("session_id")
    return rec


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--db", required=True)
    ap.add_argument("--fons-before")
    ap.add_argument("--fons-after")
    ap.add_argument("--arms", default="direct,fons-after")
    ap.add_argument("--only", default="", help="comma-separated question ids")
    ap.add_argument("--reps", type=int, default=3)
    ap.add_argument("--jobs", type=int, default=4)
    ap.add_argument("--model", default="sonnet")
    ap.add_argument("--max-turns", type=int, default=25)
    ap.add_argument("--timeout", type=int, default=600)
    ap.add_argument("--out", default="results.jsonl")
    ap.add_argument("--questions", default=os.path.join(HERE, "questions.json"))
    ap.add_argument("--repo", default="", help="analytics code the direct arms may read (cwd); see repo/")
    ap.add_argument("--context", default=os.path.join(HERE, "repo-fons-context.json"),
                    help="arche's fons-context.json for the fons-arche arm")
    ap.add_argument("--pg", default="", help="user:password@host/db of a Postgres copy of --db (from load_pg.py), "
                    "used as a Redshift stand-in: fons reads it as a redshift:// source; "
                    "adds the psql arm and points fons arms at it")
    ap.add_argument("--libra", default=shutil.which("libra") or "libra",
                    help="libra binary for the libra arm (change questions, questions_verify.json)")
    ap.add_argument("--duckdb", help="DuckDB copy of --db for the libra arm (make it with make_duckdb.py)")
    ap.add_argument("--libra-sqlite", action="store_true",
                    help="libra arm: run the models in SQLite itself (libra --engine sqlite --database --db)")
    ap.add_argument("--arche", default="", help="arche's skills/arche/scripts folder, for the libra arm")
    ap.add_argument("--source", default="shop", help="fons source name the fons arms use")
    ap.add_argument("--policy", default="", help="YAML file with a fons source policy for the fons arms")
    ap.add_argument("--arche-cache", default=os.path.join(tempfile.gettempdir(), "fonsbench-arche"))
    ap.add_argument("--session", action="store_true",
                    help="ask all questions in one session per arm and rep (--resume), not one session each")
    args = ap.parse_args()
    args.pg_env = {}
    if args.pg:
        cred, hostdb = args.pg.rsplit("@", 1)
        user, pw = cred.split(":", 1)
        hostport, dbname = hostdb.split("/", 1)
        host, _, port = hostport.partition(":")
        args.pg_env = {"PGHOST": host, "PGPORT": port or "5432", "PGUSER": user, "PGPASSWORD": pw, "PGDATABASE": dbname}
    args.transcripts = os.path.splitext(args.out)[0] + "-transcripts"
    os.makedirs(args.transcripts, exist_ok=True)
    qs = json.load(open(args.questions))
    if args.only:
        qs = [q for q in qs if q["id"] in args.only.split(",")]
    for q in qs:
        q["_repo"] = args.repo
        q["expected"] = gold(args.db, q)
        if "change" in q and "libra" in args.arms.split(","):
            arche_runs(q, args)  # once, before the runs start
    if args.session:
        futs = lambda ex: [ex.submit(run_session, a, qs, r, args)
                           for r in range(args.reps) for a in args.arms.split(",")]
    else:
        futs = lambda ex: [ex.submit(run_one, a, q, r, args)
                           for r in range(args.reps) for q in qs for a in args.arms.split(",")]
    with cf.ThreadPoolExecutor(args.jobs) as ex, open(args.out, "a") as out:
        for fut in cf.as_completed(futs(ex)):
            for rec in fut.result() if args.session else [fut.result()]:
                out.write(json.dumps(rec) + "\n")
                out.flush()
                print(f"{rec['arm']:12} {rec['question']:22} rep{rec['rep']} ok={rec['ok']!s:5} turns={rec['turns']} "
                      f"in={rec['total_input_tokens']} out={rec['output_tokens']} ${rec['cost_usd']}", flush=True)


if __name__ == "__main__":
    main()
