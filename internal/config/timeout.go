package config

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/bsreeram08/apigent/pkg/types"
)

// RequestTimeout loads the config and returns its [general] timeout, the
// default for requests without their own. A missing config file is normal
// and gives the built-in default; for a file or value that can't be used it
// returns 0 and an error.
func (l *Loader) RequestTimeout() (time.Duration, error) {
	cfg, err := l.Load()
	if errors.Is(err, fs.ErrNotExist) {
		cfg = DefaultConfig()
	} else if err != nil {
		return 0, err
	}
	d, err := types.ParseTimeout(cfg.General.Timeout)
	if err != nil {
		return 0, fmt.Errorf("config [general] timeout %q %w", cfg.General.Timeout, err)
	}
	return d, nil
}
