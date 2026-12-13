package main

import (
	"github.com/Meerkatia/fons/internal/config"
	"github.com/Meerkatia/fons/internal/guard"
	"github.com/Meerkatia/fons/internal/output"
)

// allowedRows passes on the rows of a table listing, leaving out the tables the source's
// policy does not allow, so fons tables lists what fons catalog and the list_tables tool list.
type allowedRows struct {
	output.Rows
	src             config.Entry
	catalog, schema string
	cols            []string
	cur             []any
	err             error
}

func hideDeniedRows(rows output.Rows, src config.Entry, catalog, schema string) (output.Rows, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if !src.Policy.LimitsTables() || !listsTables(src.Kind, cols) {
		return rows, nil
	}
	return &allowedRows{Rows: rows, src: src, catalog: catalog, schema: schema, cols: cols}, nil
}

func (r *allowedRows) Next() bool {
	for r.Rows.Next() {
		vals := make([]any, len(r.cols))
		ptrs := make([]any, len(r.cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Rows.Scan(ptrs...); err != nil {
			r.cur, r.err = nil, err
			return true // Scan reports the error to the caller
		}
		if r.allowed(vals) {
			r.cur = vals
			return true
		}
	}
	return false
}

func (r *allowedRows) allowed(row []any) bool {
	name, ok := guard.ListedName(r.src.Kind, r.catalog, r.schema, r.cols, row)
	return ok && guard.Table(r.src, name) == nil
}

// listsTables tells a table listing by its columns, before any row is read.
func listsTables(kind string, cols []string) bool {
	_, ok := guard.ListedName(kind, "", "", cols, []any{"s.t", "t"})
	return ok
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
