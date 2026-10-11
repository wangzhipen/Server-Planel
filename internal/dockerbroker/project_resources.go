package dockerbroker

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

var dockerResourceNumber = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]{1,2})?$`)

// Older Docker CLIs decode inspect numbers as float64 before formatting them.
// Accept their exponent spelling, but never fractional, unbounded or imprecise
// resource commitments. Unknown values remain a failed capacity observation.
func parseDockerResourceInteger(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if value, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if value < 0 || value >= 1<<53 {
			return 0, ErrDenied
		}
		return value, nil
	}
	if len(raw) > 64 || !dockerResourceNumber.MatchString(raw) {
		return 0, ErrDenied
	}
	value, ok := new(big.Rat).SetString(raw)
	if !ok || !value.IsInt() || !value.Num().IsInt64() || value.Sign() < 0 || value.Num().Int64() >= 1<<53 {
		return 0, ErrDenied
	}
	return value.Num().Int64(), nil
}
