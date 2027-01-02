package sqlrun

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// MaxSeriesCells caps the size of a frame converted to wide time series, in
// cells (rows times fields). A long result with many distinct label values
// multiplies into a wide frame far larger than its rows (SQL-FR-06).
const MaxSeriesCells = 10_000_000

var (
	// ErrNoTimeColumn is a time_series query whose result has no time column.
	ErrNoTimeColumn = errors.New("format time_series needs a time column: select a timestamp or date column, for example with $__timeGroup(col, 5m)")
	// ErrNoValueColumn is a time_series query whose result has no value column.
	ErrNoValueColumn = errors.New("format time_series needs a numeric value column next to the time column")
	// ErrNullTime is a time_series result with a row whose time is NULL.
	ErrNullTime = errors.New("format time_series needs a time in every row: the time column has NULL values, filter them out")
	// ErrTooManySeries is a long result that would become too large a wide frame.
	ErrTooManySeries = fmt.Errorf("the result has too many series to convert to time_series (over %d cells): narrow the query or group by fewer columns", MaxSeriesCells)
)

// ToTimeSeries shapes a result for format time_series (SQL-FR-06), as
// Grafana's SQL datasources do: rows are sorted by the first time column;
// a long frame (with text or boolean columns) becomes a wide frame with one
// field per value column and combination of those columns, which become
// labels. Missing points are null. A wide frame keeps its fields. The frame's
// meta (notices, such as the row limit warning) is kept.
func ToTimeSeries(frame *data.Frame) (*data.Frame, error) {
	if frame.Rows() == 0 {
		return frame, nil
	}
	schema := frame.TimeSeriesSchema()
	if schema.Type == data.TimeSeriesTypeNot {
		if len(frame.TypeIndices(data.FieldTypeTime, data.FieldTypeNullableTime)) == 0 {
			return nil, ErrNoTimeColumn
		}
		return nil, ErrNoValueColumn
	}
	sorted, err := sortByTime(frame, schema.TimeIndex)
	if err != nil {
		return nil, err
	}
	if schema.Type != data.TimeSeriesTypeLong {
		return sorted, nil
	}
	wide, err := data.LongToWideWithLimit(sorted, &data.FillMissing{Mode: data.FillModeNull}, MaxSeriesCells)
	if errors.Is(err, data.ErrorWideFrameTooLarge) {
		return nil, ErrTooManySeries
	}
	if err != nil {
		return nil, fmt.Errorf("converting the result to time_series: %w", err)
	}
	return wide, nil
}

// sortByTime returns the frame with its rows in ascending order of the time
// field at index; rows with the same time keep their order. A frame already
// in order is returned as it is.
func sortByTime(frame *data.Frame, index int) (*data.Frame, error) {
	times, err := timesOf(frame.Fields[index])
	if err != nil {
		return nil, err
	}
	if sort.SliceIsSorted(times, func(i, j int) bool { return times[i].Before(times[j]) }) {
		return frame, nil
	}
	order := make([]int, len(times))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return times[order[i]].Before(times[order[j]]) })
	return reorder(frame, order), nil
}

// timesOf reads a time or nullable time field; a NULL time is an error.
func timesOf(f *data.Field) ([]time.Time, error) {
	times := make([]time.Time, f.Len())
	for i := range times {
		switch v := f.At(i).(type) {
		case time.Time:
			times[i] = v
		case *time.Time:
			if v == nil {
				return nil, ErrNullTime
			}
			times[i] = *v
		default:
			return nil, fmt.Errorf("field %q is not a time field", f.Name)
		}
	}
	return times, nil
}

// reorder copies the frame with its rows in the given order.
func reorder(frame *data.Frame, order []int) *data.Frame {
	out := data.NewFrame(frame.Name)
	out.RefID = frame.RefID
	out.Meta = frame.Meta
	for _, f := range frame.Fields {
		nf := data.NewFieldFromFieldType(f.Type(), len(order))
		nf.Name = f.Name
		nf.Labels = f.Labels
		nf.Config = f.Config
		for to, from := range order {
			nf.Set(to, f.At(from))
		}
		out.Fields = append(out.Fields, nf)
	}
	return out
}
