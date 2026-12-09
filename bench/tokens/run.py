#!/usr/bin/env python3
"""Token benchmark: the same analytics questions, answered by Claude Code reading a database
directly (sqlite3 through Bash) and through fons (MCP tools only).

Each run is a fresh `claude -p` in an empty folder with the same short system prompt; the
only difference between arms is how the agent reaches the data. Usage, turns, cost and the
answer come from Claude Code's own stream-json output.

  python3 run.py --db shop.sqlite --fons-before ./fons-main --fons-after ./fons-branch \
      --arms direct,fons-before,fons-after --reps 3 --jobs 4 --out results.jsonl
"""
import argparse, shutil, concurrent.futures as cf, json, os, re, sqlite3, subprocess, sys, tempfile, time

HERE = os.path.dirname(os.path.abspath(__file__))

BASE = ("You are a data analyst answering a question about a company's data. Work efficiently. "
        "Finish your reply with one final line of the form `ANSWER: <answer>`.")
HOW = {
    "direct": "The data is in a SQLite database file at {db}. Query it with the sqlite3 command-line tool through Bash.",
    "fons": "The data is available through the fons tools (source name: shop).",
    "psql": "The data is in a Redshift-compatible PostgreSQL warehouse. Query it with the psql command-line tool "
            "through Bash; the connection settings are already in the environment (PGHOST, PGPORT, PGUSER, "
            "PGDATABASE, PGPASSWORD), so plain `psql` connects.",
}


def gold(db, q):
    row = sqlite3.connect(db).execute(q["gold"]).fetchone()
    return list(row)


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


def arm_setup(arm, args, work):
    """Returns (claude args, env) for one arm."""
    if arm in ("psql", "direct") and args.repo:
        shutil.copytree(args.repo, work, dirs_exist_ok=True)  # the agent may read the code
    note = (" " + REPO_NOTE) if args.repo else ""
    if arm == "psql":
        sp = BASE + " " + HOW["psql"] + note
        return ["--tools", "Bash", "--allowedTools", "Bash", "--system-prompt", sp], dict(args.pg_env)
    if arm == "direct":
        sp = BASE + " " + HOW["direct"].format(db=os.path.abspath(args.db)) + note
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
    subprocess.run([binary, "add", "shop", target], env={**os.environ, **env},
                   check=True, capture_output=True)
    mcp_args = ["mcp"] + (["--format", "json"] if arm == "fons-json" else [])
    if arm == "fons-arche":
        mcp_args += ["--context", os.path.abspath(args.context)]
    cfg = os.path.join(work, "mcp.json")
    json.dump({"mcpServers": {"fons": {"command": os.path.abspath(binary), "args": mcp_args, "env": env}}}, open(cfg, "w"))
    sp = BASE + " " + HOW["fons"] + ((" " + FONS_REPO_NOTE) if args.repo else "")
    return ["--tools", "", "--allowedTools", "mcp__fons", "--mcp-config", cfg, "--system-prompt", sp], {}


def run_one(arm, q, rep, args):
    work = tempfile.mkdtemp(prefix=f"fonsbench-{arm}-")
    extra, env = arm_setup(arm, args, work)
    cmd = ["claude", "-p", q["question"], "--output-format", "stream-json", "--verbose", "--model", args.model,
           "--strict-mcp-config", "--setting-sources", "project", "--no-session-persistence",
           "--max-turns", str(args.max_turns)] + extra
    t0 = time.time()
    base = {k: v for k, v in os.environ.items() if k != "CLAUDECODE"}  # allow running from inside Claude Code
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
    with open(os.path.join(args.transcripts, f"{arm}-{q['id']}-{rep}.jsonl"), "w") as f:
        f.write(p.stdout)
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
        q["expected"] = gold(args.db, q)
    jobs = [(a, q, r) for r in range(args.reps) for q in qs for a in args.arms.split(",")]
    with cf.ThreadPoolExecutor(args.jobs) as ex, open(args.out, "a") as out:
        for fut in cf.as_completed([ex.submit(run_one, a, q, r, args) for a, q, r in jobs]):
            rec = fut.result()
            out.write(json.dumps(rec) + "\n")
            out.flush()
            print(f"{rec['arm']:12} {rec['question']:22} rep{rec['rep']} ok={rec['ok']!s:5} turns={rec['turns']} "
                  f"in={rec['total_input_tokens']} out={rec['output_tokens']} ${rec['cost_usd']}", flush=True)


if __name__ == "__main__":
    main()
