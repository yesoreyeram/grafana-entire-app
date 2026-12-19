package models

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

func TestRequestTimeout(t *testing.T) {
	cases := []struct {
		name    string
		seconds float64
		want    time.Duration
		wantErr bool
	}{
		{"unset uses the default", 0, DefaultTimeout, false},
		{"minimum", 1, time.Second, false},
		{"custom", 45, 45 * time.Second, false},
		{"maximum", 120, MaxTimeout, false},
		{"above maximum", 121, 0, true},
		{"negative", -5, 0, true},
		{"fraction", 2.5, 0, true},
		{"NaN", math.NaN(), 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&PluginSettings{Timeout: c.seconds}).RequestTimeout()
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got != c.want {
				t.Errorf("timeout = %v, want %v", got, c.want)
			}
		})
	}
}

func TestResponseLimit(t *testing.T) {
	cases := []struct {
		name    string
		mib     float64
		want    int64
		wantErr bool
	}{
		{"unset uses 20 MiB", 0, 20 << 20, false},
		{"lower limit", 5, 5 << 20, false},
		{"maximum", 20, 20 << 20, false},
		{"above maximum", 21, 0, true},
		{"negative", -1, 0, true},
		{"fraction", 0.5, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&PluginSettings{ResponseLimitMiB: c.mib}).ResponseLimit()
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got != c.want {
				t.Errorf("limit = %d, want %d", got, c.want)
			}
		})
	}
}

func TestRowLimit(t *testing.T) {
	cases := []struct {
		name    string
		rows    float64
		want    int64
		wantErr bool
	}{
		{"unset uses the default", 0, DefaultRowLimit, false},
		{"lower limit", 1, 1, false},
		{"maximum", MaxRowLimit, MaxRowLimit, false},
		{"above maximum", MaxRowLimit + 1, 0, true},
		{"negative", -5, 0, true},
		{"fraction", 10.5, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&PluginSettings{RowLimitSetting: c.rows}).RowLimit()
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got != c.want {
				t.Errorf("row limit = %d, want %d", got, c.want)
			}
		})
	}
}

func TestLoadPluginSettingsRejectsInvalidLimits(t *testing.T) {
	cases := map[string]string{
		`{"timeout":600}`:          "timeout must be a whole number of seconds from 1 to 120",
		`{"responseLimitMiB":100}`: "response limit must be a whole number of MiB from 1 to 20",
		`{"timeout":"30"}`:         "could not read datasource settings",
		`{"rowLimit":0.5}`:         "row limit must be a whole number of rows from 1 to 1000000",
	}
	for jsonData, want := range cases {
		t.Run(jsonData, func(t *testing.T) {
			_, err := LoadPluginSettings(backend.DataSourceInstanceSettings{JSONData: []byte(jsonData)})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want it to contain %q", err, want)
			}
		})
	}
}

func TestLoadPluginSettingsReadsLimits(t *testing.T) {
	s, err := LoadPluginSettings(backend.DataSourceInstanceSettings{JSONData: []byte(`{"timeout":60,"responseLimitMiB":2}`)})
	if err != nil {
		t.Fatal(err)
	}
	if s.Timeout != 60 || s.ResponseLimitMiB != 2 {
		t.Errorf("limits not read: %+v", s)
	}
}
