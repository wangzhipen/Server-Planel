// Package processmetrics samples native process counters for isolated gates.
// Product servers do not import this package.
package processmetrics

type Snapshot struct{ RSS, ReadBytes, WriteBytes, CPUTimeNS uint64 }
