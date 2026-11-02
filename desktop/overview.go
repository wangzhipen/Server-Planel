//go:build windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// All panels at a glance: how many hosts each has online and how many alerts
// are firing, asked of every panel this client is signed in to. It is asked
// only while someone is looking, never in the background.

type panelSummary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Icon    string `json:"icon,omitempty"`
	Status  string `json:"status"` // ok, signedOut, unreachable
	Hosts   int    `json:"hosts"`
	Online  int    `json:"online"`
	Alerts  int    `json:"alerts"`
	Current bool   `json:"current"`
}

// askGateway reads one of the panel's API answers through its gateway, with the login it holds.
func askGateway(gateway *Gateway, path string, into any) (int, error) {
	request, _ := http.NewRequest(http.MethodGet, gateway.origin+path, nil)
	request.AddCookie(&http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
	client := http.Client{Timeout: 12 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, nil
	}
	return response.StatusCode, json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(into)
}

func summarize(gateway *Gateway, summary panelSummary) panelSummary {
	if !gateway.hasSession() {
		summary.Status = "signedOut"
		return summary
	}
	var overview struct {
		Overview struct {
			Hosts struct {
				Total  int `json:"total"`
				Online int `json:"online"`
			} `json:"hosts"`
		} `json:"overview"`
	}
	var alerts struct {
		Alerts []json.RawMessage `json:"alerts"`
	}
	var wait sync.WaitGroup
	var overviewCode, alertsCode int
	var overviewErr, alertsErr error
	wait.Add(2)
	go func() {
		defer wait.Done()
		overviewCode, overviewErr = askGateway(gateway, "/api/v8/monitoring/overview", &overview)
	}()
	go func() {
		defer wait.Done()
		alertsCode, alertsErr = askGateway(gateway, "/api/v8/monitoring/alerts?state=firing", &alerts)
	}()
	wait.Wait()
	switch {
	case overviewCode == http.StatusUnauthorized || alertsCode == http.StatusUnauthorized:
		summary.Status = "signedOut"
	case overviewErr != nil || overviewCode != http.StatusOK:
		summary.Status = "unreachable"
	default:
		summary.Status = "ok"
		summary.Hosts, summary.Online = overview.Overview.Hosts.Total, overview.Overview.Hosts.Online
		if alertsErr == nil && alertsCode == http.StatusOK {
			summary.Alerts = len(alerts.Alerts)
		}
	}
	return summary
}

// sendOverview asks every panel and tells w what they said.
func (a *App) sendOverview(w *Window) {
	type job struct {
		gateway *Gateway
		summary panelSummary
	}
	jobs := []job{}
	for index := range a.config.Panels {
		panel := &a.config.Panels[index]
		summary := panelSummary{ID: panel.ID, Name: panel.label(), URL: panel.URL, Icon: panel.Icon, Current: w.panel != nil && w.panel.ID == panel.ID}
		gateway, err := a.gatewayFor(panel)
		if err != nil {
			summary.Status = "unreachable"
			gateway = nil
		}
		jobs = append(jobs, job{gateway, summary})
	}
	go func() {
		results := make([]panelSummary, len(jobs))
		var wait sync.WaitGroup
		for index, item := range jobs {
			if item.gateway == nil {
				results[index] = item.summary
				continue
			}
			wait.Add(1)
			go func() {
				defer wait.Done()
				results[index] = summarize(item.gateway, item.summary)
			}()
		}
		wait.Wait()
		ui(func() {
			if a.windows[w.hwnd] == w {
				w.emit(map[string]any{"t": "overview", "panels": results})
			}
		})
	}()
}
