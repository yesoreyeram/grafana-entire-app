package models

import (
	"fmt"
	"math"
	"time"
)

// Request limits a connection can tune in jsonData (HTTP-NFR-01, HTTP-NFR-02).
const (
	// DefaultTimeout applies when a connection sets no timeout.
	DefaultTimeout = 30 * time.Second
	// MaxTimeout is the longest timeout a connection may set.
	MaxTimeout = 120 * time.Second
	// MaxResponseLimitMiB is the largest response, in MiB, a connection may accept; also the default.
	MaxResponseLimitMiB = 20
	// DefaultRowLimit is how many rows a sql query returns when the connection
	// sets no row limit (SQL-NFR-02).
	DefaultRowLimit = 100_000
	// MaxRowLimit is the largest row limit a sql connection may set.
	MaxRowLimit = 1_000_000
)

// RequestTimeout is how long one upstream request may take: jsonData.timeout
// in whole seconds, from 1 to 120; unset means DefaultTimeout.
func (s *PluginSettings) RequestTimeout() (time.Duration, error) {
	if s.Timeout == 0 {
		return DefaultTimeout, nil
	}
	maxSeconds := int64(MaxTimeout / time.Second)
	n, ok := wholeNumberIn(s.Timeout, 1, maxSeconds)
	if !ok {
		return 0, fmt.Errorf("timeout must be a whole number of seconds from 1 to %d, got %v", maxSeconds, s.Timeout)
	}
	return time.Duration(n) * time.Second, nil
}

// ResponseLimit is the largest upstream response body, in bytes, this
// connection reads: jsonData.responseLimitMiB from 1 to 20; unset means 20 MiB.
func (s *PluginSettings) ResponseLimit() (int64, error) {
	if s.ResponseLimitMiB == 0 {
		return MaxResponseLimitMiB << 20, nil
	}
	n, ok := wholeNumberIn(s.ResponseLimitMiB, 1, MaxResponseLimitMiB)
	if !ok {
		return 0, fmt.Errorf("response limit must be a whole number of MiB from 1 to %d, got %v", MaxResponseLimitMiB, s.ResponseLimitMiB)
	}
	return n << 20, nil
}

// RowLimit is how many rows a sql query returns at most: jsonData.rowLimit
// from 1 to 1 000 000; unset means DefaultRowLimit (SQL-NFR-02).
func (s *PluginSettings) RowLimit() (int64, error) {
	if s.RowLimitSetting == 0 {
		return DefaultRowLimit, nil
	}
	n, ok := wholeNumberIn(s.RowLimitSetting, 1, MaxRowLimit)
	if !ok {
		return 0, fmt.Errorf("row limit must be a whole number of rows from 1 to %d, got %v", MaxRowLimit, s.RowLimitSetting)
	}
	return n, nil
}

// validateLimits checks the tunable limits so a bad value fails Save & test
// instead of being silently replaced by a default.
func (s *PluginSettings) validateLimits() error {
	if _, err := s.RequestTimeout(); err != nil {
		return err
	}
	if _, err := s.ResponseLimit(); err != nil {
		return err
	}
	_, err := s.RowLimit()
	return err
}

// wholeNumberIn reports whether v is an integer within [lo, hi] and returns it.
func wholeNumberIn(v float64, lo, hi int64) (int64, bool) {
	if math.IsNaN(v) || v != math.Trunc(v) || v < float64(lo) || v > float64(hi) {
		return 0, false
	}
	return int64(v), true
}
