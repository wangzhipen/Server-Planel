// Package remedy turns an alert into something to do about it: the AI's
// analysis of it, similar cases from the knowledge base and the runbooks
// that fit it. A runbook started from the alert runs as a task; once it
// finishes, the alert is watched for a while, and a fix after which the
// alert cleared goes into the knowledge base as a confirmed case.
package remedy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/textmatch"
)

var (
	ErrInvalid  = errors.New("invalid remediation")
	ErrConflict = errors.New("remediation conflict")
)

// Runbook is a runbook that fits an alert. Steps are the executable ones;
// a runbook without any is a written procedure only.
type Runbook struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Procedure   string         `json:"procedure,omitempty"`
	Steps       []runbook.Step `json:"steps"`
	Score       float64        `json:"score"`
	// Builtin: one of the panel's own runbooks; Category its autonomy
	// setting.
	Builtin  bool   `json:"builtin,omitempty"`
	Category string `json:"category,omitempty"`
}

// Analysis is the AI's automatic analysis of the alert.
type Analysis struct {
	ID        string    `json:"id"`
	Summary   string    `json:"summary,omitempty"`
	Content   string    `json:"content"`
	Status    string    `json:"status"`
	Feedback  string    `json:"feedback,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Suggestions is everything the alert center offers for one alert.
type Suggestions struct {
	Analysis  *Analysis            `json:"analysis,omitempty"`
	Knowledge []aiops.KnowledgeHit `json:"knowledge"`
	Runbooks  []Runbook            `json:"runbooks"`
}

type Service struct {
	Hub       *alerthub.Hub
	Runbooks  func(ctx context.Context) []ai.Runbook
	Reports   func(ctx context.Context, kind string, limit int) ([]ai.Report, error)
	Knowledge *aiops.KnowledgeStore
	Runner    interface {
		Start(ctx context.Context, user hosts.User, name, hostID string, steps []runbook.Step) (taskcenter.Task, error)
	}
	// K8s runs the built-in K8s fixes (design KC2) as tasks of their own.
	K8s interface {
		Start(ctx context.Context, user hosts.User, name, action string, event alerthub.Event) (taskcenter.Task, error)
	}
	Tasks interface {
		Get(ctx context.Context, userID, role, id string) (taskcenter.Task, error)
	}
	// Autonomy reads which fixes the panel may run by itself, and where.
	Autonomy func(ctx context.Context) Autonomy
	// Hold says why the panel must not fix a host by itself right now
	// (isolated, AI access not "full"); empty when it may.
	Hold func(ctx context.Context, hostID string) string
	// Poll is how often a run and then the alert are checked (default 15s);
	// VerifyFor how long the alert may take to clear after the run
	// (default 10 minutes).
	Poll      time.Duration
	VerifyFor time.Duration
	Now       func() time.Time
	// Record keeps the track record (trust ladder); the cooldowns and the
	// hourly limit are read from it so a restart does not reset them.
	Record TrackStore
	// SetMode changes one category's mode (and, when hosts is not nil, the
	// hosts it runs on by itself) in the autonomy settings.
	SetMode func(ctx context.Context, category, mode string, hosts []string) error
	// Audit records the panel's own ladder changes.
	Audit func(ctx context.Context, userID, action, target, hostID, message string)

	mu       sync.Mutex
	auto     map[string]time.Time
	failed   map[string]time.Time
	starts   map[string][]time.Time
	inFlight map[string]struct{}
}

// Autonomy is what the panel may fix by itself: per category "auto" (run
// and tell), "dryrun" (only record what it would have run) or anything else
// (suggest only), and only on the listed hosts. Nothing is on until the
// administrator turns a category on.
type Autonomy struct {
	Actions map[string]string `json:"actions"`
	Hosts   []string          `json:"hosts"`
	// MaxPerHour bounds the automatic fixes on one host in an hour
	// (default 3).
	MaxPerHour int `json:"maxPerHour,omitempty"`
	// CategoryHosts are the hosts of a category that was stepped up with
	// its own host list (trust ladder); the others use Hosts.
	CategoryHosts map[string][]string `json:"categoryHosts,omitempty"`
	// Ladder are the step-up thresholds; Profile is the usage profile their
	// defaults come from (personal, studio, business).
	Ladder  LadderSettings `json:"ladder"`
	Profile string         `json:"profile,omitempty"`
}

// Modes of a category.
const (
	ModeSuggest = "suggest"
	ModeDryRun  = "dryrun"
	ModeAuto    = "auto"
)

// DefaultMaxPerHour is the automatic fixes one host gets in an hour.
const DefaultMaxPerHour = 3

// failCooldown keeps a fix that did not work from running by itself again:
// after a failure the alert is the administrator's.
const failCooldown = 24 * time.Hour

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) poll() time.Duration {
	if s.Poll > 0 {
		return s.Poll
	}
	return 15 * time.Second
}

func (s *Service) verifyFor() time.Duration {
	if s.VerifyFor > 0 {
		return s.VerifyFor
	}
	return 10 * time.Minute
}

// describe is the text an alert is matched by: its title and text, and for
// an incident its alerts' titles.
func describe(event alerthub.Event) string {
	parts := []string{event.Title, event.Text}
	for _, member := range event.Members {
		parts = append(parts, member.Title)
	}
	return strings.Join(parts, "\n")
}

// Suggest gathers the suggestions for an alert; runbooks (they hold
// commands) only for administrators.
func (s *Service) Suggest(ctx context.Context, event alerthub.Event, admin bool) Suggestions {
	out := Suggestions{Knowledge: []aiops.KnowledgeHit{}, Runbooks: []Runbook{}}
	text := describe(event)
	if s.Knowledge != nil {
		out.Knowledge = s.Knowledge.Search(event.Title+" "+event.Text, 3)
	}
	if s.Reports != nil {
		out.Analysis = s.analysis(ctx, event)
	}
	if admin {
		tokens := textmatch.Tokens(text)
		strong, hasStrong := strongMatch(event.Source, event.Title)
		for _, book := range s.books(ctx) {
			score := 0.7*textmatch.Relevance(tokens, book.Name+" "+book.Description) + 0.3*textmatch.Relevance(tokens, book.Name+" "+book.Description+" "+book.Steps)
			if item, ok := template(book.ID); ok && item.K8s != "" && event.Source != "k8s" {
				continue // a cluster fix only answers a cluster alert
			}
			_, builtin := template(book.ID)
			if hasStrong && book.ID == strong.ID {
				score += 0.5
			}
			if score < 0.15 {
				continue
			}
			if !builtin {
				// The administrator's own runbook for the problem comes
				// before the built-in one: it was written for these hosts.
				score++
			}
			steps := book.Actions
			if steps == nil {
				steps = []runbook.Step{}
			}
			item := Runbook{ID: book.ID, Name: book.Name, Description: book.Description, Procedure: book.Steps, Steps: steps, Score: float64(int(score*1000)) / 1000}
			if builtin, ok := template(book.ID); ok {
				item.Builtin, item.Category = true, builtin.Category
			}
			out.Runbooks = append(out.Runbooks, item)
		}
		sort.SliceStable(out.Runbooks, func(i, j int) bool { return out.Runbooks[i].Score > out.Runbooks[j].Score })
		if len(out.Runbooks) > 3 {
			out.Runbooks = out.Runbooks[:3]
		}
	}
	return out
}

// books is the administrator's runbooks, then the built-in ones.
func (s *Service) books(ctx context.Context) []ai.Runbook {
	out := []ai.Runbook{}
	if s.Runbooks != nil {
		out = append(out, s.Runbooks(ctx)...)
	}
	for _, item := range templates {
		out = append(out, item.Runbook)
	}
	return out
}

// analysis is the newest automatic analysis of this alert: same title (and
// host), made after it first fired.
func (s *Service) analysis(ctx context.Context, event alerthub.Event) *Analysis {
	reports, err := s.Reports(ctx, "incident", 100)
	if err != nil {
		return nil
	}
	since := event.FirstAt.Add(-2 * time.Minute)
	for _, report := range reports {
		if report.Title != event.Title || report.HostID != event.HostID || report.CreatedAt.Before(since) {
			continue
		}
		return &Analysis{ID: report.ID, Summary: report.Summary, Content: report.Content, Status: report.Status, Feedback: report.Feedback, CreatedAt: report.CreatedAt}
	}
	return nil
}

// Remediate runs a runbook against a firing alert. steps is the number of
// steps the administrator reviewed; a runbook changed since is refused.
func (s *Service) Remediate(ctx context.Context, user hosts.User, event alerthub.Event, runbookID, hostID string, steps int) (alerthub.Event, taskcenter.Task, error) {
	if s.Hub == nil {
		return event, taskcenter.Task{}, errors.New("remediation is unavailable")
	}
	if event.State != alerthub.Firing {
		return event, taskcenter.Task{}, fmt.Errorf("%w: the alert is no longer firing", ErrConflict)
	}
	if current := event.Remediation; current != nil && (current.Status == "running" || current.Status == "verifying") {
		return event, taskcenter.Task{}, fmt.Errorf("%w: a fix is already running for this alert", ErrConflict)
	}
	s.mu.Lock()
	if s.inFlight == nil {
		s.inFlight = map[string]struct{}{}
	}
	if _, busy := s.inFlight[event.ID]; busy {
		s.mu.Unlock()
		return event, taskcenter.Task{}, fmt.Errorf("%w: a fix is already starting for this alert", ErrConflict)
	}
	s.inFlight[event.ID] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inFlight, event.ID)
		s.mu.Unlock()
	}()
	if latest, err := s.Hub.Get(ctx, event.ID); err == nil {
		if latest.State != alerthub.Firing {
			return latest, taskcenter.Task{}, fmt.Errorf("%w: the alert is no longer firing", ErrConflict)
		}
		if current := latest.Remediation; current != nil && (current.Status == "running" || current.Status == "verifying") {
			return latest, taskcenter.Task{}, fmt.Errorf("%w: a fix is already running for this alert", ErrConflict)
		}
	}
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return event, taskcenter.Task{}, fmt.Errorf("%w: pick a host", ErrInvalid)
	}
	var book ai.Runbook
	for _, item := range s.books(ctx) {
		if item.ID == runbookID {
			book = item
		}
	}
	if book.ID == "" {
		return event, taskcenter.Task{}, fmt.Errorf("%w: runbook not found", ErrInvalid)
	}
	if len(book.Actions) == 0 || len(book.Actions) != steps {
		return event, taskcenter.Task{}, fmt.Errorf("%w: the runbook's steps changed; review them again", ErrConflict)
	}
	var task taskcenter.Task
	var err error
	if builtin, ok := template(book.ID); ok && builtin.K8s != "" {
		if event.Source != "k8s" || s.K8s == nil {
			return event, taskcenter.Task{}, fmt.Errorf("%w: this fix is for K8s alerts", ErrInvalid)
		}
		task, err = s.K8s.Start(ctx, user, book.Name, builtin.K8s, event)
	} else if s.Runner == nil {
		return event, taskcenter.Task{}, errors.New("remediation is unavailable")
	} else {
		task, err = s.Runner.Start(ctx, user, book.Name, hostID, book.Actions)
	}
	if err != nil {
		return event, taskcenter.Task{}, err
	}
	remediation := alerthub.Remediation{TaskID: task.ID, RunbookID: book.ID, RunbookName: book.Name, HostID: hostID, By: user.ID, Status: "running", StartedAt: s.now(), Auto: user.ID == autoUser.ID}
	updated, err := s.Hub.SetRemediation(ctx, event.ID, remediation)
	if err != nil {
		return event, task, err
	}
	s.saveRun(ctx, runFrom(event.ID, remediation))
	go s.follow(user, updated, remediation, book)
	return updated, task, nil
}

// Resume follows the fixes a restart cut off: following runs in memory, so they
// would stay "running" for good and refuse any further fix for the alert.
func (s *Service) Resume(ctx context.Context) {
	if s == nil || s.Hub == nil || s.Tasks == nil {
		return
	}
	const page = 200
	for offset := 0; ; offset += page {
		events, _, err := s.Hub.List(ctx, alerthub.Filter{Limit: page, Offset: offset})
		if err != nil {
			log.Printf("remedy: resume: %v", err)
			return
		}
		for _, event := range events {
			if current := event.Remediation; current != nil && (current.Status == "running" || current.Status == "verifying") {
				book := ai.Runbook{ID: current.RunbookID, Name: current.RunbookName}
				if s.Runbooks != nil {
					for _, item := range s.books(ctx) {
						if item.ID == current.RunbookID {
							book = item
						}
					}
				}
				go s.follow(hosts.User{ID: current.By, Role: "admin"}, event, *current, book)
			}
		}
		if len(events) < page {
			return
		}
	}
}

// follow waits for the run, then for the alert to clear, and records what
// came of it.
func (s *Service) follow(user hosts.User, event alerthub.Event, remediation alerthub.Remediation, book ai.Runbook) {
	ctx := context.Background()
	record := func(status string) {
		now := s.now()
		remediation.Status, remediation.CheckedAt = status, &now
		if _, err := s.Hub.SetRemediation(ctx, event.ID, remediation); err != nil {
			log.Printf("remedy: record %s: %v", event.ID, err)
		}
		if status == "verifying" {
			return
		}
		run := runFrom(event.ID, remediation)
		s.saveRun(ctx, run)
		if remediation.Auto {
			s.afterAuto(ctx, run, event.Title)
		}
	}
	deadline := remediation.StartedAt.Add(maxRun)
	var task taskcenter.Task
	for {
		time.Sleep(s.poll())
		current, err := s.Tasks.Get(ctx, user.ID, user.Role, remediation.TaskID)
		if err == nil && current.Terminal() {
			task = current
			break
		}
		if s.now().After(deadline) {
			record("unresolved")
			return
		}
	}
	if task.Status != taskcenter.Success {
		status := "failed"
		if task.Status == taskcenter.Cancelled {
			status = "cancelled"
		}
		record(status)
		if remediation.Auto {
			s.markFailed(remediation.HostID, book.ID)
		}
		if status == "failed" {
			s.Hub.Notice("warning", "处置失败：「"+book.Name+"」/ Fix failed", fmt.Sprintf("告警「%s」的预案没有执行成功，已回滚执行过的步骤。详情见任务中心。\nThe runbook for this alert failed and its steps were rolled back; see the Task Center.", event.Title))
		}
		return
	}
	record("verifying")
	until := s.now().Add(s.verifyFor())
	for s.now().Before(until) {
		current, err := s.Hub.Get(ctx, event.ID)
		if err == nil && current.State == alerthub.Resolved {
			remediation.Learned = s.learn(event, book)
			record("verified")
			return
		}
		time.Sleep(s.poll())
	}
	record("unresolved")
	if remediation.Auto {
		s.markFailed(remediation.HostID, book.ID)
	}
	s.Hub.Notice("warning", "处置后告警仍未恢复 / Alert still firing after the fix", fmt.Sprintf("预案「%s」执行完成，但告警「%s」在 %d 分钟内没有恢复，需要人工查看。\nThe runbook finished but the alert has not cleared; please take a look.", book.Name, event.Title, int(s.verifyFor().Minutes())))
}

// autoUser runs the fixes the autonomy settings allow.
var autoUser = hosts.User{ID: "aiops-auto", Role: "admin"}

// autoCooldown keeps the panel from running the same fix on a host again
// and again when it does not help.
const autoCooldown = 6 * time.Hour

// Auto runs the built-in fix for a new alert when the autonomy settings let
// the panel do it by itself on that host, and says so (plan A3). The hard
// limits hold whatever the settings say: only L2 runbooks, each alert at
// most once, at most MaxPerHour fixes per host an hour, nothing after a
// failed automatic fix of the same kind for a day, and nothing on a host
// that is isolated or whose AI access is not "full". In dry-run mode only
// what would have run is recorded on the alert.
func (s *Service) Auto(event alerthub.Event) {
	if s == nil || s.Autonomy == nil || s.Hub == nil || event.State != alerthub.Firing || event.HostID == "" || event.Source == alerthub.SourceIncident || event.Remediation != nil {
		return
	}
	builtin, ok := strongMatch(event.Source, event.Title)
	if !ok || builtin.Risk != "L2" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	settings := s.Autonomy(ctx)
	mode := settings.Actions[builtin.Category]
	if (mode != ModeAuto && mode != ModeDryRun) || !contains(settings.HostsFor(builtin.Category), event.HostID) {
		return
	}
	if mode == ModeDryRun {
		s.rehearse(ctx, event, builtin)
		return
	}
	if s.Hold != nil {
		if reason := s.Hold(ctx, event.HostID); reason != "" {
			s.skip(ctx, event, builtin, reason)
			return
		}
	}
	if reason := s.trackLimit(ctx, event.HostID, builtin.ID, settings.MaxPerHour); reason != "" {
		s.skip(ctx, event, builtin, reason)
		return
	}
	key := event.HostID + "\x00" + builtin.ID
	if reason := s.claimAuto(key, event.HostID, settings.MaxPerHour); reason != "" {
		s.skip(ctx, event, builtin, reason)
		return
	}
	if _, _, err := s.Remediate(ctx, autoUser, event, builtin.ID, event.HostID, len(builtin.Actions)); err != nil {
		log.Printf("remedy: automatic fix for %s: %v", event.ID, err)
		return
	}
	s.Hub.Notice("info", "AI 已自动处置 / Fixing automatically · "+event.Title, fmt.Sprintf("按你的自动处置设置，正在执行「%s」，执行完会确认告警是否恢复；没恢复会再通知你。\nRunning \"%s\" as your autonomy settings allow; you will hear if the alert does not clear.", builtin.Name, builtin.Name))
}

// claimAuto applies the cooldowns and the hourly limit; it returns why the
// fix may not run, or "" after counting it.
func (s *Service) claimAuto(key, hostID string, maxPerHour int) string {
	if maxPerHour <= 0 {
		maxPerHour = DefaultMaxPerHour
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.auto == nil {
		s.auto = map[string]time.Time{}
	}
	if s.starts == nil {
		s.starts = map[string][]time.Time{}
	}
	if at, ok := s.failed[key]; ok && now.Sub(at) < failCooldown {
		return failReason
	}
	if at, ok := s.auto[key]; ok && now.Sub(at) < autoCooldown {
		return cooldownReason
	}
	recent := []time.Time{}
	for _, at := range s.starts[hostID] {
		if now.Sub(at) < time.Hour {
			recent = append(recent, at)
		}
	}
	if len(recent) >= maxPerHour {
		s.starts[hostID] = recent
		return hourlyReason(len(recent), maxPerHour)
	}
	s.starts[hostID] = append(recent, now)
	s.auto[key] = now
	return ""
}

const (
	failReason     = "上次自动处置没有解决问题，24 小时内不再自动执行 / The last automatic fix did not work; it is not retried for 24 hours"
	cooldownReason = "同一处置 6 小时内只自动执行一次 / The same fix runs by itself once in 6 hours"
)

func hourlyReason(count, maxPerHour int) string {
	return fmt.Sprintf("这台主机 1 小时内已自动处置 %d 次，达到上限 / This host reached its limit of %d automatic fixes an hour", count, maxPerHour)
}

func (s *Service) markFailed(hostID, runbookID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed == nil {
		s.failed = map[string]time.Time{}
	}
	s.failed[hostID+"\x00"+runbookID] = s.now()
}

// rehearse records what an automatic fix would have run, and runs nothing.
func (s *Service) rehearse(ctx context.Context, event alerthub.Event, builtin Template) {
	titles := []string{}
	for _, step := range builtin.Actions {
		titles = append(titles, step.Title)
	}
	note := "演练：本来会执行 " + strings.Join(titles, "；") + " / Dry run: would have run " + builtin.Name
	if s.Hold != nil {
		if reason := s.Hold(ctx, event.HostID); reason != "" {
			note = "演练：这台主机现在不会自动处置（" + reason + "）/ Dry run: this host would be skipped"
		}
	}
	remediation := alerthub.Remediation{RunbookID: builtin.ID, RunbookName: builtin.Name, HostID: event.HostID, By: autoUser.ID, Status: "dryrun", StartedAt: s.now(), Auto: true, Note: note}
	if _, err := s.Hub.SetRemediation(ctx, event.ID, remediation); err != nil {
		log.Printf("remedy: dry run for %s: %v", event.ID, err)
	}
	s.saveRun(ctx, runFrom(event.ID, remediation))
}

// skip records on the alert why the panel did not fix it by itself.
func (s *Service) skip(ctx context.Context, event alerthub.Event, builtin Template, reason string) {
	remediation := alerthub.Remediation{RunbookID: builtin.ID, RunbookName: builtin.Name, HostID: event.HostID, By: autoUser.ID, Status: "skipped", StartedAt: s.now(), Auto: true, Note: reason}
	if _, err := s.Hub.SetRemediation(ctx, event.ID, remediation); err != nil {
		log.Printf("remedy: skip for %s: %v", event.ID, err)
	}
	s.saveRun(ctx, runFrom(event.ID, remediation))
}

// maxRun bounds how long a run is followed (the runner's step timeouts end
// it well before).
const maxRun = 2 * time.Hour

// learn stores a fix after which the alert cleared as a confirmed case,
// unless the knowledge base has it already.
func (s *Service) learn(event alerthub.Event, book ai.Runbook) bool {
	if s.Knowledge == nil {
		return false
	}
	titles := []string{}
	for _, step := range book.Actions {
		titles = append(titles, step.Title)
	}
	solution := fmt.Sprintf("执行预案「%s」：%s", book.Name, strings.Join(titles, "；"))
	for _, hit := range s.Knowledge.Search(event.Title, 5) {
		if hit.Problem == event.Title && hit.Solution == solution {
			return true
		}
	}
	analysis := fmt.Sprintf("在告警中心对这条告警执行该预案后，告警于 %d 分钟内恢复（%s）。", int(s.verifyFor().Minutes()), s.now().Format("2006-01-02 15:04 MST"))
	if _, err := s.Knowledge.AddConfirmed(event.Title, solution, analysis); err != nil {
		log.Printf("remedy: learn: %v", err)
		return false
	}
	return true
}
