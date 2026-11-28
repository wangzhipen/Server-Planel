package probe

import (
	"fmt"
	"time"
)

// A probe that keeps going down and coming back sent a "down" and a
// "recover" for every short timeout: two site checks sent about 100
// notifications in two days (PR-01, 2026-11 inspection). The third outage
// within six hours now sends one "flapping" alert; the downs and recoveries
// after it are recorded but not sent, and one recovery summary goes out once
// the check has been up for two hours. A flapping check that stays down for
// ten minutes is an outage, and says so at once.
//
// The window was one hour and the summary came after 30 minutes up (r413):
// the production sites that failed for a minute or two every 30 to 90
// minutes rarely had three outages in an hour, and when they did, the half
// hour between outages ended the flapping, so each check still sent 10 to 40
// notifications a day.
const (
	flapWindow    = 6 * time.Hour
	flapDowns     = 3
	flapSettle    = 2 * time.Hour
	flapStillDown = 10 * time.Minute
)

// flapSummarySuffix ends the title of the summary sent when flapping ends.
const flapSummarySuffix = " 已稳定"

type flapState struct {
	downs      []time.Time
	flapping   bool
	outages    int
	lastChange time.Time
}

// flapGate decides what happens to a down or recover alert: "send" as is,
// "start" (send it as the flapping alert) or "hold" (record only).
func (s *Service) flapGate(checkID, kind string, now time.Time) (string, int) {
	s.flapMu.Lock()
	defer s.flapMu.Unlock()
	if s.flaps == nil {
		s.flaps = map[string]*flapState{}
	}
	state := s.flaps[checkID]
	if state == nil {
		state = &flapState{}
		s.flaps[checkID] = state
	}
	state.lastChange = now
	if kind == "down" {
		kept := state.downs[:0]
		for _, at := range state.downs {
			if now.Sub(at) < flapWindow {
				kept = append(kept, at)
			}
		}
		state.downs = append(kept, now)
	}
	switch {
	case state.flapping:
		if kind == "down" {
			state.outages++
		}
		return "hold", state.outages
	case kind == "down" && len(state.downs) >= flapDowns:
		state.flapping, state.outages = true, len(state.downs)
		return "start", state.outages
	}
	return "send", 0
}

// settleFlaps ends the flapping of checks whose state has not changed for
// flapSettle: one that is up gets a recovery summary, one that stayed down
// gets a down alert, so a real outage after the flapping is never silent.
func (s *Service) settleFlaps(checks []Check, now time.Time) {
	byID := map[string]Check{}
	for _, check := range checks {
		byID[check.ID] = check
	}
	var settled []Check
	var outages []int
	s.flapMu.Lock()
	for id, state := range s.flaps {
		check, ok := byID[id]
		if !ok {
			delete(s.flaps, id)
			continue
		}
		if !state.flapping {
			if len(state.downs) == 0 || now.Sub(state.downs[len(state.downs)-1]) >= flapWindow {
				delete(s.flaps, id)
			}
			continue
		}
		quiet := now.Sub(state.lastChange)
		if quiet < flapStillDown || check.State != "down" && quiet < flapSettle {
			continue
		}
		settled = append(settled, check)
		outages = append(outages, state.outages)
		delete(s.flaps, id)
	}
	s.flapMu.Unlock()
	for index, check := range settled {
		if check.State == "down" {
			s.alert(check, "down", "critical", "拨测告警："+check.Name+" 波动后持续故障", fmt.Sprintf("目标 %s 已连续 %d 分钟不可用。波动期间共故障 %d 次。%s", check.Spec.Target, int(flapStillDown/time.Minute), outages[index], check.LastSummary))
			continue
		}
		s.alert(check, "recover", "info", "拨测恢复："+check.Name+flapSummarySuffix, fmt.Sprintf("目标 %s 已连续 %d 小时正常。波动期间共故障 %d 次，期间的故障和恢复没有逐条通知。%s", check.Spec.Target, int(flapSettle/time.Hour), outages[index], check.LastSummary))
	}
}
