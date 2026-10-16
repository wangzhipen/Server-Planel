package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The global map places every probe node and every check target on a world
// map and draws the latest result of each node towards each target.
//
// Nodes are located from the public address the panel sees them at (the
// panel's own egress address, a host's public address, or the address its
// Agent heartbeats come from), and an administrator can pin any node by
// hand. Targets are located from what they resolve to.

// GeoPoint is a place on the map.
type GeoPoint struct {
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Place  string  `json:"place,omitempty"`
	IP     string  `json:"ip,omitempty"`
	Source string  `json:"source"` // auto | manual
}

// MapNode is a probe node with its place (nil when unknown).
type MapNode struct {
	Node
	Address string    `json:"address,omitempty"`
	Geo     *GeoPoint `json:"geo,omitempty"`
}

// MapLink is one node's latest answer for one check.
type MapLink struct {
	Node    string    `json:"node"`
	OK      bool      `json:"ok"`
	Skipped bool      `json:"skipped,omitempty"`
	Latency float64   `json:"latencyMs"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

// MapCheck is a saved check with its target's place and latest results.
type MapCheck struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Target  string    `json:"target"`
	State   string    `json:"state"`
	Enabled bool      `json:"enabled"`
	Geo     *GeoPoint `json:"geo,omitempty"`
	Links   []MapLink `json:"links"`
}

// MapView is everything the map page draws.
type MapView struct {
	Nodes  []MapNode  `json:"nodes"`
	Checks []MapCheck `json:"checks"`
	// Located answers ?locate= for an ad-hoc test target.
	Located *GeoPoint `json:"located,omitempty"`
}

// NodeAddress returns the address a managed host is reached at (its
// configured address); hosts behind NAT fall back to where their Agent
// heartbeats come from.
type NodeAddressFunc func(ctx context.Context, nodeID string) string

var heartbeatAddresses = struct {
	sync.Mutex
	byHost map[string]string
}{byHost: map[string]string{}}

// ObserveNodeAddress records the public address a host's Agent was seen at.
func ObserveNodeAddress(hostID, address string) {
	ip := net.ParseIP(strings.TrimSpace(address))
	if hostID == "" || ip == nil {
		return
	}
	heartbeatAddresses.Lock()
	heartbeatAddresses.byHost[hostID] = ip.String()
	heartbeatAddresses.Unlock()
}

func observedAddress(hostID string) string {
	heartbeatAddresses.Lock()
	defer heartbeatAddresses.Unlock()
	return heartbeatAddresses.byHost[hostID]
}

// panelEgress caches the panel's own public address and place.
var panelEgress = struct {
	sync.Mutex
	info IPInfo
	at   time.Time
	URL  string
}{URL: "http://ip-api.com/json/?lang=zh-CN&fields=status,country,regionName,city,lat,lon,isp,org,as,query"}

func panelLocation(ctx context.Context) (IPInfo, bool) {
	panelEgress.Lock()
	if panelEgress.info.IP != "" && time.Since(panelEgress.at) < 6*time.Hour {
		info := panelEgress.info
		panelEgress.Unlock()
		return info, true
	}
	if !panelEgress.at.IsZero() && panelEgress.info.IP == "" && time.Since(panelEgress.at) < 5*time.Minute {
		panelEgress.Unlock()
		return IPInfo{}, false // failed recently
	}
	endpoint := panelEgress.URL
	panelEgress.Unlock()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return IPInfo{}, false
	}
	info := IPInfo{}
	response, err := (&http.Client{Timeout: 12 * time.Second}).Do(request)
	if err != nil {
		log.Printf("probe map: locating the panel failed: %v", err)
	}
	if err == nil {
		var row struct {
			Status, Country, RegionName, City, ISP, Org, AS, Query string
			Lat, Lon                                              float64
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&row)
		response.Body.Close()
		if row.Status != "success" {
			log.Printf("probe map: locating the panel failed: HTTP %d status %q", response.StatusCode, row.Status)
		}
		if row.Status == "success" {
			country, region, city := cleanPlace(row.Country, row.RegionName, row.City)
			info = IPInfo{IP: row.Query, Country: country, Region: region, City: city, ISP: row.ISP, Org: row.Org, AS: row.AS, Lat: row.Lat, Lon: row.Lon}
		}
	}
	panelEgress.Lock()
	panelEgress.info, panelEgress.at = info, time.Now()
	panelEgress.Unlock()
	return info, info.IP != ""
}

func pointOf(info IPInfo) *GeoPoint {
	if info.Lat == 0 && info.Lon == 0 {
		return nil
	}
	return &GeoPoint{Lat: info.Lat, Lon: info.Lon, Place: info.Location(), IP: info.IP, Source: "auto"}
}

// hostOf returns the host name or address in a check target.
func hostOf(kind, target string) string {
	target = strings.TrimSpace(target)
	if kind == KindHTTP || strings.Contains(target, "://") {
		if parsed, err := url.Parse(target); err == nil && parsed.Hostname() != "" {
			return parsed.Hostname()
		}
	}
	if host, _, err := net.SplitHostPort(target); err == nil {
		return host
	}
	return strings.Trim(target, "[]")
}

// publicIP resolves a host name or address to one public address.
func publicIP(ctx context.Context, host string) string {
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		if reserved(ip) {
			return ""
		}
		return ip.String()
	}
	lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(lookup, "ip", host)
	if err != nil {
		return ""
	}
	chosen := ""
	for _, ip := range ips {
		if reserved(ip) {
			continue
		}
		if ip.To4() != nil {
			return ip.String()
		}
		if chosen == "" {
			chosen = ip.String()
		}
	}
	return chosen
}

const settingLocationPrefix = "map_location:"

// SetNodeLocation pins a node at a place, or clears the pin (nil).
func (s *Service) SetNodeLocation(ctx context.Context, nodeID string, point *GeoPoint) error {
	nodeID = strings.TrimSpace(nodeID)
	known := false
	for _, node := range s.Nodes(ctx) {
		known = known || node.ID == nodeID
	}
	if !known {
		return fmt.Errorf("%w: unknown node %s", ErrInvalid, nodeID)
	}
	if point == nil {
		return s.Store.SetSetting(ctx, settingLocationPrefix+nodeID, "")
	}
	if math.IsNaN(point.Lat) || math.IsNaN(point.Lon) || point.Lat < -90 || point.Lat > 90 || point.Lon < -180 || point.Lon > 180 {
		return fmt.Errorf("%w: location", ErrInvalid)
	}
	pin := GeoPoint{Lat: math.Round(point.Lat*1e4) / 1e4, Lon: math.Round(point.Lon*1e4) / 1e4, Place: clip(strings.TrimSpace(point.Place), 60), Source: "manual"}
	encoded, _ := json.Marshal(pin)
	return s.Store.SetSetting(ctx, settingLocationPrefix+nodeID, string(encoded))
}

func (s *Service) pinnedLocation(ctx context.Context, nodeID string) *GeoPoint {
	raw, err := s.Store.Setting(ctx, settingLocationPrefix+nodeID)
	if err != nil || raw == "" {
		return nil
	}
	var point GeoPoint
	if json.Unmarshal([]byte(raw), &point) != nil {
		return nil
	}
	point.Source = "manual"
	return &point
}

// Map builds the global map: nodes, saved checks and their latest results.
// locate, when set, is also placed (an ad-hoc test target).
func (s *Service) Map(ctx context.Context, locate string) (MapView, error) {
	view := MapView{Nodes: []MapNode{}, Checks: []MapCheck{}}
	nodes := s.Nodes(ctx)
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return view, err
	}
	// Collect every address first so ip-api is asked once.
	nodeIP := map[string]string{}
	panelInfo, panelKnown := IPInfo{}, false
	for _, node := range nodes {
		mapNode := MapNode{Node: node}
		if pin := s.pinnedLocation(ctx, node.ID); pin != nil {
			mapNode.Geo = pin
		}
		switch node.Kind {
		case "panel":
			if !panelKnown {
				panelInfo, panelKnown = s.panelPlace(ctx)
			}
			mapNode.Address = panelInfo.IP
		case "host":
			address := ""
			if s.NodeAddress != nil {
				address = s.NodeAddress(ctx, node.ID)
			}
			ip := publicIP(ctx, address)
			if ip == "" {
				ip = publicIP(ctx, observedAddress(node.ID))
			}
			if ip == "" && address != "" {
				if parsed := net.ParseIP(address); parsed != nil && parsed.IsLoopback() {
					// The panel's own server.
					if !panelKnown {
						panelInfo, panelKnown = s.panelPlace(ctx)
					}
					ip = panelInfo.IP
				}
			}
			mapNode.Address = ip
			nodeIP[node.ID] = ip
		}
		view.Nodes = append(view.Nodes, mapNode)
	}
	targetIP := map[string]string{}
	addresses := []string{}
	for _, ip := range nodeIP {
		if ip != "" {
			addresses = append(addresses, ip)
		}
	}
	for _, check := range checks {
		ip := publicIP(ctx, hostOf(check.Spec.Kind, check.Spec.Target))
		targetIP[check.ID] = ip
		if ip != "" {
			addresses = append(addresses, ip)
		}
	}
	locatedIP := ""
	if locate = strings.TrimSpace(locate); locate != "" {
		locatedIP = publicIP(ctx, hostOf(KindHTTP, locate))
		if locatedIP != "" {
			addresses = append(addresses, locatedIP)
		}
	}
	infos := LookupIPs(ctx, addresses)
	for index := range view.Nodes {
		node := &view.Nodes[index]
		if node.Geo != nil {
			continue
		}
		if node.Kind == "panel" {
			node.Geo = pointOf(panelInfo)
		} else if ip := nodeIP[node.ID]; ip != "" {
			if ip == panelInfo.IP && panelInfo.IP != "" {
				node.Geo = pointOf(panelInfo)
			} else {
				node.Geo = pointOf(infos[ip])
			}
		}
	}
	if locatedIP != "" {
		view.Located = pointOf(infos[locatedIP])
	}
	now := s.now()
	for _, check := range checks {
		mapCheck := MapCheck{ID: check.ID, Name: check.Name, Kind: check.Spec.Kind, Target: check.Spec.Target, State: check.State, Enabled: check.Enabled, Links: []MapLink{}}
		if ip := targetIP[check.ID]; ip != "" {
			mapCheck.Geo = pointOf(infos[ip])
		}
		since := now.Add(-time.Duration(max(check.Interval, 60)*3) * time.Second)
		if recent, err := s.Store.Results(ctx, check.ID, since, 500); err == nil {
			latest := map[string]Result{}
			for _, result := range recent {
				if result.Node != RunNode {
					latest[result.Node] = result
				}
			}
			for _, node := range check.Nodes {
				if result, ok := latest[node]; ok {
					mapCheck.Links = append(mapCheck.Links, MapLink{Node: node, OK: result.OK, Skipped: result.Skipped, Latency: result.Latency, Error: clip(result.Error, 120), At: result.At})
				}
			}
		}
		view.Checks = append(view.Checks, mapCheck)
	}
	return view, nil
}

const settingPanelPlace = "map_panel_place"

// panelPlace locates the panel and remembers the last answer, because the
// free lookup service is sometimes slow from some networks.
func (s *Service) panelPlace(ctx context.Context) (IPInfo, bool) {
	if info, ok := panelLocation(ctx); ok {
		if encoded, err := json.Marshal(info); err == nil {
			_ = s.Store.SetSetting(ctx, settingPanelPlace, string(encoded))
		}
		return info, true
	}
	var info IPInfo
	if raw, err := s.Store.Setting(ctx, settingPanelPlace); err == nil && raw != "" && json.Unmarshal([]byte(raw), &info) == nil && info.IP != "" {
		return info, true
	}
	return IPInfo{}, false
}
