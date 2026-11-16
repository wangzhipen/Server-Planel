package duty

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

// Handover is the day's record: the three lists as they stand at the end
// of the period (the facts), and optionally a short opening the model
// wrote from those facts only.
type Handover struct {
	ID      string      `json:"id,omitempty"`
	From    time.Time   `json:"from"`
	To      time.Time   `json:"to"`
	Groups  []GroupView `json:"groups"`
	Streak  int         `json:"streak"`
	Summary string      `json:"summary,omitempty"`
	// SummaryDropped: the model's opening named a host or number not in
	// the facts and was left out.
	SummaryDropped bool `json:"summaryDropped,omitempty"`
	// Audit is the audit digest a company profile gets.
	Audit string `json:"audit,omitempty"`
	Text  string `json:"text"`
	Empty bool   `json:"empty"`
}

// HandoverConfig is when and how the handover goes out.
type HandoverConfig struct {
	Enabled bool
	Hour    int
	// SendEmpty sends "nothing needed you yesterday" on a quiet day.
	SendEmpty bool
}

// HandoverHooks connect the handover to the rest of the panel; each is
// optional.
type HandoverHooks struct {
	Config func(ctx context.Context) HandoverConfig
	// Narrate asks the model for an opening from the facts.
	Narrate func(ctx context.Context, facts string) (string, error)
	// AuditDigest sums up the audit log since a time (company profile).
	AuditDigest func(ctx context.Context, since time.Time) string
	// Save stores the handover as a report and returns its ID; Latest
	// returns the newest stored ones (their creation times).
	Save   func(ctx context.Context, handover Handover) (string, error)
	Latest func(ctx context.Context) ([]time.Time, error)
	// Push sends it to the brief's channels.
	Push func(title, text string) int
}

// BuildHandover works out the handover for the 24 hours up to now.
func (s *Service) BuildHandover(ctx context.Context, hooks HandoverHooks) Handover {
	now := s.now()
	s.Invalidate()
	feed, err := s.Feed(ctx, Viewer{UserID: "handover", Role: "admin"})
	if err != nil {
		log.Printf("duty: handover: %v", err)
	}
	out := Handover{From: now.Add(-24 * time.Hour), To: now, Groups: feed.Groups, Streak: feed.Streak}
	if out.Groups == nil {
		out.Groups = []GroupView{}
	}
	total := 0
	for _, group := range out.Groups {
		total += group.Total
	}
	out.Empty = total == 0
	facts := factsText(out)
	if hooks.Narrate != nil && !out.Empty {
		if summary, err := hooks.Narrate(ctx, facts); err == nil {
			summary = strings.TrimSpace(summary)
			if summary != "" && grounded(summary, facts) {
				out.Summary = clip(summary, 1200)
			} else if summary != "" {
				out.SummaryDropped = true
			}
		}
	}
	profile := ""
	if s.Profile != nil {
		profile = s.Profile(ctx)
	}
	if profile == "business" && hooks.AuditDigest != nil {
		out.Audit = hooks.AuditDigest(ctx, out.From)
	}
	out.Text = handoverText(out, s.location())
	return out
}

var groupNames = map[string][2]string{
	GroupDecide:   {"需要你决定", "Needs your decision"},
	GroupHandled:  {"已处理", "Handled for you"},
	GroupWatching: {"观察中", "Watching"},
}

// factsText is the list the model may draw on, and nothing else.
func factsText(handover Handover) string {
	lines := []string{}
	for _, group := range handover.Groups {
		lines = append(lines, fmt.Sprintf("%s (%d):", groupNames[group.Group][1], group.Total))
		for _, item := range group.Items {
			lines = append(lines, "- "+item.Title)
		}
	}
	return strings.Join(lines, "\n")
}

var (
	numberPattern = regexp.MustCompile(`\d+(?:\.\d+)?`)
	hostPattern   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9-]*(?:\.[A-Za-z0-9-]+)+|[A-Za-z]+[0-9]+[A-Za-z0-9-]*`)
)

// grounded reports whether every number and host-like name in the text
// is in the facts: a model that adds a host or a figure is not trusted.
func grounded(text, facts string) bool {
	lower := strings.ToLower(facts)
	numbers := map[string]bool{}
	for _, number := range numberPattern.FindAllString(facts, -1) {
		numbers[number] = true
	}
	for _, number := range numberPattern.FindAllString(text, -1) {
		if !numbers[number] {
			return false
		}
	}
	for _, name := range hostPattern.FindAllString(text, -1) {
		if !strings.Contains(lower, strings.ToLower(name)) {
			return false
		}
	}
	return true
}

// handoverText is the message: the opening, then each group.
func handoverText(handover Handover, location *time.Location) string {
	var b strings.Builder
	if handover.Empty {
		b.WriteString("昨天没有需要你处理的事。\nNothing needed you yesterday.")
	} else {
		if handover.Summary != "" {
			b.WriteString(handover.Summary + "\n\n")
		}
		for _, group := range handover.Groups {
			if group.Total == 0 {
				continue
			}
			name := groupNames[group.Group]
			fmt.Fprintf(&b, "【%s / %s】%d\n", name[0], name[1], group.Total)
			for index, item := range group.Items {
				if index == 10 {
					fmt.Fprintf(&b, "… 还有 %d 条 / %d more\n", group.Total-10, group.Total-10)
					break
				}
				b.WriteString("• " + item.Title + "\n")
			}
			b.WriteString("\n")
		}
	}
	if handover.Streak > 0 {
		fmt.Fprintf(&b, "\n已连续 %d 天无需你介入 / %d days without needing you", handover.Streak, handover.Streak)
	}
	if handover.Audit != "" {
		b.WriteString("\n\n审计摘要 / Audit digest\n" + handover.Audit)
	}
	fmt.Fprintf(&b, "\n\n%s – %s", handover.From.In(location).Format("01-02 15:04"), handover.To.In(location).Format("01-02 15:04"))
	return strings.TrimSpace(b.String())
}

// HandoverTitle is the message title.
func HandoverTitle(at time.Time, location *time.Location) string {
	return "交班记录 / Handover · " + at.In(location).Format("2006-01-02")
}

// RunHandover builds, stores and pushes the handover now.
func (s *Service) RunHandover(ctx context.Context, hooks HandoverHooks, push bool) (Handover, int, error) {
	handover := s.BuildHandover(ctx, hooks)
	if hooks.Save != nil {
		id, err := hooks.Save(ctx, handover)
		if err != nil {
			return handover, 0, err
		}
		handover.ID = id
	}
	sent := 0
	if push && hooks.Push != nil {
		config := HandoverConfig{Enabled: true, SendEmpty: true}
		if hooks.Config != nil {
			config = hooks.Config(ctx)
		}
		if !handover.Empty || config.SendEmpty {
			sent = hooks.Push(HandoverTitle(handover.To, s.location()), handover.Text)
		}
	}
	return handover, sent, nil
}

// due reports whether today's handover is owed: the hour has come and none
// was stored today.
func (s *Service) due(ctx context.Context, hooks HandoverHooks, now time.Time) bool {
	if hooks.Config == nil {
		return false
	}
	config := hooks.Config(ctx)
	local := now.In(s.location())
	if !config.Enabled || local.Hour() < config.Hour {
		return false
	}
	if hooks.Latest != nil {
		times, err := hooks.Latest(ctx)
		if err != nil {
			return false
		}
		for _, at := range times {
			stored := at.In(s.location())
			if stored.Year() == local.Year() && stored.YearDay() == local.YearDay() {
				return false
			}
		}
	}
	return true
}

// Start notes new "decide" items every few minutes (for the streak) and
// sends the daily handover at the brief's hour.
func (s *Service) Start(ctx context.Context, hooks HandoverHooks) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		minutes := 0
		for {
			if minutes%5 == 0 {
				s.Observe(ctx)
			}
			if s.due(ctx, hooks, s.now()) {
				if _, _, err := s.RunHandover(ctx, hooks, true); err != nil {
					log.Printf("duty: handover: %v", err)
				}
			}
			minutes++
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
