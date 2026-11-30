package web

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// A host whose clock is off stamps its samples with the wrong time: the
// panel then sees them as old, judges the host offline and finds no recent
// history. The offset is measured on each Agent report (its envelope time
// against the panel's), samples are moved onto the panel's clock, and an
// alert says the clock is off until it is fixed.
const (
	clockSkewCorrect = time.Minute
	clockSkewAlert   = 2 * time.Minute
)

type clockSkews struct {
	mu     sync.Mutex
	firing map[string]bool
	skew   map[string]time.Duration
	// unsynced is since when a host reports its clock as not synchronised;
	// the zero time once it is.
	unsynced map[string]time.Time
	lateness map[string]bool // the alert is out
}

var agentClocks = &clockSkews{firing: map[string]bool{}}

// AgentClockSkew is how far a host's clock was behind the panel's at its
// latest Agent report (negative: ahead).
func AgentClockSkew(hostID string) (time.Duration, bool) {
	agentClocks.mu.Lock()
	defer agentClocks.mu.Unlock()
	skew, ok := agentClocks.skew[hostID]
	return skew, ok
}

// agentClockSkew is how far the panel's clock is ahead of the Agent's
// (negative when the Agent is ahead).
func agentClockSkew(envelopeTime string, now time.Time) (time.Duration, bool) {
	sent, err := time.Parse(time.RFC3339Nano, envelopeTime)
	if err != nil {
		return 0, false
	}
	return now.Sub(sent), true
}

// correctedSampleTime moves a sample time onto the panel's clock when the
// Agent's clock is off by more than clockSkewCorrect.
func correctedSampleTime(captured time.Time, skew time.Duration) time.Time {
	if captured.IsZero() || skew.Abs() < clockSkewCorrect {
		return captured
	}
	return captured.Add(skew)
}

// stillOff answers the alert reconcile for a clock alert (keyed by host):
// a host not heard from since start-up is left as it is.
func (c *clockSkews) stillOff(hostID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if host, ok := strings.CutPrefix(hostID, clockSyncKey); ok {
		since, seen := c.unsynced[host]
		return !seen || !since.IsZero()
	}
	off, seen := c.firing[hostID]
	return off || !seen
}

// clockSyncKey starts the alert key of a clock that is not synchronised.
const clockSyncKey = "sync:"

// clockUnsyncedAfter is how long a clock may go without synchronisation: a
// host that just started, or whose time server is restarting, is not alerted.
const clockUnsyncedAfter = 2 * time.Hour

// observeSync alerts on a host whose clock nobody keeps right: it may be
// exact today, but it drifts until something breaks.
func (c *clockSkews) observeSync(hub *alerthub.Hub, hostID, hostName string, synced *bool, now time.Time) {
	if hub == nil || hostID == "" || synced == nil {
		return
	}
	c.mu.Lock()
	if c.unsynced == nil {
		c.unsynced, c.lateness = map[string]time.Time{}, map[string]bool{}
	}
	since, seen := c.unsynced[hostID]
	if *synced {
		since = time.Time{}
	} else if since.IsZero() {
		since = now
	}
	c.unsynced[hostID] = since
	late := !since.IsZero() && now.Sub(since) >= clockUnsyncedAfter
	was := c.lateness[hostID]
	c.lateness[hostID] = late
	c.mu.Unlock()
	if late == was && (seen || !*synced) {
		return
	}
	if !late && !was {
		// First report since start-up: close what an earlier run left open.
		if hub.Store == nil {
			return
		}
		if _, open, err := hub.Store.Active(context.Background(), "clock", clockSyncKey+hostID); err != nil || !open {
			return
		}
	}
	if hostName == "" {
		hostName = hostID
	}
	signal := alerthub.Signal{Source: "clock", Key: clockSyncKey + hostID, HostID: hostID, Level: "warning", NoAI: true}
	if late {
		signal.Title = hostName + " 的系统时间没有同步 / Clock not synchronised"
		signal.Text = stamped("这台主机已超过 2 小时没有与时间服务器同步，时间会慢慢走偏，最终影响证书校验、计划任务和监控数据。请在主机的「系统」里开启时间同步，并确认能访问时间服务器（UDP 123）。\nThis host has not synchronised with a time server for over 2 hours; its clock will drift and break certificates, scheduled jobs and monitoring. Turn on time synchronisation on the host's System page and check it can reach a time server (UDP 123).")
	} else {
		signal.Resolved = true
		signal.Title = hostName + " 的系统时间已恢复同步 Clock synchronised again"
	}
	hub.Fire(context.Background(), signal)
}

// observe raises or resolves the host's clock alert on a change.
func (c *clockSkews) observe(hub *alerthub.Hub, hostID, hostName string, skew time.Duration) {
	if hub == nil || hostID == "" {
		return
	}
	off := skew.Abs() >= clockSkewAlert
	c.mu.Lock()
	if c.skew == nil {
		c.skew = map[string]time.Duration{}
	}
	// Network delay is counted in too; below a few seconds it is noise.
	c.skew[hostID] = skew.Round(time.Second)
	was, seen := c.firing[hostID]
	c.firing[hostID] = off
	c.mu.Unlock()
	if seen && was == off {
		return
	}
	if !seen && !off {
		// First report since start-up: close an alert an earlier run left
		// open, and say nothing for a host that was always in sync.
		if hub.Store == nil {
			return
		}
		if _, open, err := hub.Store.Active(context.Background(), "clock", hostID); err != nil || !open {
			return
		}
	}
	if hostName == "" {
		hostName = hostID
	}
	// HostDown: a wrong clock is what makes the host look offline, so the
	// host-offline rule must not hold this alert back.
	signal := alerthub.Signal{Source: "clock", Key: hostID, HostID: hostID, Level: "warning", NoAI: true, HostDown: true}
	if off {
		direction, englishDirection := "慢", "behind"
		if skew < 0 {
			direction, englishDirection = "快", "ahead"
		}
		minutes := math.Round(skew.Abs().Minutes())
		signal.Title = fmt.Sprintf("%s 的系统时间%s了约 %.0f 分钟 / Clock %.0f min %s", hostName, direction, minutes, minutes, englishDirection)
		signal.Text = stamped("主机时间不准会让监控数据、证书校验和计划任务出错（面板已按自己的时间校正这台主机的监控数据）。请在主机上同步时间，例如 chronyc makestep，并确认时间同步服务正常。\nA wrong clock breaks monitoring, certificate checks and scheduled jobs (the panel corrects this host's samples to its own clock). Sync the time on the host, e.g. chronyc makestep, and check the time service.")
	} else {
		signal.Resolved = true
		signal.Title = hostName + " 的系统时间已恢复正常 Clock back in sync"
	}
	hub.Fire(context.Background(), signal)
}
