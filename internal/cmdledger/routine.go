package cmdledger

import "context"

// Routine commands (next-phase batch 2): a background engine's frequent
// read-only checks (security status, probes, cron log reads, size counts).
// They still go through both ledgers and are checked like any other command,
// but the log audit keeps one summary per host, engine and hour instead of a
// row each. Only the code that sends a command can say it only reads, so a
// caller marks its context; anything unmarked is recorded one by one.

type routineKey struct{}

// WithRoutine marks (on) or unmarks (off) the commands sent under ctx as
// routine read-only checks.
func WithRoutine(ctx context.Context, on bool) context.Context {
	return context.WithValue(ctx, routineKey{}, on)
}

// IsRoutine reports whether commands sent under ctx are routine checks.
func IsRoutine(ctx context.Context) bool {
	on, _ := ctx.Value(routineKey{}).(bool)
	return on
}
