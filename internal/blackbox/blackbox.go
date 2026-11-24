// Package blackbox is the Agent's black box (O2): the last half hour of
// per-second readings kept on the host, never uploaded on their own. When
// something goes wrong (an alert, an unclean reboot, the OOM killer, or a
// person asking) the window around it is sealed into a segment and sent to
// the panel, which keeps the last few per host.
package blackbox

import (
	"errors"
	"sort"
	"time"
)

// Reasons a segment is sealed.
const (
	ReasonAlert   = "alert"
	ReasonReboot  = "unclean_reboot"
	ReasonOOM     = "oom"
	ReasonManual  = "manual"
	ReasonUnknown = "other"
)

// Point columns: one reading per row, numbers only so a segment stays small.
const (
	ColTime     = iota // unix seconds
	ColCPU             // percent
	ColMemory          // percent
	ColMemUsed         // bytes
	ColSwapUsed        // bytes
	ColRead            // disk read, bytes per second
	ColWrite           // disk write, bytes per second
	ColReceive         // network receive, bytes per second
	ColTransmit        // network transmit, bytes per second
	ColLoad            // one-minute load
	Columns
)

// Proc is one process in a top list. Only the program name is kept, never
// its arguments, which often carry passwords and tokens.
type Proc struct {
	PID    int     `json:"i"`
	Name   string  `json:"n"`
	User   string  `json:"u,omitempty"`
	CPU    float64 `json:"c"`
	Memory float64 `json:"m"`
}

// Top is the busiest processes and the connection count at one moment,
// taken every ten seconds.
type Top struct {
	At          int64  `json:"t"`
	Procs       []Proc `json:"p"`
	Connections int    `json:"k"`
}

// Segment is one sealed window.
type Segment struct {
	Version  int         `json:"v"`
	Reason   string      `json:"reason"`
	Detail   string      `json:"detail,omitempty"`
	From     time.Time   `json:"from"`
	To       time.Time   `json:"to"`
	Interval int         `json:"interval"`
	Points   [][]float64 `json:"points"`
	Tops     []Top       `json:"tops"`
}

// Window sizes: the half hour before the moment and five minutes after.
const (
	Before = 30 * time.Minute
	After  = 5 * time.Minute
	// Keep is how much the recorder keeps on disk.
	Keep = Before + After + 5*time.Minute
	// MaxBytes caps the recorder's files.
	MaxBytes = 20 << 20
	// MaxSegmentPoints bounds an uploaded segment (35 minutes at one a
	// second, with room to spare).
	MaxSegmentPoints = 2400
	MaxSegmentTops   = 300
)

var ErrInvalid = errors.New("black box segment is invalid")

// ValidReason reports whether a reason is known.
func ValidReason(reason string) bool {
	switch reason {
	case ReasonAlert, ReasonReboot, ReasonOOM, ReasonManual, ReasonUnknown:
		return true
	}
	return false
}

// Check validates a segment received from an Agent and puts its rows in
// time order.
func (s *Segment) Check() error {
	if s == nil || !ValidReason(s.Reason) || s.From.IsZero() || !s.To.After(s.From) || s.To.Sub(s.From) > 2*time.Hour {
		return ErrInvalid
	}
	if len(s.Points) > MaxSegmentPoints || len(s.Tops) > MaxSegmentTops || len(s.Detail) > 500 {
		return ErrInvalid
	}
	for _, point := range s.Points {
		if len(point) != Columns {
			return ErrInvalid
		}
	}
	for _, top := range s.Tops {
		if len(top.Procs) > 20 {
			return ErrInvalid
		}
		for _, proc := range top.Procs {
			if len(proc.Name) > 128 || len(proc.User) > 64 {
				return ErrInvalid
			}
		}
	}
	sort.SliceStable(s.Points, func(i, j int) bool { return s.Points[i][ColTime] < s.Points[j][ColTime] })
	sort.SliceStable(s.Tops, func(i, j int) bool { return s.Tops[i].At < s.Tops[j].At })
	return nil
}
