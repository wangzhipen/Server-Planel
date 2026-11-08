package backupcenter

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Protection answers "how much would I lose right now" per policy (the
// recovery point), and restore drills prove at regular intervals that the
// newest backup of each policy can actually be restored from.

// KV keeps drill reports (the panel settings store).
type KV interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

const (
	drillsKey     = "backup.drills"
	drillsKept    = 10
	drillInterval = 7 * 24 * time.Hour
)

// Protection is the recovery point of one policy.
type Protection struct {
	PolicyID        string            `json:"policyId"`
	Name            string            `json:"name"`
	Source          Source            `json:"source"`
	Schedule        string            `json:"schedule"`
	Enabled         bool              `json:"enabled"`
	IntervalSeconds int64             `json:"intervalSeconds"`
	State           string            `json:"state"` // ok | overdue | never | pending | unscheduled
	LastSuccessAt   *time.Time        `json:"lastSuccessAt,omitempty"`
	LastArtifactID  string            `json:"lastArtifactId,omitempty"`
	AgeSeconds      int64             `json:"ageSeconds"`
	LastFailed      bool              `json:"lastFailed"`
	Verification    VerificationState `json:"verification,omitempty"`
	LastDrill       *Drill            `json:"lastDrill,omitempty"`
}

// DrillStep is one check of a drill.
type DrillStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Drill is one restore drill.
type Drill struct {
	PolicyID   string      `json:"policyId"`
	ArtifactID string      `json:"artifactId,omitempty"`
	Artifact   string      `json:"artifact,omitempty"`
	At         time.Time   `json:"at"`
	DurationMs int64       `json:"durationMs"`
	OK         bool        `json:"ok"`
	Trigger    string      `json:"trigger"` // manual | scheduled
	Steps      []DrillStep `json:"steps"`
}

var drillMu sync.Mutex

// policyInterval is the time between two scheduled runs (0 when manual).
func policyInterval(policy Policy, now time.Time) time.Duration {
	switch policy.Schedule {
	case "daily":
		return 24 * time.Hour
	case "weekly":
		return 7 * 24 * time.Hour
	case "cron":
		last := lastPolicyTime(policy, now)
		if last.IsZero() {
			return 0
		}
		previous := lastPolicyTime(policy, last.Add(-time.Minute))
		if previous.IsZero() {
			return 0
		}
		return last.Sub(previous)
	}
	return 0
}

// grace is how long past its interval a backup may be before it counts as
// overdue: long enough for a slow run, short enough to notice a missed one.
func grace(interval time.Duration) time.Duration {
	value := interval / 4
	if value < 2*time.Hour {
		value = 2 * time.Hour
	}
	if value > 24*time.Hour {
		value = 24 * time.Hour
	}
	return value
}

// evaluate computes the recovery point of one policy from its artifacts.
func evaluate(policy Policy, artifacts []Artifact, now time.Time) Protection {
	item := Protection{PolicyID: policy.ID, Name: policy.Name, Source: policy.Source, Schedule: policy.Schedule, Enabled: policy.Enabled}
	interval := policyInterval(policy, now)
	item.IntervalSeconds = int64(interval / time.Second)
	var latest *Artifact
	var newest time.Time
	for index := range artifacts {
		artifact := artifacts[index]
		if artifact.PolicyID != policy.ID {
			continue
		}
		if artifact.CreatedAt.After(newest) {
			newest = artifact.CreatedAt
			item.LastFailed = artifact.State == ArtifactFailed || artifact.State == ArtifactInterrupted
		}
		if artifact.State == ArtifactSucceeded && (latest == nil || artifact.CreatedAt.After(latest.CreatedAt)) {
			latest = &artifacts[index]
		}
	}
	if latest != nil {
		at := latest.CreatedAt
		item.LastSuccessAt, item.LastArtifactID, item.Verification = &at, latest.ID, latest.Verification
		item.AgeSeconds = int64(now.Sub(at) / time.Second)
	}
	switch {
	case !policy.Enabled || interval == 0:
		item.State = "unscheduled"
	case latest == nil && now.Sub(policy.CreatedAt) <= interval+grace(interval):
		item.State = "pending"
	case latest == nil:
		item.State = "never"
	case now.Sub(latest.CreatedAt) > interval+grace(interval):
		item.State = "overdue"
	default:
		item.State = "ok"
	}
	return item
}

// ProtectionForActor lists the recovery point of every visible policy,
// worst first.
func (s *Service) ProtectionForActor(ctx context.Context, actor hosts.User) ([]Protection, error) {
	policies, err := s.ListPoliciesForActor(ctx, actor)
	if err != nil {
		return nil, err
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return nil, err
	}
	drills, _ := s.loadDrills(ctx)
	now := s.now()
	items := []Protection{}
	for _, policy := range policies {
		item := evaluate(policy, artifacts, now)
		if list := drills[policy.ID]; len(list) > 0 {
			last := list[len(list)-1]
			item.LastDrill = &last
		}
		items = append(items, item)
	}
	rank := map[string]int{"never": 0, "overdue": 1, "pending": 2, "ok": 3, "unscheduled": 4}
	sort.SliceStable(items, func(i, j int) bool {
		if rank[items[i].State] != rank[items[j].State] {
			return rank[items[i].State] < rank[items[j].State]
		}
		return items[i].AgeSeconds > items[j].AgeSeconds
	})
	return items, nil
}

func (s *Service) loadDrills(ctx context.Context) (map[string][]Drill, error) {
	drills := map[string][]Drill{}
	if s.Settings == nil {
		return drills, nil
	}
	raw, ok, err := s.Settings.Get(ctx, drillsKey)
	if err != nil || !ok || raw == "" {
		return drills, err
	}
	err = json.Unmarshal([]byte(raw), &drills)
	return drills, err
}

func (s *Service) saveDrill(ctx context.Context, drill Drill) error {
	if s.Settings == nil {
		return nil
	}
	drillMu.Lock()
	defer drillMu.Unlock()
	drills, err := s.loadDrills(ctx)
	if err != nil {
		return err
	}
	list := append(drills[drill.PolicyID], drill)
	if len(list) > drillsKept {
		list = list[len(list)-drillsKept:]
	}
	drills[drill.PolicyID] = list
	data, err := json.Marshal(drills)
	if err != nil {
		return err
	}
	return s.Settings.SetMany(ctx, map[string]string{drillsKey: string(data)})
}

// Drills lists the drill reports of one policy, newest first.
func (s *Service) Drills(ctx context.Context, actor hosts.User, policyID string) ([]Drill, error) {
	if _, err := s.GetPolicyForActor(ctx, actor, policyID); err != nil {
		return nil, err
	}
	drills, err := s.loadDrills(ctx)
	list := append([]Drill(nil), drills[policyID]...)
	for left, right := 0, len(list)-1; left < right; left, right = left+1, right-1 {
		list[left], list[right] = list[right], list[left]
	}
	if list == nil {
		list = []Drill{}
	}
	return list, err
}

// RunDrill checks that the newest successful backup of a policy can be
// restored: the archive is present, matches its checksum, reads through to
// the end, and a restore plan can be made for it. Nothing is written to a
// host.
func (s *Service) RunDrill(ctx context.Context, actor hosts.User, policyID, trigger string) (Drill, error) {
	policy, err := s.GetPolicyForActor(ctx, actor, policyID)
	if err != nil {
		return Drill{}, err
	}
	started := s.now()
	drill := Drill{PolicyID: policy.ID, At: started, Trigger: trigger, Steps: []DrillStep{}}
	step := func(name string, err error, detail string) bool {
		entry := DrillStep{Name: name, OK: err == nil, Detail: detail}
		if err != nil {
			entry.Detail = ClassifyFailure(err).SafeMessage
			if detail != "" {
				entry.Detail = detail
			}
		}
		drill.Steps = append(drill.Steps, entry)
		return err == nil
	}
	finish := func() (Drill, error) {
		drill.OK = len(drill.Steps) > 0
		for _, item := range drill.Steps {
			drill.OK = drill.OK && item.OK
		}
		drill.DurationMs = s.now().Sub(started).Milliseconds()
		return drill, s.saveDrill(context.WithoutCancel(ctx), drill)
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return Drill{}, err
	}
	var latest *Artifact
	for index := range artifacts {
		item := artifacts[index]
		if item.PolicyID == policy.ID && item.State == ArtifactSucceeded && (latest == nil || item.CreatedAt.After(latest.CreatedAt)) {
			latest = &artifacts[index]
		}
	}
	if latest == nil {
		step("找到最近一次成功的备份", ErrNotFound, "这个策略还没有成功的备份")
		return finish()
	}
	drill.ArtifactID, drill.Artifact = latest.ID, latest.Name
	step("找到最近一次成功的备份", nil, latest.Name+" · "+latest.CreatedAt.In(policyZone).Format("2006-01-02 15:04"))
	info, statErr := os.Stat(latest.Path)
	if statErr != nil || info.IsDir() {
		step("备份文件存在", errors.New("missing"), "面板上找不到这个备份文件（可能只在异地存储中，可先从异地取回）")
		return finish()
	}
	if latest.Size > 0 && info.Size() != latest.Size {
		step("备份文件存在", ErrChecksum, "文件大小与记录不一致")
		return finish()
	}
	step("备份文件存在", nil, "")
	if !step("校验和与归档完整性", verifyArtifactContext(ctx, latest.Path, latest.Checksum, latest.Format), "") {
		return finish()
	}
	// Planned against the original location: an existing target there is
	// expected, but a database or application preflight that fails is not.
	plan, planErr := s.RestorePlanWithTarget(ctx, actor, latest.ID, latest.Source.Path, "")
	detail := ""
	if planErr == nil {
		detail = "恢复步骤 " + strconv.Itoa(len(plan.Steps)) + " 步"
		if len(plan.Conflicts) > 0 {
			detail += "，原位置已有数据"
		}
		problems := []string{}
		for _, warning := range plan.Warnings {
			if !strings.Contains(warning, "尚未完成完整性校验") && !strings.Contains(warning, "安全备份") {
				problems = append(problems, warning)
			}
		}
		if len(problems) > 0 {
			planErr, detail = ErrUnavailable, strings.Join(problems, "；")
		}
	}
	step("生成恢复计划", planErr, detail)
	return finish()
}

// StartDrills runs a drill for every enabled scheduled policy whose last
// drill is older than a week, checking once an hour. notify reports a
// failed drill and clears it when the next one passes.
func (s *Service) StartDrills(ctx context.Context, notify func(ctx context.Context, policy Policy, drill Drill)) {
	if s == nil || s.Repository == nil || s.Settings == nil {
		return
	}
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				s.runDueDrills(ctx, notify)
				timer.Reset(time.Hour)
			}
		}
	}()
}

func (s *Service) runDueDrills(ctx context.Context, notify func(ctx context.Context, policy Policy, drill Drill)) {
	policies, err := s.ListPolicies(ctx)
	if err != nil {
		return
	}
	drills, err := s.loadDrills(ctx)
	if err != nil {
		return
	}
	now := s.now()
	for _, policy := range policies {
		if !policy.Enabled || policy.Schedule == "manual" {
			continue
		}
		if list := drills[policy.ID]; len(list) > 0 && now.Sub(list[len(list)-1].At) < drillInterval {
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Hour)
		drill, err := s.RunDrill(runCtx, schedulerActor, policy.ID, "scheduled")
		cancel()
		if err != nil {
			log.Printf("backup drill %s: %v", policy.ID, err)
			continue
		}
		if notify != nil {
			notify(ctx, policy, drill)
		}
	}
}
