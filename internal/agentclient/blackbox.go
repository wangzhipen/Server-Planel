package agentclient

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

// BlackboxCapability tells the panel this Agent keeps a black box (O2).
const BlackboxCapability = "blackbox"

// blackboxSampler reads the host: one reading, the top processes, and the
// OOM kill counter. Only Linux has one.
type blackboxSampler interface {
	Point(now time.Time) []float64
	Top(now time.Time) blackbox.Top
	OOMKills() (uint64, bool)
	BootID() string
	Small() bool
}

// blackboxDir is the black box's folder beside the log shipping state.
func blackboxDir(configPath string) string {
	return filepath.Join(filepath.Dir(logShipDir(configPath)), "blackbox")
}

// runBlackbox records until ctx ends, seals what is asked for and checks
// in with the panel every 20 seconds. stopped is closed after the recorder
// has been stopped cleanly.
func runBlackbox(ctx context.Context, config Config, recorder *blackbox.Recorder, sampler blackboxSampler, stopped chan<- struct{}) {
	defer close(stopped)
	if unclean, err := recorder.Start(sampler.BootID()); err != nil {
		log.Printf("black box: %v", err)
		return
	} else if unclean {
		log.Printf("black box: the last boot ended without a clean stop; sealed the last half hour")
	}
	interval := time.Duration(recorder.Interval) * time.Second
	tick := time.NewTicker(interval)
	defer tick.Stop()
	var lastTop, lastCheck, lastSend time.Time
	oomBase, oomKnown := sampler.OOMKills()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			recorder.Stop()
			return
		case now := <-tick.C:
			if err := recorder.Record(sampler.Point(now)); err != nil && failures < 3 {
				failures++
				log.Printf("black box: %v", err)
			}
			if now.Sub(lastTop) >= 10*time.Second {
				lastTop = now
				_ = recorder.RecordTop(sampler.Top(now))
			}
			if now.Sub(lastCheck) >= 10*time.Second {
				lastCheck = now
				if kills, ok := sampler.OOMKills(); ok && oomKnown && kills > oomBase {
					recorder.Request(blackbox.ReasonOOM, "", now)
					oomBase = kills
				} else if ok {
					oomBase, oomKnown = kills, true
				}
				recorder.Due(false)
			}
			if now.Sub(lastSend) >= 20*time.Second {
				lastSend = now
				checkInBlackbox(ctx, config, recorder)
			}
		}
	}
}

// checkInBlackbox sends the oldest sealed segment (or nothing) and takes
// the seal requests the panel has for this host.
func checkInBlackbox(ctx context.Context, config Config, recorder *blackbox.Recorder) {
	sealed := recorder.Sealed()
	payload := protocol.BlackboxRequest{Sealed: len(sealed), Pending: recorder.Pending(), Interval: recorder.Interval}
	name := ""
	if len(sealed) > 0 {
		name = sealed[0]
		segment, err := recorder.Load(name)
		if err != nil {
			// A file that cannot be read is not sent again.
			recorder.Uploaded(name)
			name = ""
		} else if data, err := json.Marshal(segment); err == nil {
			payload.Segment = data
		}
	}
	client, err := NewHTTPClient(config)
	if err != nil {
		return
	}
	defer client.CloseIdleConnections()
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := Blackbox(sendCtx, client, config, payload)
	if err != nil {
		return
	}
	if name != "" && (response.Stored || response.Rejected) {
		recorder.Uploaded(name)
	}
	for _, request := range response.Requests {
		at, err := time.Parse(time.RFC3339, request.At)
		if err != nil || !blackbox.ValidReason(request.Reason) {
			continue
		}
		recorder.Request(request.Reason, request.Detail, at)
	}
}
