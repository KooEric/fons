package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/guard"
	"github.com/Meerkatia/fons/internal/output"
	"github.com/Meerkatia/fons/internal/remote"
)

// remoteSource finds the source named by --on. A local source comes back with an empty
// kind, so the caller runs the query in DuckDB as usual.
func remoteSource(name string) (config.Entry, error) {
	src, err := config.Find(name)
	if err != nil {
		return config.Entry{}, fail(exitError, "%v", err)
	}
	if !config.IsRemote(src.Kind) {
		return config.Entry{}, nil
	}
	return src, nil
}

func openRemote(src config.Entry) (*remote.Conn, error) {
	c, err := remote.Open(src)
	if err != nil {
		return nil, fail(exitError, "%v", err)
	}
	return c, nil
}

// remoteFail hides secrets and picks the exit code: 2 for anything that kept the query from running.
func remoteFail(src config.Entry, err error) error {
	return fail(exitError, "%v", remote.Redact(err, src))
}

func testRemote(ctx context.Context, src config.Entry, w io.Writer) error {
	c, err := openRemote(src)
	if err != nil {
		return err
	}
	defer c.Close()
	start := time.Now()
	v, err := c.Ping(ctx)
	if err != nil {
		return fail(exitProblem, "%s: cannot connect: %v", src.Name, remote.Redact(err, src))
	}
	if len(v) > 60 {
		v = v[:60] + "…"
	}
	if v != "" {
		v = ", server " + v
	}
	fmt.Fprintf(w, "ok  %s (%s): connected, read-only%s, %d ms\n", src.Name, src.Kind, v, time.Since(start).Milliseconds())
	return nil
}

func tablesRemote(ctx context.Context, src config.Entry, parts []string, w io.Writer) error {
	c, err := openRemote(src)
	if err != nil {
		return err
	}
	defer c.Close()
	catalog, schema := "", ""
	switch {
	case len(parts) == 0:
		if src.Kind != config.KindRedshift {
			schema = c.Schema // a Hive metastore can hold thousands of schemas
		}
	case len(parts) == 1:
		schema = parts[0]
	case len(parts) == 2 && src.Kind != config.KindRedshift:
		catalog, schema = parts[0], parts[1]
	default:
		return fail(exitError, "usage: fons tables %s[.<schema>]", src.Name)
	}
	q, err := c.TablesSQL(catalog, schema)
	if err != nil {
		return fail(exitError, "%v", err)
	}
	rows, err := c.Run(ctx, q)
	if err != nil {
		return fail(exitProblem, "%s: %v", src.Name, remote.Redact(err, src))
	}
	defer rows.Close()
	if catalog == "" {
		catalog = c.Catalog
	}
	if schema == "" {
		schema = c.Schema
	}
	if cat, sch, ok := strings.Cut(schema, "."); ok && src.Kind == config.KindSpark && catalog == "" {
		catalog, schema = cat, sch
	}
	listed, err := hideDeniedRows(rows, src, catalog, schema)
	if err != nil {
		return fail(exitProblem, "%s: %v", src.Name, remote.Redact(err, src))
	}
	_, err = output.Print(w, listed, output.Options{Format: "table", NoMask: true})
	return err
}

func peekRemote(ctx context.Context, src config.Entry, parts []string, n int, noMask bool, w, stderr io.Writer) error {
	c, err := openRemote(src)
	if err != nil {
		return err
	}
	defer c.Close()
	t, err := c.ParseTable(parts)
	if err != nil {
		return fail(exitError, "%v", err)
	}
	if err := guard.Table(src, guard.RemoteName(src.Kind, t.Catalog, t.Schema, []string{t.Name})); err != nil {
		return fail(exitError, "%v", err)
	}
	rows, err := c.Run(ctx, remote.PeekSQL(t, n))
	if err != nil {
		return remoteFail(src, err)
	}
	defer rows.Close()
	res, err := output.Print(w, rows, policyOptions(output.Options{Format: "table", MaxRows: n, NoMask: noMask}, src))
	if err != nil {
		return remoteFail(src, err)
	}
	trailRows(res.Rows)
	noteMasked(stderr, res)
	return nil
}

func sqlRemote(ctx context.Context, src config.Entry, query string, opts output.Options, w, stderr io.Writer) error {
	c, err := openRemote(src)
	if err != nil {
		return err
	}
	defer c.Close()
	opts = policyOptions(opts, src)
	if opts.MaxRows > 0 {
		c.MaxRows = opts.MaxRows + 1 // one more, to tell that the result was cut
	}
	if err := guard.RemoteQuery(ctx, c, src, query); err != nil {
		return remoteFail(src, err)
	}
	rows, err := c.Query(ctx, query)
	if err != nil {
		return remoteFail(src, err)
	}
	defer rows.Close()
	res, err := output.Print(w, rows, opts)
	if err != nil {
		return remoteFail(src, err)
	}
	trailRows(res.Rows)
	noteMasked(stderr, res)
	if res.Truncated {
		fmt.Fprintf(stderr, "stopped at %d rows (--max-rows); use fons pull --on %s to save everything\n", res.Rows, src.Name)
	}
	return nil
}

func pullRemote(ctx context.Context, rf runFlags, src config.Entry, query, out, format string, w io.Writer) error {
	if strings.TrimSpace(query) == "" {
		return fail(exitError, "the query is empty")
	}
	c, err := openRemote(src)
	if err != nil {
		return err
	}
	defer c.Close()
	e, err := open(ctx, rf)
	if err != nil {
		return err
	}
	defer e.Close()
	start := time.Now()
	if err := guard.RemoteQuery(ctx, c, src, query); err != nil {
		return remoteFail(src, err)
	}
	rows, err := c.Query(ctx, query)
	if err != nil {
		return remoteFail(src, err)
	}
	defer rows.Close()
	if len(config.MaskColumns(src)) > 0 {
		cols, err := rows.Columns()
		if err != nil {
			return remoteFail(src, err)
		}
		if err := pullMasked(cols, src); err != nil {
			return err
		}
	}
	tmp := remote.PullTemp(out)
	n, err := remote.Pull(ctx, e, rows, tmp, format)
	if err != nil {
		os.Remove(tmp)
		return remoteFail(src, err)
	}
	if err := os.Rename(tmp, out); err != nil {
		return fail(exitError, "%v", err)
	}
	trailRows(int(n))
	fmt.Fprintf(w, "wrote %d rows from %s to %s in %.1fs\n", n, src.Name, out, time.Since(start).Seconds())
	return nil
}
