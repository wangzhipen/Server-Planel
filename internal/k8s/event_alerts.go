package k8s

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sort"
	"time"
)

// Warning events that keep repeating become one alert: a probe failing, a
// volume that will not mount, a scheduler that finds no node. One-off
// warnings are left to the events list.
const (
	alertWarningEvents     = "WARNING_EVENTS"
	warningEventWindow     = 15 * time.Minute
	warningEventThreshold  = 5
	warningEventAlertLimit = 20
)

func init() {
	panelAlertText[alertWarningEvents] = [2]string{"反复出现的警告事件", "Repeated warning events"}
}

// warningGroup is one object's repeated warning of one reason.
type warningGroup struct {
	Subject string
	Count   int
}

// lastSeen is when an event last happened, from whichever field the
// cluster filled in.
func lastSeen(event map[string]any) time.Time {
	for _, path := range [][]string{{"series", "lastObservedTime"}, {"lastTimestamp"}, {"eventTime"}, {"metadata", "creationTimestamp"}} {
		if value := str(event, path...); value != "" {
			if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
				return at
			}
		}
	}
	return time.Time{}
}

// repeatedWarnings groups the warning events seen within the window by
// object and reason and keeps those seen at least threshold times, most
// frequent first and at most limit of them.
func repeatedWarnings(events []map[string]any, now time.Time, window time.Duration, threshold, limit int) []warningGroup {
	counts := map[string]int{}
	for _, event := range events {
		if str(event, "type") != "Warning" || now.Sub(lastSeen(event)) > window {
			continue
		}
		count := int(num(dig(event, "series", "count")))
		if count <= 0 {
			count = int(num(event["count"]))
		}
		if count <= 0 {
			count = 1
		}
		namespace := str(event, "involvedObject", "namespace")
		if namespace == "" {
			namespace = str(event, "metadata", "namespace")
		}
		subject := fmt.Sprintf("%s/%s %s", str(event, "involvedObject", "kind"), str(event, "involvedObject", "name"), str(event, "reason"))
		if namespace != "" {
			subject = namespace + "/" + subject
		}
		counts[subject] += count
	}
	groups := []warningGroup{}
	for subject, count := range counts {
		if count >= threshold {
			groups = append(groups, warningGroup{Subject: subject, Count: count})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		return groups[i].Count > groups[j].Count || groups[i].Count == groups[j].Count && groups[i].Subject < groups[j].Subject
	})
	if len(groups) > limit {
		groups = groups[:limit]
	}
	return groups
}

// evaluateWarningEvents raises an alert for each repeating warning and
// resolves the ones that stopped. It needs no Prometheus.
func (s *Service) evaluateWarningEvents(ctx context.Context, cluster Cluster) {
	client, err := s.client(ctx, cluster)
	if err != nil {
		return
	}
	resource, _ := LookupResource("events")
	var list struct {
		Items []map[string]any `json:"items"`
	}
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := client.Do(listCtx, Request{Path: resource.Path("", ""), Query: url.Values{"fieldSelector": {"type=Warning"}, "limit": {"1000"}}}, &list); err != nil {
		// Keep the current state; the next round tries again.
		log.Printf("k8s: warning events of %s: %v", cluster.Name, err)
		return
	}
	if s.EventLog != nil && cluster.HostID != "" {
		s.EventLog(ctx, cluster.HostID, cluster.ID, warningLines(list.Items, s.now()))
	}
	zh, en := panelAlertText[alertWarningEvents][0], panelAlertText[alertWarningEvents][1]
	existing, err := s.Store.alerts(ctx, cluster.ID, false)
	if err != nil {
		return
	}
	open := map[string]bool{}
	for _, alert := range existing {
		if alert.Code == alertWarningEvents {
			open[alert.Subject] = true
		}
	}
	// A new alert needs the threshold; an open one stays until the warning
	// stops altogether, so a count hovering around the threshold does not
	// fire and resolve over and over.
	active := map[string]bool{}
	fresh := 0
	for _, group := range repeatedWarnings(list.Items, s.now(), warningEventWindow, 1, len(list.Items)+1) {
		keep := open[group.Subject]
		if !keep && (group.Count < warningEventThreshold || fresh >= warningEventAlertLimit) {
			continue
		}
		if !keep {
			fresh++
		}
		active[group.Subject] = true
		s.transition(ctx, cluster, alertWarningEvents, zh, en, group.Subject, "warning", float64(group.Count), true, 0)
	}
	for subject := range open {
		if !active[subject] {
			s.transition(ctx, cluster, alertWarningEvents, zh, en, subject, "warning", 0, false, 0)
		}
	}
}

// EventLine is one Warning event as an operational log line.
type EventLine struct {
	At      time.Time
	Level   string
	Message string
}

// warningLines turns the Warning events of the last hour into log lines:
// "Reason Kind namespace/name: message (×count)". The log keeps only lines
// newer than its last one, so the same events handed over again are not
// stored twice.
func warningLines(events []map[string]any, now time.Time) []EventLine {
	out := []EventLine{}
	for _, event := range events {
		at := lastSeen(event)
		if at.IsZero() || now.Sub(at) > time.Hour {
			continue
		}
		object := str(event, "involvedObject", "kind") + " "
		if namespace := str(event, "involvedObject", "namespace"); namespace != "" {
			object += namespace + "/"
		}
		object += str(event, "involvedObject", "name")
		message := str(event, "reason") + " " + object + ": " + str(event, "message")
		if count := num(event["count"]); count > 1 {
			message += fmt.Sprintf(" (×%d)", int(count))
		}
		out = append(out, EventLine{At: at, Level: "warning", Message: message})
	}
	return out
}
