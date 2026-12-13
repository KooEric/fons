// Command fons-spark is the Spark Connect plugin for fons. fons starts it for each query on
// a spark source; it is not meant to be run by hand. Keeping the Spark Connect client here
// keeps the fons binary small and quick to start.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/spark-connect-go/v40/spark/sql"

	"github.com/Meerkatia/fons/internal/plugin"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		fmt.Printf("fons-spark %s: the Spark Connect plugin for fons; fons runs it for you\n", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := plugin.ServeQuery(ctx, os.Stdin, os.Stdout, run); err != nil {
		os.Exit(2)
	}
}

// run opens a Spark Connect session and runs the (already checked) read-only SQL. The
// result comes back as Arrow; with max_rows set, the query is limited on the server so
// only that many rows travel.
func run(ctx context.Context, req plugin.Request) (plugin.Result, error) {
	spark, err := sql.NewSessionBuilder().Remote(req.DSN).Build(ctx)
	if err != nil {
		return nil, err
	}
	df, err := spark.Sql(ctx, req.SQL)
	if err != nil {
		_ = spark.Stop()
		return nil, err
	}
	if req.MaxRows > 0 {
		df = df.Limit(ctx, int32(min(req.MaxRows, 1<<31-1)))
	}
	tbl, err := df.ToArrow(ctx)
	if err != nil {
		_ = spark.Stop()
		return nil, err
	}
	r := &result{spark: spark, tbl: *tbl}
	for _, f := range r.tbl.Schema().Fields() {
		r.cols = append(r.cols, colType(f))
	}
	r.reader = array.NewTableReader(r.tbl, 4096)
	return r, nil
}

type result struct {
	spark  sql.SparkSession
	tbl    arrow.Table
	reader *array.TableReader
	cols   []plugin.ColType
	rec    arrow.RecordBatch
	i      int
}

func (r *result) Columns() []plugin.ColType { return r.cols }

func (r *result) Next() ([]any, bool, error) {
	for r.rec == nil || r.i >= int(r.rec.NumRows()) {
		if !r.reader.Next() {
			return nil, false, r.reader.Err()
		}
		r.rec, r.i = r.reader.RecordBatch(), 0
	}
	row := make([]any, r.rec.NumCols())
	for c := range row {
		row[c] = value(r.rec.Column(c), r.i)
	}
	r.i++
	return row, true, nil
}

func (r *result) Close() error {
	r.reader.Release()
	r.tbl.Release()
	return r.spark.Stop()
}

// colType names a column in the words fons' pull staging understands.
func colType(f arrow.Field) plugin.ColType {
	c := plugin.ColType{Name: f.Name, Type: "VARCHAR"}
	switch t := f.Type.(type) {
	case *arrow.Int8Type, *arrow.Int16Type, *arrow.Int32Type, *arrow.Int64Type:
		c.Type = "BIGINT"
	case *arrow.Float16Type, *arrow.Float32Type, *arrow.Float64Type:
		c.Type = "DOUBLE"
	case *arrow.BooleanType:
		c.Type = "BOOLEAN"
	case arrow.DecimalType:
		c.Type, c.Precision, c.Scale, c.HasSize = "DECIMAL", int64(t.GetPrecision()), int64(t.GetScale()), true
	case *arrow.Date32Type, *arrow.Date64Type:
		c.Type = "DATE"
	case *arrow.TimestampType:
		// Spark TIMESTAMP is an instant (Arrow carries a time zone); TIMESTAMP_NTZ is not.
		if t.TimeZone == "" {
			c.Type = "TIMESTAMP"
		} else {
			c.Type = "TIMESTAMPTZ"
		}
	}
	return c
}

// value turns one Arrow cell into a value plugin.wire can send: exact decimals and nested
// values as text, dates and timestamps as times.
func value(col arrow.Array, i int) any {
	if col.IsNull(i) {
		return nil
	}
	switch a := col.(type) {
	case *array.Int8:
		return int64(a.Value(i))
	case *array.Int16:
		return int64(a.Value(i))
	case *array.Int32:
		return int64(a.Value(i))
	case *array.Int64:
		return a.Value(i)
	case *array.Float32:
		return float64(a.Value(i))
	case *array.Float64:
		return a.Value(i)
	case *array.Boolean:
		return a.Value(i)
	case *array.String:
		return a.Value(i)
	case *array.LargeString:
		return a.Value(i)
	case *array.Binary:
		return a.Value(i)
	case *array.Decimal128:
		return a.Value(i).ToString(a.DataType().(*arrow.Decimal128Type).Scale)
	case *array.Decimal256:
		return a.Value(i).ToString(a.DataType().(*arrow.Decimal256Type).Scale)
	case *array.Date32:
		return a.Value(i).ToTime()
	case *array.Date64:
		return a.Value(i).ToTime()
	case *array.Timestamp:
		t := a.DataType().(*arrow.TimestampType)
		toTime, err := t.GetToTimeFunc()
		if err != nil {
			return a.ValueStr(i)
		}
		return toTime(a.Value(i))
	}
	// Lists, maps and structs: JSON text.
	if b, err := json.Marshal(col.GetOneForMarshal(i)); err == nil {
		return string(b)
	}
	return col.ValueStr(i)
}
