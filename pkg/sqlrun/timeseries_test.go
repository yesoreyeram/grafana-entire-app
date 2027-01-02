package sqlrun

import (
	"errors"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

func at(minute int) time.Time { return time.Date(2026, 1, 1, 0, minute, 0, 0, time.UTC) }

func timePtr(t time.Time) *time.Time { return &t }

func floatPtr(f float64) *float64 { return &f }

func strPtr(s string) *string { return &s }

func TestToTimeSeriesErrors(t *testing.T) {
	cases := []struct {
		name  string
		frame *data.Frame
		want  error
	}{
		{"no time column", data.NewFrame("q", data.NewField("v", nil, []float64{1})), ErrNoTimeColumn},
		{"no value column", data.NewFrame("q",
			data.NewField("time", nil, []time.Time{at(0)}),
			data.NewField("host", nil, []string{"a"})), ErrNoValueColumn},
		{"null time", data.NewFrame("q",
			data.NewField("time", nil, []*time.Time{timePtr(at(0)), nil}),
			data.NewField("v", nil, []float64{1, 2})), ErrNullTime},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ToTimeSeries(c.frame); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestToTimeSeriesKeepsEmptyResults(t *testing.T) {
	frame := data.NewFrame("q", data.NewField("v", nil, []float64{}))
	got, err := ToTimeSeries(frame)
	if err != nil || got != frame {
		t.Errorf("got %v, %v; want the empty frame unchanged", got, err)
	}
}

// A wide result keeps its fields and is sorted by time.
func TestToTimeSeriesSortsWideFrames(t *testing.T) {
	frame := data.NewFrame("q",
		data.NewField("v", nil, []*float64{floatPtr(2), nil, floatPtr(1)}),
		data.NewField("time", nil, []time.Time{at(2), at(0), at(1)}),
	)
	got, err := ToTimeSeries(frame)
	if err != nil {
		t.Fatal(err)
	}
	wantTimes := []time.Time{at(0), at(1), at(2)}
	for i, want := range wantTimes {
		if got.Fields[1].At(i).(time.Time) != want {
			t.Errorf("row %d time = %v, want %v", i, got.Fields[1].At(i), want)
		}
	}
	if v := got.Fields[0].At(0).(*float64); v != nil {
		t.Errorf("row 0 value = %v, want the NULL that belonged to minute 0", *v)
	}
	if v, _ := got.Fields[0].ConcreteAt(2); v != 2.0 {
		t.Errorf("row 2 value = %v, want 2", v)
	}
	if got.Fields[0].Name != "v" || got.Fields[1].Name != "time" {
		t.Errorf("fields = %s, %s; want the original order", got.Fields[0].Name, got.Fields[1].Name)
	}
}

// A long result becomes one field per host, sorted first, with the row limit
// notice kept and missing points null.
func TestToTimeSeriesConvertsLongFrames(t *testing.T) {
	frame := data.NewFrame("q",
		data.NewField("time", nil, []time.Time{at(1), at(0), at(0), at(1), at(2)}),
		data.NewField("host", nil, []*string{strPtr("b"), strPtr("a"), strPtr("b"), strPtr("a"), strPtr("a")}),
		data.NewField("cpu", nil, []float64{4, 1, 3, 2, 5}),
	)
	frame.SetMeta(&data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityWarning, Text: "limited"}}})
	got, err := ToTimeSeries(frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Fields) != 3 || got.Rows() != 3 {
		t.Fatalf("got %d fields and %d rows, want time plus a and b over 3 times", len(got.Fields), got.Rows())
	}
	if got.Meta.Type != data.FrameTypeTimeSeriesWide || len(got.Meta.Notices) != 1 {
		t.Errorf("meta = %+v, want a wide time series with the notice", got.Meta)
	}
	series := map[string][]any{}
	for _, f := range got.Fields[1:] {
		for i := range f.Len() {
			v, ok := f.ConcreteAt(i)
			if !ok {
				v = nil // a missing point is null, not zero
			}
			series[f.Labels["host"]] = append(series[f.Labels["host"]], v)
		}
	}
	want := map[string][]any{"a": {1.0, 2.0, 5.0}, "b": {3.0, 4.0, nil}}
	for host, values := range want {
		for i, v := range values {
			if series[host][i] != v {
				t.Errorf("host %s = %v, want %v", host, series[host], values)
				break
			}
		}
	}
}

func TestToTimeSeriesCapsTheWideFrame(t *testing.T) {
	n := 4000 // 4000 times x 4000 hosts is far past the cell limit
	times := make([]time.Time, n)
	hosts := make([]string, n)
	values := make([]float64, n)
	for i := range n {
		times[i] = at(0).Add(time.Duration(i) * time.Second)
		hosts[i] = time.Duration(i).String()
	}
	frame := data.NewFrame("q", data.NewField("time", nil, times), data.NewField("host", nil, hosts), data.NewField("v", nil, values))
	if _, err := ToTimeSeries(frame); !errors.Is(err, ErrTooManySeries) {
		t.Errorf("err = %v, want ErrTooManySeries", err)
	}
}
