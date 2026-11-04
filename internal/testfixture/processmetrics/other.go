//go:build !windows && !linux

package processmetrics

import (
	"fmt"
)

func Read() (Snapshot, error) {
	return Snapshot{}, fmt.Errorf("performance resource counters require Windows or Linux")
}
