package web

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
)

// trialUser is who the panel acts as when it watches or reverts a trial on
// its own (the person's own access was checked when the trial began).
var trialUser = hosts.User{ID: "trial", Role: "admin"}

// trialReader answers the signals trials watch, from data the panel already
// has: services and Compose projects asked live, probe results from the
// probe store, the 5xx share from the web server's access logs.
type trialReader struct {
	kinds hostsoft.TrialKinds
	exec  *hostexec.Executor
	probe *probe.Service
	// now is for tests.
	now func() time.Time
}

func (r trialReader) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r trialReader) Read(ctx context.Context, target healthwatch.Target, signal healthwatch.Signal, from, to time.Time) ([]healthwatch.Sample, error) {
	name := signal.Name
	switch {
	case strings.HasPrefix(name, "active:"), strings.HasPrefix(name, "compose:"):
		// Asked live: there is no history, and up/down needs none (a service
		// that was down before the change is not watched at all).
		if to.Before(r.clock().Add(-time.Minute)) {
			return nil, nil
		}
		value, _, err := r.kinds.ReadServiceSignal(ctx, target.HostID, name)
		if err != nil {
			return nil, err
		}
		return []healthwatch.Sample{{At: r.clock(), Value: value}}, nil
	case strings.HasPrefix(name, "probe:"):
		if r.probe == nil || r.probe.Store == nil {
			return nil, errors.New("probes unavailable")
		}
		results, err := r.probe.Store.Results(ctx, strings.TrimPrefix(name, "probe:"), from, 5000)
		if err != nil {
			return nil, err
		}
		out := []healthwatch.Sample{}
		for _, result := range results {
			if result.Skipped || result.Node == probe.RunNode || result.At.Before(from) || result.At.After(to) {
				continue
			}
			value := 0.0
			if result.OK {
				value = 1
			}
			out = append(out, healthwatch.Sample{At: result.At, Value: value})
		}
		return out, nil
	case strings.HasPrefix(name, "5xx:"):
		return r.errorShare(ctx, target.HostID, from, to)
	}
	return nil, errors.New("unknown signal " + name)
}

// accessLogScript prints "<time> <status>" for the recent requests of every
// access log it finds (combined log format).
const accessLogScript = `for f in /var/log/nginx/*access*.log /var/log/nginx/*/*access*.log /www/wwwlogs/*.log; do [ -f "$f" ] || continue; tail -n 20000 "$f" | awk '{print $4, $5, $9}'; done; true`

var accessLogLine = regexp.MustCompile(`^\[(\d{2}/[A-Za-z]{3}/\d{4}:\d{2}:\d{2}:\d{2}) ([+-]\d{4})\] (\d{3})$`)

// errorShare is one sample: the 5xx share (percent) of the requests between
// from and to; no requests is 0 %.
func (r trialReader) errorShare(ctx context.Context, hostID string, from, to time.Time) ([]healthwatch.Sample, error) {
	if r.exec == nil {
		return nil, errors.New("host commands unavailable")
	}
	result, err := r.exec.RunRoot(ctx, trialUser, hostID, accessLogScript, time.Minute)
	if err != nil {
		return nil, err
	}
	total, failed := countErrors(result.Output, from, to)
	value := 0.0
	if total > 0 {
		value = float64(failed) * 100 / float64(total)
	}
	return []healthwatch.Sample{{At: to, Value: value}}, nil
}

func countErrors(output string, from, to time.Time) (total, failed int) {
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		match := accessLogLine.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		at, err := time.Parse("02/Jan/2006:15:04:05 -0700", match[1]+" "+match[2])
		if err != nil || at.Before(from) || at.After(to) {
			continue
		}
		total++
		if match[3][0] == '5' {
			failed++
		}
	}
	return total, failed
}

// trialWebSignals are the web-facing signals of a host: the 5xx share of
// its web server and the probes of the sites it serves.
func trialWebSignals(certificates *sitessl.Service, probes *probe.Service) func(hostID string) []healthwatch.Signal {
	return func(hostID string) []healthwatch.Signal {
		signals := []healthwatch.Signal{healthwatch.ErrorRatio(hostID)}
		signals[0].Label = [2]string{"网站 5xx 比例", "the sites' 5xx share"}
		if certificates == nil || probes == nil {
			return signals
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sites, err := certificates.List(ctx, "")
		if err != nil {
			return signals
		}
		domains := map[string]bool{}
		for _, site := range sites {
			if site.HostID == hostID {
				domains[strings.ToLower(site.Domain)] = true
			}
		}
		checks, err := probes.List(ctx)
		if err != nil {
			return signals
		}
		for _, check := range checks {
			if check.Enabled && check.Site != "" && domains[strings.ToLower(check.Site)] && len(signals) < 6 {
				signal := healthwatch.ProbeReachable(check.Site)
				signal.Name = "probe:" + check.ID
				signals = append(signals, signal)
			}
		}
		return signals
	}
}
