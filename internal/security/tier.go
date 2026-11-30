package security

import (
	"math"
	"strings"
	"time"
)

// Tiers say what an open event asks of the user. Severity alone does not: a
// blocked attack and a sign-in from a new address are things that happened,
// while a missing security update stays until somebody acts.
const (
	TierMust   = "must"   // act now
	TierAdvice = "advice" // worth improving
	TierRecord = "record" // happened, nothing left to fix
)

const (
	// recordQuiet is how long a one-off event that is serious enough to look
	// at keeps asking for attention without happening again.
	recordQuiet = 3 * 24 * time.Hour
	// recordKeep is when a record nobody looked at closes by itself.
	recordKeep = 30 * 24 * time.Hour
)

// oneOff are the rules that report something that happened, rather than a
// state a later check sees again.
func oneOff(rule string) bool {
	switch rule {
	case "web.autoblock", "web.attack", "web.tamper", "ssh.failed_logins", "host.ssh.newip", "fail2ban.banned", "watch.file":
		return true
	}
	return strings.HasPrefix(rule, "panel.") || strings.HasPrefix(rule, "change.outside.")
}

// tierOf places an open event in a tier.
func tierOf(event Event, now time.Time) string {
	if event.Severity == Info {
		return TierRecord
	}
	if oneOff(event.Rule) {
		quiet := now.Sub(event.LastSeen) > recordQuiet
		// The daily comparison reports a watched change until it is accepted.
		if event.Severity.rank() < High.rank() || quiet && (event.Severity != Critical || event.Rule == "watch.file") {
			return TierRecord
		}
	}
	if event.Severity.rank() >= High.rank() {
		return TierMust
	}
	return TierAdvice
}

// tally counts the open events of one place. Records are counted apart: they
// neither need handling nor lower the score.
type tally struct {
	Open, Must, Advice, Records int
	Severity                    map[string]int
	rules                       map[string]map[string]int
}

func newTally() *tally {
	return &tally{Severity: map[string]int{}, rules: map[string]map[string]int{}}
}

func (t *tally) add(event Event, now time.Time) string {
	tier := tierOf(event, now)
	switch tier {
	case TierRecord:
		t.Records++
		return tier
	case TierMust:
		t.Must++
	default:
		t.Advice++
	}
	t.Open++
	severity := string(event.Severity)
	t.Severity[severity]++
	if t.rules[severity] == nil {
		t.rules[severity] = map[string]int{}
	}
	t.rules[severity][event.Rule]++
	return tier
}

// score counts problems, not rows: one problem seen in many places weighs
// less than twice one place, and every fix still raises the score.
func (t *tally) score() float64 {
	weights := map[string]float64{}
	for severity, rules := range t.rules {
		for _, n := range rules {
			weights[severity] += 1 + float64(n-1)/float64(n+8)
		}
	}
	return scoreWeights(weights)
}

func (t *tally) rounded() int { return int(math.Round(t.score())) }
