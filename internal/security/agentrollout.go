package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// Staged Agent upgrades. A batch of Agent upgrades runs in waves: an
// optional canary wave first, then waves of BatchSize hosts upgraded
// together. After each wave the panel checks every upgraded host (the Agent
// reports the panel version, is online and its heartbeat is fresh) and keeps
// watching it for SoakSeconds before the next wave starts. Any failure stops
// the rollout: the hosts not yet started keep their version, and the task
// says which wave and host failed and why. Task Center retry re-runs only
// the hosts that did not succeed, with the same plan.
//
// The plan travels in the batch param as JSON, for example
// {"canary":1,"batchSize":5,"soakSeconds":120}. No param is the plain
// rollout: one host at a time, no canary, no soak.

// AgentRollout is how a multi-host Agent upgrade advances.
type AgentRollout struct {
	// Canary is how many hosts are upgraded first, on their own. Every one
	// of them has to succeed and stay healthy before any other host starts.
	Canary int `json:"canary"`
	// BatchSize is how many hosts each later wave upgrades together.
	BatchSize int `json:"batchSize"`
	// SoakSeconds is how long the upgraded hosts are watched after a wave
	// before the next one starts.
	SoakSeconds int `json:"soakSeconds"`
}

const (
	rolloutMaxCanary = 10
	rolloutMaxBatch  = 20
	rolloutMaxSoak   = 3600
	// An upgraded Agent whose latest heartbeat is older than this is not
	// healthy (the Agent heartbeats every few seconds).
	agentHealthyHeartbeat = 2 * time.Minute
)

var (
	// How often a running upgrade job is polled, and how often upgraded
	// hosts are checked during a soak. Variables so tests run fast.
	agentUpgradePollEvery = 10 * time.Second
	rolloutCheckEvery     = 15 * time.Second
)

// ParseAgentRollout reads the rollout plan from a batch param.
func ParseAgentRollout(param string) (AgentRollout, error) {
	plan := AgentRollout{BatchSize: 1}
	param = strings.TrimSpace(param)
	if param == "" {
		return plan, nil
	}
	decoder := json.NewDecoder(strings.NewReader(param))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return AgentRollout{}, fmt.Errorf(`%w: the agent-upgrade param is a plan like {"canary":1,"batchSize":5,"soakSeconds":120}`, ErrInvalid)
	}
	if plan.BatchSize == 0 {
		plan.BatchSize = 1
	}
	if plan.Canary < 0 || plan.Canary > rolloutMaxCanary || plan.BatchSize < 1 || plan.BatchSize > rolloutMaxBatch || plan.SoakSeconds < 0 || plan.SoakSeconds > rolloutMaxSoak {
		return AgentRollout{}, fmt.Errorf("%w: canary 0-%d, batchSize 1-%d, soakSeconds 0-%d", ErrInvalid, rolloutMaxCanary, rolloutMaxBatch, rolloutMaxSoak)
	}
	return plan, nil
}

// staged reports whether the plan is more than one host after another.
func (p AgentRollout) staged() bool {
	return p.Canary > 0 || p.BatchSize > 1 || p.SoakSeconds > 0
}

// waves splits n hosts, in order, into the waves of the plan.
func (p AgentRollout) waves(n int) [][]int {
	waves := [][]int{}
	next := 0
	if p.Canary > 0 && n > 0 {
		size := min(p.Canary, n)
		wave := make([]int, 0, size)
		for ; next < size; next++ {
			wave = append(wave, next)
		}
		waves = append(waves, wave)
	}
	size := max(p.BatchSize, 1)
	for next < n {
		wave := []int{}
		for ; next < n && len(wave) < size; next++ {
			wave = append(wave, next)
		}
		waves = append(waves, wave)
	}
	return waves
}

// waveLabel names a wave in messages: "金丝雀" or "第 2/4 批".
func (p AgentRollout) waveLabel(index, total int) string {
	if p.Canary > 0 && index == 0 {
		return "金丝雀"
	}
	return fmt.Sprintf("第 %d/%d 批", index+1, total)
}

// rolloutOutcome is one host's result within a wave.
type rolloutOutcome struct {
	index   int
	summary string
	err     error
}

// runAgentRollout runs an agent-upgrade batch wave by wave.
func (s *Service) runAgentRollout(ctx context.Context, actor hosts.User, batch Batch, task taskcenter.Task) {
	background := context.Background()
	_, _ = s.Tasks.Transition(background, actor.ID, "admin", task.ID, taskcenter.Running, "开始执行")
	plan, err := ParseAgentRollout(batch.Param)
	if err != nil {
		// startBatch checks the plan; a stored batch from before this
		// version had no param and parses as the plain rollout.
		plan = AgentRollout{BatchSize: 1}
	}
	total := len(batch.HostIDs)
	names := make([]string, total)
	for index, hostID := range batch.HostIDs {
		names[index] = clip(s.hostName(background, hostID), 120)
	}
	waves := plan.waves(total)
	succeeded, failed, cancelled := 0, 0, 0
	firstFailure, stopReason := "", ""
	setStage := func(index int, status, message string, started bool) {
		stage := taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: names[index], Status: status, Message: clip(message, 2000)}
		if started {
			stage.StartedAt = s.now()
		}
		if status != "running" {
			stage.Progress, stage.FinishedAt = 100, s.now()
		}
		_, _ = s.Tasks.SetStage(background, actor.ID, "admin", stage)
	}
	logLine := func(stream, text string) {
		_ = s.Tasks.AddLog(background, actor.ID, "admin", task.ID, stream, clip(text, 1000))
	}
	report := func() {
		message := fmt.Sprintf("成功 %d · 失败 %d · 剩余 %d", succeeded, failed, total-succeeded-failed-cancelled)
		_, _ = s.Tasks.UpdateFields(background, actor.ID, "admin", task.ID, taskcenter.Running, (succeeded+failed+cancelled)*100/total, message, "")
	}
	fail := func(index int, label, message string) {
		failed++
		if firstFailure == "" {
			firstFailure = names[index] + "：" + clip(message, 300)
			if label != "" {
				firstFailure = label + " · " + firstFailure
			}
		}
		setStage(index, "failed", message, false)
		logLine("stderr", names[index]+"："+message)
	}
	if plan.staged() && len(waves) > 0 {
		parts := []string{}
		for index, wave := range waves {
			members := make([]string, 0, len(wave))
			for _, host := range wave {
				members = append(members, names[host])
			}
			parts = append(parts, plan.waveLabel(index, len(waves))+"："+strings.Join(members, "、"))
		}
		text := "分批升级：" + strings.Join(parts, "；")
		if plan.SoakSeconds > 0 {
			text += fmt.Sprintf("。每批升级后观察 %d 秒再进入下一批", plan.SoakSeconds)
		}
		logLine("stdout", text)
	}
	for waveIndex, wave := range waves {
		label := ""
		if plan.staged() {
			label = plan.waveLabel(waveIndex, len(waves))
		}
		if stopReason == "" && ctx.Err() != nil {
			stopReason = "已取消"
		}
		if stopReason != "" {
			for _, index := range wave {
				cancelled++
				setStage(index, "cancelled", stopReason, false)
			}
			report()
			continue
		}
		outcomes := make([]rolloutOutcome, len(wave))
		var wait sync.WaitGroup
		for slot, index := range wave {
			setStage(index, "running", strings.TrimSpace(label+" 升级中"), true)
			wait.Add(1)
			go func(slot, index int) {
				defer wait.Done()
				summary, err := s.runHostAction(ctx, batch.HostIDs[index], batch.Action, batch.Param, batch.By)
				outcomes[slot] = rolloutOutcome{index: index, summary: summary, err: err}
			}(slot, index)
		}
		wait.Wait()
		canary := plan.Canary > 0 && waveIndex == 0
		halt := false
		upgraded := []rolloutOutcome{}
		for _, outcome := range outcomes {
			var unchanged upgradeUnchanged
			switch {
			case errors.Is(outcome.err, ErrCancelled) || ctx.Err() != nil && outcome.err != nil:
				cancelled++
				setStage(outcome.index, "cancelled", "已取消", false)
			case outcome.err != nil:
				fail(outcome.index, label, outcome.err.Error())
				// A host that failed before anything changed (offline, a
				// check before the swap) does not stop later hosts, except
				// in the canary wave: the canary has to prove the release.
				if canary || !errors.As(outcome.err, &unchanged) {
					halt = true
				}
			default:
				upgraded = append(upgraded, outcome)
			}
		}
		// Check the upgraded hosts, and keep watching them before the
		// next wave. The last wave, or one that already failed, is only
		// checked.
		soak := time.Duration(0)
		if !halt && waveIndex < len(waves)-1 {
			soak = time.Duration(plan.SoakSeconds) * time.Second
		}
		ids := make([]string, 0, len(upgraded))
		for _, outcome := range upgraded {
			ids = append(ids, batch.HostIDs[outcome.index])
			if soak > 0 {
				setStage(outcome.index, "running", fmt.Sprintf("%s，观察 %d 秒", outcome.summary, plan.SoakSeconds), false)
			}
		}
		problems, interrupted := s.watchUpgradedAgents(ctx, ids, soak)
		for _, outcome := range upgraded {
			if problem := problems[batch.HostIDs[outcome.index]]; problem != nil {
				fail(outcome.index, label, "已升级，但升级后的检查没有通过："+problem.Error())
				halt = true
				continue
			}
			succeeded++
			setStage(outcome.index, "success", outcome.summary, false)
			logLine("stdout", names[outcome.index]+"："+outcome.summary)
		}
		report()
		switch {
		case interrupted || ctx.Err() != nil:
			stopReason = "已取消"
		case halt && label != "":
			stopReason = label + "有主机失败，已停止；这台没有升级，保持原版本，可在任务中心重试"
			logLine("stderr", label+"有主机失败，后续主机不再升级")
		case halt:
			stopReason = "前一台升级失败，已停止后续主机"
		case label != "" && waveIndex < len(waves)-1:
			logLine("stdout", label+"升级完成并通过检查，开始下一批")
		}
	}
	s.finishBatch(actor, task, succeeded, failed, cancelled, firstFailure, ctx.Err() != nil)
}

// watchUpgradedAgents checks the upgraded hosts now and, for soak, keeps
// checking them. A host fails when two checks in a row find it unhealthy, so
// one late heartbeat does not stop a rollout. interrupted: the batch was
// cancelled while watching.
func (s *Service) watchUpgradedAgents(ctx context.Context, hostIDs []string, soak time.Duration) (problems map[string]error, interrupted bool) {
	problems = map[string]error{}
	if len(hostIDs) == 0 {
		return problems, false
	}
	release, err := s.release()
	if err != nil {
		for _, id := range hostIDs {
			problems[id] = err
		}
		return problems, false
	}
	strikes := map[string]error{}
	check := func() {
		for _, id := range hostIDs {
			if problems[id] != nil {
				continue
			}
			if err := s.agentHealthy(ctx, id, release); err != nil {
				if strikes[id] != nil {
					problems[id] = err
				}
				strikes[id] = err
			} else {
				delete(strikes, id)
			}
		}
	}
	pause := func(wait time.Duration) bool {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	}
	check()
	deadline := time.Now().Add(soak)
	for time.Now().Before(deadline) && len(problems) < len(hostIDs) {
		if !pause(min(rolloutCheckEvery, time.Until(deadline))) {
			return problems, true
		}
		check()
	}
	// A host found unhealthy on the last look gets one more.
	if len(strikes) > len(problems) {
		if !pause(rolloutCheckEvery) {
			return problems, true
		}
		check()
		for id, err := range strikes {
			if problems[id] == nil {
				problems[id] = err
			}
		}
	}
	return problems, false
}

// agentHealthy checks an upgraded Agent: it runs the panel version, is
// online and its heartbeat is recent.
func (s *Service) agentHealthy(ctx context.Context, hostID string, release AgentRelease) error {
	if s.Agent == nil {
		return nil
	}
	info, err := s.Agent(ctx, hostID)
	if err != nil {
		return fmt.Errorf("读不到 Agent 状态（%v） / The Agent's state could not be read", err)
	}
	if info.Version != release.Version && !sameAgentCode(info.Version, release.Version) {
		return fmt.Errorf("Agent 报告的版本是 %s，不是 %s / The Agent reports %s, not %s", info.Version, release.Version, info.Version, release.Version)
	}
	if info.Status != "online" {
		return errors.New("Agent 离线 / The Agent is offline")
	}
	if !info.LastHeartbeat.IsZero() {
		if age := s.now().Sub(info.LastHeartbeat); age > agentHealthyHeartbeat {
			seconds := int(age.Seconds())
			return fmt.Errorf("最近一次心跳在 %d 秒前 / The latest heartbeat was %d seconds ago", seconds, seconds)
		}
	}
	return nil
}
