package types

import (
	"errors"
	"fmt"
	"time"
)

// ErrTimeout is returned by ParseTimeout for a value that is not a positive
// duration.
var ErrTimeout = errors.New("must be a positive duration, e.g. 5s")

// ParseTimeout parses a request timeout given by the user. Anything but a
// positive duration is ErrTimeout.
func ParseTimeout(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, ErrTimeout
	}
	return d, nil
}

// SavedTimeout is the request's own timeout, or 0 when it has none. A saved
// "0s" or negative value counts as none: older versions accepted it and
// used the default.
func (r *SavedRequest) SavedTimeout() (time.Duration, error) {
	if r.Timeout == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(r.Timeout)
	if err != nil {
		return 0, fmt.Errorf("invalid timeout format '%s': %w", r.Timeout, err)
	}
	return max(d, 0), nil
}
