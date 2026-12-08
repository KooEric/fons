package main

import (
	"strings"

	"github.com/KooEric/fons/internal/config"
	"github.com/KooEric/fons/internal/guard"
	"github.com/KooEric/fons/internal/output"
)

// allowedRows passes on the rows of a table listing whose first column is "table"
// (schema.table), leaving out the tables the source's policy does not allow, so fons
// tables lists what fons catalog and the list_tables tool list.
type allowedRows struct {
	output.Rows
	src             config.Entry
	catalog, schema string
	cols            int
	cur             []any
	err             error
}

func hideDeniedRows(rows output.Rows, src config.Entry, catalog, schema string) (output.Rows, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if !src.Policy.LimitsTables() || len(cols) == 0 || cols[0] != "table" {
		return rows, nil
	}
	return &allowedRows{Rows: rows, src: src, catalog: catalog, schema: schema, cols: len(cols)}, nil
}

func (r *allowedRows) Next() bool {
	for r.Rows.Next() {
		vals := make([]any, r.cols)
		ptrs := make([]any, r.cols)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Rows.Scan(ptrs...); err != nil {
			r.cur, r.err = nil, err
			return true // Scan reports the error to the caller
		}
		if r.allowed(vals[0]) {
			r.cur = vals
			return true
		}
	}
	return false
}

func (r *allowedRows) allowed(v any) bool {
	var name string
	switch t := v.(type) {
	case string:
		name = t
	case []byte:
		name = string(t)
	default:
		return false
	}
	if config.IsRemote(r.src.Kind) {
		name = guard.RemoteName(r.src.Kind, r.catalog, r.schema, strings.Split(name, "."))
	}
	return guard.Table(r.src, name) == nil
}

func (r *allowedRows) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	for i, d := range dest {
		if p, ok := d.(*any); ok && i < len(r.cur) {
			*p = r.cur[i]
		}
	}
	return nil
}
