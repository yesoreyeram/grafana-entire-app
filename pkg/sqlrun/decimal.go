package sqlrun

import (
	"database/sql"
	"fmt"
	"reflect"
	"regexp"
	"strconv"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/data/sqlutil"
)

// decimalColumn names a database's decimal columns, by type name or by
// pattern. They are read as text and become numbers, so sums and averages can
// be graphed (as Grafana's SQL datasources do). Values beyond float64
// precision are rounded.
type decimalColumn struct {
	typeName  string
	typeRegex *regexp.Regexp
}

// decimalReader converts the text of a decimal to a nullable float64.
type decimalReader struct {
	// withhold says that a decimal, as the database wrote it, must become null
	// instead; nil withholds nothing.
	withhold func(decimal string) bool
}

// converters read the given columns.
func (r decimalReader) converters(columns []decimalColumn) []sqlutil.Converter {
	out := make([]sqlutil.Converter, 0, len(columns))
	for _, c := range columns {
		out = append(out, sqlutil.Converter{
			Name:           "decimal " + c.typeName,
			InputScanType:  reflect.TypeFor[sql.NullString](),
			InputTypeName:  c.typeName,
			InputTypeRegex: c.typeRegex,
			FrameConverter: sqlutil.FrameConverter{FieldType: data.FieldTypeNullableFloat64, ConverterFunc: r.toFloat},
		})
	}
	return out
}

func (r decimalReader) toFloat(in any) (any, error) {
	ns, ok := in.(*sql.NullString)
	if !ok {
		return nil, fmt.Errorf("decimal converter: unexpected input %T", in)
	}
	if !ns.Valid || (r.withhold != nil && r.withhold(ns.String)) {
		return (*float64)(nil), nil
	}
	f, err := strconv.ParseFloat(ns.String, 64)
	if err != nil {
		return nil, fmt.Errorf("could not read decimal %q: %w", ns.String, err)
	}
	return &f, nil
}
