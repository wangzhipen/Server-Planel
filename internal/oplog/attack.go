package oplog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Website attack summary (log audit design 7.2): access log lines are
// counted per client and day as they arrive (requests, 404s, 5xx and hits
// of a few attack signatures), so the summary never rereads the logs.

var accessLine = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "([A-Z]+) (\S+)[^"]*" (\d{3}) `)

// Signatures, checked on the decoded, lower-cased request target.
var signatures = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"sqli", regexp.MustCompile(`union[\s+]+(all[\s+]+)?select|select.+from.+where|'\s*or\s*'?\d+'?\s*=|sleep\(\d|benchmark\(|information_schema|extractvalue\(`)},
	{"traversal", regexp.MustCompile(`\.\./|\.\.\\|/etc/passwd|/etc/shadow|win\.ini|/proc/self/`)},
	{"sensitive", regexp.MustCompile(`/\.env\b|/\.git/|/\.svn/|wp-config\.php|\.sql(\.gz)?$|\.bak$|/phpmyadmin|/\.ds_store|/server-status|/actuator|/\.aws/|id_rsa`)},
	{"xss", regexp.MustCompile(`<script|javascript:|onerror\s*=|onload\s*=`)},
	{"shell", regexp.MustCompile(`/bin/(ba)?sh|cmd=|;\s*(wget|curl)\s|\$\{jndi:|/cgi-bin/.*\.(sh|pl)|eval\(`)},
}

// AccessRecord is a parsed access log line.
type AccessRecord struct {
	Client     string
	At         time.Time
	Method     string
	Target     string
	Status     int
	Signatures []string
}

// ParseAccess reads a combined-format access log line (nginx, Apache).
func ParseAccess(line string) (AccessRecord, bool) {
	match := accessLine.FindStringSubmatch(line)
	if match == nil {
		return AccessRecord{}, false
	}
	record := AccessRecord{Client: match[1], Method: match[3], Target: match[4]}
	if at, err := time.Parse("02/Jan/2006:15:04:05 -0700", match[2]); err == nil {
		record.At = at.UTC()
	}
	for _, digit := range match[5] {
		record.Status = record.Status*10 + int(digit-'0')
	}
	decoded := record.Target
	for i := 0; i < 2; i++ {
		if next, err := url.QueryUnescape(decoded); err == nil {
			decoded = next
		}
	}
	decoded = strings.ToLower(decoded)
	for _, signature := range signatures {
		if signature.pattern.MatchString(decoded) {
			record.Signatures = append(record.Signatures, signature.name)
		}
	}
	return record, true
}

type attackKey struct{ host, day, client string }

type attackCount struct {
	requests, notFound, serverErrors int64
	signatures                       map[string]int64
	paths                            []string
	first, last                      time.Time
}

type attackBatch map[attackKey]*attackCount

const maxAttackPaths = 5

func (b attackBatch) add(hostID, line string, arrived time.Time) (AccessRecord, bool) {
	record, ok := ParseAccess(line)
	if !ok {
		return record, false
	}
	at := record.At
	if at.IsZero() {
		at = arrived
		record.At = arrived
	}
	key := attackKey{hostID, at.Format("2006-01-02"), clip(record.Client, 64)}
	count := b[key]
	if count == nil {
		count = &attackCount{signatures: map[string]int64{}, first: at, last: at}
		b[key] = count
	}
	count.requests++
	switch {
	case record.Status == 404:
		count.notFound++
	case record.Status >= 500:
		count.serverErrors++
	}
	for _, name := range record.Signatures {
		count.signatures[name]++
	}
	if len(record.Signatures) > 0 && len(count.paths) < maxAttackPaths {
		path := clip(record.Method+" "+record.Target, 200)
		known := false
		for _, have := range count.paths {
			known = known || have == path
		}
		if !known {
			count.paths = append(count.paths, path)
		}
	}
	if at.Before(count.first) {
		count.first = at
	}
	if at.After(count.last) {
		count.last = at
	}
	return record, true
}

// saveAttacksLocked merges a batch's counts into the stored ones.
func (s *Store) saveAttacksLocked(ctx context.Context, batch attackBatch) error {
	for key, count := range batch {
		var requests, notFound, serverErrors int64
		var signatureText, pathText, first, last string
		err := s.DB.QueryRowContext(ctx, `SELECT requests, not_found, server_errors, signatures, paths, first_at, last_at FROM log_attack_stats WHERE host_id = ? AND day = ? AND client = ?`, key.host, key.day, key.client).
			Scan(&requests, &notFound, &serverErrors, &signatureText, &pathText, &first, &last)
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		stored := map[string]int64{}
		paths := []string{}
		if exists {
			_ = json.Unmarshal([]byte(signatureText), &stored)
			_ = json.Unmarshal([]byte(pathText), &paths)
			if at := parseStamp(first); !at.IsZero() && at.Before(count.first) {
				count.first = at
			}
			if at := parseStamp(last); at.After(count.last) {
				count.last = at
			}
		}
		for name, hits := range count.signatures {
			stored[name] += hits
		}
		for _, path := range count.paths {
			if len(paths) >= maxAttackPaths {
				break
			}
			known := false
			for _, have := range paths {
				known = known || have == path
			}
			if !known {
				paths = append(paths, path)
			}
		}
		signatureRaw, _ := json.Marshal(stored)
		pathRaw, _ := json.Marshal(paths)
		if exists {
			_, err = s.DB.ExecContext(ctx, `UPDATE log_attack_stats SET requests = ?, not_found = ?, server_errors = ?, signatures = ?, paths = ?, first_at = ?, last_at = ? WHERE host_id = ? AND day = ? AND client = ?`,
				requests+count.requests, notFound+count.notFound, serverErrors+count.serverErrors, string(signatureRaw), string(pathRaw), stamp(count.first), stamp(count.last), key.host, key.day, key.client)
		} else {
			_, err = s.DB.ExecContext(ctx, `INSERT INTO log_attack_stats (host_id, day, client, requests, not_found, server_errors, signatures, paths, first_at, last_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				key.host, key.day, key.client, count.requests, count.notFound, count.serverErrors, string(signatureRaw), string(pathRaw), stamp(count.first), stamp(count.last))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Attacker is one client's traffic over the summary's days.
type Attacker struct {
	HostID       string           `json:"hostId"`
	Client       string           `json:"client"`
	Requests     int64            `json:"requests"`
	NotFound     int64            `json:"notFound"`
	ServerErrors int64            `json:"serverErrors"`
	Signatures   map[string]int64 `json:"signatures"`
	Paths        []string         `json:"paths"`
	FirstAt      time.Time        `json:"firstAt"`
	LastAt       time.Time        `json:"lastAt"`
	// Flagged: attack signatures hit 10 times, or 100 or more 404s in a day.
	Flagged bool `json:"flagged"`
	score   int64
}

// AttackDay is one day's totals.
type AttackDay struct {
	Day        string `json:"day"`
	Requests   int64  `json:"requests"`
	NotFound   int64  `json:"notFound"`
	Signatures int64  `json:"signatures"`
	Clients    int64  `json:"clients"`
}

// AttackSummary is what the access logs of some hosts show.
type AttackSummary struct {
	Days      []AttackDay `json:"days"`
	Attackers []Attacker  `json:"attackers"`
	Sources   int         `json:"sources"`
}

// Attacks summarises the last days (1–30) of the given hosts (nil: all).
func (s *Store) Attacks(ctx context.Context, hosts []string, days int) (AttackSummary, error) {
	out := AttackSummary{Days: []AttackDay{}, Attackers: []Attacker{}}
	days = min(max(days, 1), 30)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return out, err
	}
	if hosts != nil && len(hosts) == 0 {
		return out, nil
	}
	since := s.now().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	query, args := `SELECT host_id, day, client, requests, not_found, server_errors, signatures, paths, first_at, last_at FROM log_attack_stats WHERE day >= ?`, []any{since}
	sourceQuery, sourceArgs := `SELECT COUNT(*) FROM log_ops_sources WHERE kind = 'access'`, []any{}
	if hosts != nil {
		query += ` AND host_id IN (` + placeholders(len(hosts)) + `)`
		sourceQuery += ` AND host_id IN (` + placeholders(len(hosts)) + `)`
		for _, id := range hosts {
			args, sourceArgs = append(args, id), append(sourceArgs, id)
		}
	}
	if err := s.DB.QueryRowContext(ctx, sourceQuery, sourceArgs...).Scan(&out.Sources); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	byDay := map[string]*AttackDay{}
	byClient := map[string]*Attacker{}
	for rows.Next() {
		var host, day, client, signatureText, pathText, first, last string
		var requests, notFound, serverErrors int64
		if err := rows.Scan(&host, &day, &client, &requests, &notFound, &serverErrors, &signatureText, &pathText, &first, &last); err != nil {
			return out, err
		}
		hits := map[string]int64{}
		paths := []string{}
		_ = json.Unmarshal([]byte(signatureText), &hits)
		_ = json.Unmarshal([]byte(pathText), &paths)
		total := int64(0)
		for _, value := range hits {
			total += value
		}
		totals := byDay[day]
		if totals == nil {
			totals = &AttackDay{Day: day}
			byDay[day] = totals
		}
		totals.Requests += requests
		totals.NotFound += notFound
		totals.Signatures += total
		totals.Clients++
		key := host + "|" + client
		attacker := byClient[key]
		if attacker == nil {
			attacker = &Attacker{HostID: host, Client: client, Signatures: map[string]int64{}, Paths: []string{}, FirstAt: parseStamp(first), LastAt: parseStamp(last)}
			byClient[key] = attacker
		}
		attacker.Requests += requests
		attacker.NotFound += notFound
		attacker.ServerErrors += serverErrors
		for name, value := range hits {
			attacker.Signatures[name] += value
		}
		for _, path := range paths {
			if len(attacker.Paths) < maxAttackPaths {
				attacker.Paths = append(attacker.Paths, path)
			}
		}
		if at := parseStamp(first); at.Before(attacker.FirstAt) {
			attacker.FirstAt = at
		}
		if at := parseStamp(last); at.After(attacker.LastAt) {
			attacker.LastAt = at
		}
		if total >= 10 || notFound >= 100 {
			attacker.Flagged = true
		}
		attacker.score += total*10 + notFound
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, totals := range byDay {
		out.Days = append(out.Days, *totals)
	}
	sort.Slice(out.Days, func(i, j int) bool { return out.Days[i].Day < out.Days[j].Day })
	for _, attacker := range byClient {
		if attacker.score > 0 {
			out.Attackers = append(out.Attackers, *attacker)
		}
	}
	sort.SliceStable(out.Attackers, func(i, j int) bool {
		if out.Attackers[i].Flagged != out.Attackers[j].Flagged {
			return out.Attackers[i].Flagged
		}
		return out.Attackers[i].score > out.Attackers[j].score
	})
	if len(out.Attackers) > 50 {
		out.Attackers = out.Attackers[:50]
	}
	return out, nil
}
