package config

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Policy limits what may be read from one source. It is optional; a source without one
// behaves as before. Only people change it: fons and fons mcp read it and never write it.
type Policy struct {
	// Allow, when set, is the only tables that may be read: schema.table patterns where * and
	// ? match within one part (sales.*, marketing.orders, *.events). Trino and Presto may
	// add the catalog in front (hive.sales.*).
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	// Deny wins over Allow.
	Deny []string `yaml:"deny,omitempty" json:"deny,omitempty"`
	// Mask names columns to hide besides those fons masks by name (case does not matter).
	Mask []string `yaml:"mask,omitempty" json:"mask,omitempty"`
	// MaxRows caps the rows one query returns, below --max-rows when smaller.
	MaxRows int `yaml:"max_rows,omitempty" json:"max_rows,omitempty"`
	// MaxScanRows refuses a query whose plan estimates more rows read than this
	// (redshift, trino and presto, from EXPLAIN). An estimate that cannot be read refuses too.
	MaxScanRows int64 `yaml:"max_scan_rows,omitempty" json:"max_scan_rows,omitempty"`
}

// ScanGuardKinds are the kinds whose plans fons can read for max_scan_rows.
var ScanGuardKinds = []string{KindRedshift, KindTrino, KindPresto}

// Validate reports a policy fons cannot apply, so a typo never silently opens a source.
func (p *Policy) Validate(kind string) error {
	if p == nil {
		return nil
	}
	if kind == KindFiles && (len(p.Allow) > 0 || len(p.Deny) > 0) {
		return fmt.Errorf("policy: a files source is one table, so allow and deny do not apply; use mask and max_rows")
	}
	for _, list := range [][]string{p.Allow, p.Deny} {
		for _, pat := range list {
			if strings.TrimSpace(pat) == "" {
				return fmt.Errorf("policy: an empty table pattern")
			}
			for _, part := range strings.Split(strings.ToLower(pat), ".") {
				if part == "" {
					return fmt.Errorf("policy: %q has an empty part", pat)
				}
				if _, err := path.Match(part, ""); err != nil {
					return fmt.Errorf("policy: %q is not a valid pattern", pat)
				}
			}
		}
	}
	for _, c := range p.Mask {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("policy: an empty mask column")
		}
	}
	if p.MaxRows < 0 || p.MaxScanRows < 0 {
		return fmt.Errorf("policy: max_rows and max_scan_rows must be 0 or more")
	}
	if p.MaxScanRows > 0 && !slices.Contains(ScanGuardKinds, kind) {
		return fmt.Errorf("policy: max_scan_rows works on %s sources, not %s", strings.Join(ScanGuardKinds, ", "), kind)
	}
	return nil
}

// LimitsTables reports whether the policy restricts which tables may be read.
func (p *Policy) LimitsTables() bool { return p != nil && (len(p.Allow) > 0 || len(p.Deny) > 0) }

// CheckTable refuses a table (schema.table, or catalog.schema.table) the policy does not allow.
func (p *Policy) CheckTable(source, table string) error {
	if !p.LimitsTables() {
		return nil
	}
	for _, pat := range p.Deny {
		if MatchTable(pat, table) {
			return fmt.Errorf("policy of source %s: %s is denied (%s)", source, table, pat)
		}
	}
	if len(p.Allow) == 0 {
		return nil
	}
	for _, pat := range p.Allow {
		if MatchTable(pat, table) {
			return nil
		}
	}
	return fmt.Errorf("policy of source %s: %s is not in its allow list", source, table)
}

// MatchTable compares a pattern with a dotted table name from the right: sales.* matches
// sales.orders and hive.sales.orders. A pattern longer than the name matches only when its
// extra leading parts are *. Case does not matter.
func MatchTable(pattern, table string) bool {
	pp := strings.Split(strings.ToLower(pattern), ".")
	tp := strings.Split(strings.ToLower(table), ".")
	for i := 1; i <= len(pp); i++ {
		p := pp[len(pp)-i]
		if i > len(tp) {
			if p != "*" {
				return false
			}
			continue
		}
		if ok, _ := path.Match(p, tp[len(tp)-i]); !ok {
			return false
		}
	}
	return true
}

// MaskColumn reports whether the policy hides a column.
func (p *Policy) MaskColumn(col string) bool {
	if p == nil {
		return false
	}
	for _, c := range p.Mask {
		if strings.EqualFold(strings.TrimSpace(c), col) {
			return true
		}
	}
	return false
}

// RowCap is the smaller of a row limit and the policies' max_rows (0 = no limit).
func RowCap(limit int, srcs ...Entry) int {
	for _, s := range srcs {
		if s.Policy != nil && s.Policy.MaxRows > 0 && (limit <= 0 || s.Policy.MaxRows < limit) {
			limit = s.Policy.MaxRows
		}
	}
	return limit
}

// MaskColumns lists the policies' extra masked columns.
func MaskColumns(srcs ...Entry) []string {
	var out []string
	for _, s := range srcs {
		if s.Policy != nil {
			out = append(out, s.Policy.Mask...)
		}
	}
	return out
}

// Tighter combines a global policy with a project file's policy for the same source, so
// the result is never looser than the global one: deny and mask add up, the row limits take
// the smaller, and a global allow list stays (a project allow list applies only when the
// global policy has none).
func Tighter(global, project *Policy) *Policy {
	if global == nil {
		return project
	}
	out := *global
	out.Allow = slices.Clone(global.Allow)
	out.Deny = slices.Clone(global.Deny)
	out.Mask = slices.Clone(global.Mask)
	if project == nil {
		return &out
	}
	if len(out.Allow) == 0 {
		out.Allow = slices.Clone(project.Allow)
	}
	out.Deny = append(out.Deny, project.Deny...)
	out.Mask = append(out.Mask, project.Mask...)
	out.MaxRows = smallerLimit(out.MaxRows, project.MaxRows)
	out.MaxScanRows = smallerLimit(out.MaxScanRows, project.MaxScanRows)
	return &out
}

func smallerLimit[T int | int64](a, b T) T {
	if a == 0 || (b > 0 && b < a) {
		return b
	}
	return a
}
