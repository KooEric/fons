package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/remote"
)

// Runner runs SQL fons wrote itself inside a remote source (remote.Conn).
type Runner interface {
	Run(ctx context.Context, q string) (*remote.Rows, error)
}

// Scan refuses a query whose plan estimates more rows read than the source's
// max_scan_rows. It asks the source for the plan (EXPLAIN), which runs nothing. When the
// estimate cannot be read, for example a table without statistics, the query is refused.
func Scan(ctx context.Context, c Runner, src config.Entry, q string) error {
	if src.Policy == nil || src.Policy.MaxScanRows <= 0 {
		return nil
	}
	limit := src.Policy.MaxScanRows
	q = strings.TrimRight(strings.TrimSpace(q), ";")
	var (
		est int64
		err error
	)
	switch src.Kind {
	case config.KindPresto:
		// PrestoDB's IO plan has no estimates; its text plan has one under each scan.
		var plan string
		if plan, err = explainText(ctx, c, "EXPLAIN "+q); err == nil {
			est, err = prestoEstimate(plan)
		}
	case config.KindTrino:
		var plan string
		if plan, err = explainText(ctx, c, "EXPLAIN (TYPE IO, FORMAT JSON) "+q); err == nil {
			est, err = ioEstimate(plan)
		}
	case config.KindRedshift:
		var plan string
		if plan, err = explainText(ctx, c, "EXPLAIN "+q); err == nil {
			est, err = pgEstimate(plan)
		}
	default:
		return fmt.Errorf("policy of source %s: max_scan_rows does not work on %s sources", src.Name, src.Kind)
	}
	if err != nil {
		return fmt.Errorf("policy of source %s: max_scan_rows is set and fons could not estimate the rows this query reads (%v); "+
			"query tables with statistics, or narrow the query", src.Name, err)
	}
	if est > limit {
		return fmt.Errorf("policy of source %s: this query would read about %d rows, over max_scan_rows %d; filter on a partition or aggregate less",
			src.Name, est, limit)
	}
	return nil
}

func explainText(ctx context.Context, c Runner, q string) (string, error) {
	rows, err := c.Run(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return "", err
		}
		switch s := v.(type) {
		case string:
			lines = append(lines, s)
		case []byte:
			lines = append(lines, string(s))
		default:
			lines = append(lines, fmt.Sprint(s))
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}

var nanRe = regexp.MustCompile(`\b(-?Infinity|NaN)\b`)

// ioEstimate sums the estimated rows of every table an EXPLAIN (TYPE IO, FORMAT JSON) plan reads.
func ioEstimate(plan string) (int64, error) {
	var doc struct {
		Inputs []struct {
			Table    any `json:"table"`
			Estimate *struct {
				OutputRowCount any `json:"outputRowCount"`
			} `json:"estimate"`
		} `json:"inputTableColumnInfos"`
	}
	// Trino writes unknown estimates as bare NaN, which JSON does not allow.
	if err := json.Unmarshal([]byte(nanRe.ReplaceAllString(plan, "null")), &doc); err != nil {
		return 0, fmt.Errorf("unreadable plan: %w", err)
	}
	var total float64
	for _, in := range doc.Inputs {
		if in.Estimate == nil {
			return 0, fmt.Errorf("no estimate for a table")
		}
		n, ok := number(in.Estimate.OutputRowCount)
		if !ok {
			return 0, fmt.Errorf("no row estimate for a table (missing statistics)")
		}
		total += n
	}
	if total > math.MaxInt64/2 {
		return math.MaxInt64 / 2, nil
	}
	return int64(total), nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

var (
	scanLineRe = regexp.MustCompile(`(?i)\bscan\b`)
	rowsRe     = regexp.MustCompile(`\brows=(\d+)`)
)

// pgEstimate sums rows= over the scan lines of a PostgreSQL-style text plan (Redshift).
func pgEstimate(plan string) (int64, error) {
	var total int64
	seen := false
	for _, line := range strings.Split(plan, "\n") {
		m := rowsRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen = true
		if !scanLineRe.MatchString(line) {
			continue
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, err
		}
		total += n
	}
	if !seen {
		return 0, fmt.Errorf("the plan has no row estimates")
	}
	return total, nil
}

var prestoRowsRe = regexp.MustCompile(`rows: ([0-9,]+|\?)`)

// prestoEstimate sums the first row estimate under every scan node of a PrestoDB text plan.
func prestoEstimate(plan string) (int64, error) {
	var total int64
	scans := 0
	pending := false
	for _, line := range strings.Split(plan, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "- ") {
			node := strings.TrimPrefix(t, "- ")
			pending = strings.HasPrefix(node, "TableScan") || strings.HasPrefix(node, "Scan")
			if pending {
				scans++
			}
			continue
		}
		if !pending || !strings.HasPrefix(t, "Estimates:") {
			continue
		}
		pending = false
		m := prestoRowsRe.FindStringSubmatch(t)
		if m == nil || m[1] == "?" {
			return 0, fmt.Errorf("no row estimate for a table (missing statistics)")
		}
		n, err := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
		if err != nil {
			return 0, err
		}
		total += n
	}
	if pending {
		return 0, fmt.Errorf("no row estimate for a table")
	}
	if scans == 0 && !strings.Contains(plan, "Estimates:") {
		return 0, fmt.Errorf("the plan has no row estimates")
	}
	return total, nil
}
