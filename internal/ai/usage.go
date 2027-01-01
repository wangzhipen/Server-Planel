package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// usageMeter adds up the tokens of every provider call made for one chat
// turn (a tool loop makes several). Providers report usage in the last
// stream chunk when asked with stream_options.include_usage, or in the
// "usage" object of a JSON response; when a provider reports nothing the
// meter falls back to an estimate from the bytes sent and received.
type usageMeter struct {
	mu            sync.Mutex
	prompt        int64
	completion    int64
	total         int64
	cached        int64
	written       int64
	reported      bool
	pending       bool // current request has no provider usage yet
	estimated     bool // at least one earlier response had no usage
	requestBytes  int64
	responseBytes int64
	calls         int
	recorded      bool
	// tokenCap ends a run that spent this many tokens (0: no cap).
	tokenCap int64
	// Children have their own usage records. Track their reservations and
	// settled spend separately so Totals never charges them a second time.
	guard     *budgetGuard
	reserved  TaskSpend
	delegated TaskSpend
	choice    modelChoice
	previous  []modelUsageSegment // allocated only when switching providers/models
}

type modelUsageSegment struct {
	cached, written int64
	modelChoice
	prompt, completion, total int64
	reported                  bool
}

func (m *usageMeter) setCap(limit int64) {
	if m != nil && limit > 0 {
		m.mu.Lock()
		m.tokenCap = limit
		m.mu.Unlock()
	}
}

// overCap says whether the run spent its own budget.
func (m *usageMeter) overCap() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokenCap <= 0 {
		return false
	}
	_, _, total, _ := m.totalsLocked()
	return total+m.delegated.Tokens >= m.tokenCap
}

type usageMeterKey struct{}

func withUsageMeter(ctx context.Context) (context.Context, *usageMeter) {
	if meter, ok := ctx.Value(usageMeterKey{}).(*usageMeter); ok && meter != nil {
		return ctx, meter
	}
	meter := &usageMeter{}
	return context.WithValue(ctx, usageMeterKey{}, meter), meter
}

func meterFrom(ctx context.Context) *usageMeter {
	meter, _ := ctx.Value(usageMeterKey{}).(*usageMeter)
	return meter
}

// Count rejected attempts for failure reporting, but only estimate missing
// usage for accepted requests. A 400 for an unsupported option may be retried
// with nearly the same prompt. Charging both can exhaust the budget by itself.
func (m *usageMeter) do(client *http.Client, req *http.Request, size int) (*http.Response, error) {
	res, err := client.Do(req)
	if err == nil && res.StatusCode >= 200 && res.StatusCode < 300 {
		m.request(size)
	} else if m != nil {
		m.mu.Lock()
		m.calls++
		m.mu.Unlock()
	}
	return res, err
}

func (m *usageMeter) request(size int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	// Keep earlier estimates even when a later round supplies usage.
	if m.pending {
		m.prompt, m.completion, m.total, _ = m.activeTotalsLocked()
		m.estimated = true
	}
	m.pending = true
	m.requestBytes, m.responseBytes = int64(size), 0
	m.calls++
	m.mu.Unlock()
}

func (m *usageMeter) observe(usage map[string]any) { m.observeSnapshot(usage, nil) }

// Each upstream response owns its cumulative counters. Repeated snapshots
// replace the preceding values, never those of a different tool round.
type usageSnapshot struct{ prompt, completion, total, cached, written int64 }

func (m *usageMeter) observeSnapshot(usage map[string]any, last *usageSnapshot) {
	if m == nil || usage == nil {
		return
	}
	number := func(keys ...string) int64 {
		for _, key := range keys {
			if value, ok := usage[key].(float64); ok && value > 0 {
				return int64(value)
			}
		}
		return 0
	}
	prompt := number("prompt_tokens", "input_tokens")
	completion := number("completion_tokens", "output_tokens")
	total := number("total_tokens")
	if total == 0 {
		total = prompt + completion
	}
	if total == 0 {
		return
	}
	if prompt == 0 && completion == 0 {
		prompt = total
	}
	m.mu.Lock()
	cached := cachedTokens(usage)
	written := number("cache_creation_input_tokens")
	if last != nil {
		if total < last.total {
			m.mu.Unlock()
			return
		}
		if prompt == total && completion == 0 && last.completion > 0 && total == last.total {
			prompt, completion = last.prompt, last.completion
		}
		if cached == 0 {
			cached = last.cached
		}
		if written == 0 {
			written = last.written
		}
		prev := *last
		*last = usageSnapshot{prompt, completion, total, cached, written}
		prompt -= prev.prompt
		completion -= prev.completion
		total -= prev.total
		cached -= prev.cached
		written -= prev.written
	}
	m.cached += cached
	m.written += written
	m.prompt += prompt
	m.completion += completion
	m.total += total
	m.reported = true
	m.pending = false
	m.mu.Unlock()
}

// cachedTokens is the part of the prompt the provider served from its
// prompt cache, under the names DeepSeek, OpenAI and Anthropic use.
func cachedTokens(usage map[string]any) int64 {
	if value, ok := usage["prompt_cache_hit_tokens"].(float64); ok && value > 0 {
		return int64(value)
	}
	if value, ok := usage["cache_read_input_tokens"].(float64); ok && value > 0 {
		return int64(value)
	}
	if details, ok := usage["prompt_tokens_details"].(map[string]any); ok {
		if value, ok := details["cached_tokens"].(float64); ok && value > 0 {
			return int64(value)
		}
	}
	return 0
}

// Cached returns the prompt tokens served from the provider cache.
func (m *usageMeter) Cached() int64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.cached
	for _, part := range m.previous {
		n += part.cached
	}
	return n
}

// tokensPerByte is a deliberately rough estimate: about one token per CJK
// character (three bytes) and per four ASCII characters.
const bytesPerToken = 3.2

// Totals returns prompt, completion and total tokens and whether they were
// reported by the provider (false means estimated).
func (m *usageMeter) Totals() (int64, int64, int64, bool) {
	if m == nil {
		return 0, 0, 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.totalsLocked()
}

func (m *usageMeter) totalsLocked() (int64, int64, int64, bool) {
	prompt, completion, total, reported := m.activeTotalsLocked()
	for _, part := range m.previous {
		reported = part.reported && (reported || total == 0)
		prompt += part.prompt
		completion += part.completion
		total += part.total
	}
	return prompt, completion, total, reported
}

func (m *usageMeter) activeTotalsLocked() (int64, int64, int64, bool) {
	if !m.pending {
		return m.prompt, m.completion, m.total, m.reported && !m.estimated
	}
	p := int64(float64(m.requestBytes) / bytesPerToken)
	c := int64(float64(m.responseBytes) / bytesPerToken)
	return m.prompt + p, m.completion + c, m.total + p + c, false
}

func (m *usageMeter) segmentLocked() modelUsageSegment {
	p, c, total, reported := m.activeTotalsLocked()
	return modelUsageSegment{m.cached, m.written, m.choice, p, c, total, reported}
}

// usageReader passes a provider response through unchanged while picking
// the usage object out of it: per "data:" line for a stream, or from the
// whole body for a JSON answer.
type usageReader struct {
	decoded  bool
	snapshot usageSnapshot
	frame    providerEvent
	finished bool
	reader   io.Reader
	meter    *usageMeter
	stream   bool
	line     bytes.Buffer
	body     bytes.Buffer
}

func meteredBody(ctx context.Context, body io.Reader, contentType string) io.Reader {
	meter := meterFrom(ctx)
	if meter == nil {
		return body
	}
	return &usageReader{reader: body, meter: meter, stream: strings.Contains(strings.ToLower(contentType), "text/event-stream")}
}

// Use the decoder's parsed events for metering. Raw body consumers still
// need the reader-based path. Attach once, before scanning the first byte.
func streamObserver(reader io.Reader) *usageReader {
	if first, ok := reader.(*firstByteReader); ok {
		reader = first.Reader
	}
	if r, ok := reader.(*usageReader); ok && r.stream {
		r.decoded = true
		return r
	}
	return nil
}

func (r *usageReader) Read(p []byte) (int, error) {
	if r.decoded {
		return r.reader.Read(p)
	}
	n, err := r.reader.Read(p)
	if n > 0 {
		chunk := p[:n]
		if r.stream {
			for len(chunk) > 0 {
				index := bytes.IndexByte(chunk, '\n')
				if index < 0 {
					if r.line.Len() < 1<<20 {
						r.line.Write(chunk)
					}
					break
				}
				r.line.Write(chunk[:index])
				r.scanLine(r.line.Bytes())
				r.line.Reset()
				chunk = chunk[index+1:]
			}
		} else if r.body.Len() < maxProviderBody {
			r.body.Write(chunk)
		}
	}
	if err == io.EOF {
		if r.stream && r.line.Len() > 0 {
			r.scanLine(r.line.Bytes())
			r.line.Reset()
		}
		if !r.stream && r.body.Len() > 0 {
			var payload map[string]any
			if json.Unmarshal(r.body.Bytes(), &payload) == nil {
				r.observe(payload)
			}
			r.body.Reset()
		}
	}
	return n, err
}

func (r *usageReader) scanLine(line []byte) {
	if r.finished {
		return
	}
	payload, done, err := r.frame.take(line)
	r.finished = done || err != nil
	if payload != nil {
		r.observe(payload)
	}
}

func (r *usageReader) observe(payload map[string]any) {
	if usage, ok := payload["usage"].(map[string]any); ok {
		r.meter.observeSnapshot(usage, &r.snapshot)
	}
	content, reasoning := providerDelta(payload)
	size := len(content) + len(reasoning)
	if choices, ok := payload["choices"].([]any); ok && len(choices) > 0 {
		choice, _ := choices[0].(map[string]any)
		for _, field := range []string{"message", "delta"} {
			msg, _ := choice[field].(map[string]any)
			calls, _ := msg["tool_calls"].([]any)
			for _, raw := range calls {
				call, _ := raw.(map[string]any)
				fn, _ := call["function"].(map[string]any)
				size += len(textValue(fn["arguments"])) + len(textValue(fn["name"]))
			}
		}
	}
	if size > 0 {
		r.meter.mu.Lock()
		r.meter.responseBytes += int64(size)
		r.meter.mu.Unlock()
	}
}

// wantsUsageOption reports whether stream_options may be sent to a
// model and connection fingerprint. Temporary rejections expire.
func (s *Service) wantsUsageOption(providerID string) bool {
	if s == nil {
		return false
	}
	value, known := s.usageOpt.Load(providerID)
	return !known || !time.Now().Before(value.(time.Time))
}

func (s *Service) rejectUsageOption(providerID string) {
	if s != nil {
		s.usageOpt.Store(providerID, time.Now().Add(time.Hour))
	}
}

func (s *Service) addUsageOption(payload map[string]any, providerID string) {
	if streaming, _ := payload["stream"].(bool); streaming && s.wantsUsageOption(providerID) {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
}

// Budget is the panel-wide monthly token limit; zero means unlimited.
type Budget struct {
	MonthlyTokens int64 `json:"monthlyTokens"`
	// WarnPercent sends no notification on its own; the usage view shows the
	// budget turning amber once it is crossed.
	WarnPercent int `json:"warnPercent,omitempty"`
	// Currency and Prices turn token counts into an estimated cost; a save
	// that leaves Prices out keeps the saved ones.
	Currency string       `json:"currency,omitempty"`
	Prices   []ModelPrice `json:"prices,omitempty"`
}

var ErrBudgetExceeded = errorText("AI monthly token budget exhausted")

func monthStart(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (s *Service) Budget(ctx context.Context) Budget {
	var budget Budget
	_ = s.Setting(ctx, "budget", &budget)
	if budget.WarnPercent <= 0 || budget.WarnPercent > 100 {
		budget.WarnPercent = 80
	}
	return budget
}

func (s *Service) SetBudget(ctx context.Context, budget Budget) (Budget, error) {
	if budget.MonthlyTokens < 0 {
		return Budget{}, ErrInvalid
	}
	if budget.WarnPercent < 0 || budget.WarnPercent > 100 {
		return Budget{}, ErrInvalid
	}
	budget.Currency = strings.ToUpper(strings.TrimSpace(budget.Currency))
	if len(budget.Currency) > 8 {
		return Budget{}, ErrInvalid
	}
	saved := s.Budget(ctx)
	if budget.Prices == nil {
		budget.Prices = saved.Prices
	}
	if budget.Currency == "" {
		budget.Currency = saved.Currency
	}
	prices, err := normalizePrices(budget.Prices)
	if err != nil {
		return Budget{}, err
	}
	budget.Prices = prices
	return budget, s.SetSetting(ctx, "budget", budget)
}

// MonthTokens is the tokens used since the start of this month.
func (s *Service) MonthTokens(ctx context.Context) int64 {
	if s.ready() != nil {
		return 0
	}
	return s.monthTokens(ctx)
}

func (s *Service) monthTokens(ctx context.Context) int64 {
	var total int64
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_tokens),0) FROM ai_usage_records WHERE created_at >= ?`, formatTime(monthStart(s.cfg.Now()))).Scan(&total)
	return total
}

func (s *Service) checkBudget(ctx context.Context) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	var budget Budget
	if err := s.Setting(ctx, "budget", &budget); err != nil {
		return fmt.Errorf("AI budget unavailable: %w", err)
	}
	var total int64
	if budget.MonthlyTokens > 0 {
		if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_tokens),0) FROM ai_usage_records WHERE created_at >= ?`, formatTime(monthStart(s.cfg.Now()))).Scan(&total); err != nil {
			return fmt.Errorf("AI usage unavailable: %w", err)
		}
	}
	if budget.MonthlyTokens > 0 && total >= budget.MonthlyTokens {
		return ErrBudgetExceeded
	}
	return nil
}

// UsageDay is one day of token use.
type UsageDay struct {
	Day       string `json:"day"`
	Requests  int    `json:"requests"`
	Tokens    int64  `json:"tokens"`
	Failures  int    `json:"failures"`
	Estimated int    `json:"estimated"`
}

type UsageModel struct {
	MonthRead  int64  `json:"monthCacheReadTokens"`
	MonthWrite int64  `json:"monthCacheWriteTokens"`
	ProviderID string `json:"providerId"`
	// ProviderName is the provider's display name, so two providers serving
	// the same model can be told apart.
	ProviderName string `json:"providerName,omitempty"`
	Model        string `json:"model"`
	Requests     int    `json:"requests"`
	Tokens       int64  `json:"tokens"`
	Failures     int    `json:"failures"`
	// Days holds this model's tokens per day, aligned with UsageReport.Days.
	Days []int64 `json:"days"`
	// MonthTokens is this model's share of the current month.
	MonthTokens int64 `json:"monthTokens"`
	// MonthCost is the estimated cost of this month's tokens; nil when the
	// model has no price.
	MonthCost *float64 `json:"monthCost,omitempty"`
}

// UsageReport is the panel-wide view used by the usage page: this month's
// total against the budget, per day and per model.
type UsageReport struct {
	Budget      Budget `json:"budget"`
	MonthTokens int64  `json:"monthTokens"`
	// MonthCachedTokens is the part of this month's prompt tokens that the
	// provider served from its prompt cache (billed at a discount).
	MonthCachedTokens int64        `json:"monthCachedTokens"`
	Requests          int          `json:"requests"`
	Failures          int          `json:"failures"`
	Days              []UsageDay   `json:"days"`
	Models            []UsageModel `json:"models"`
	Since             time.Time    `json:"since"`
	// MonthCost adds up the priced models; UnpricedModels counts models used
	// this month that have no price, so the total is known to be partial.
	MonthCost      float64 `json:"monthCost"`
	Currency       string  `json:"currency"`
	UnpricedModels int     `json:"unpricedModels"`
	// Months is the last usageMonths calendar months, oldest first, the
	// current month last, each priced with today's prices.
	Months []UsageMonth `json:"months"`
}

// UsageMonth is one calendar month's total.
type UsageMonth struct {
	Month    string  `json:"month"` // 2006-01
	Tokens   int64   `json:"tokens"`
	Requests int     `json:"requests"`
	Failures int     `json:"failures"`
	Cost     float64 `json:"cost"`
	// Unpriced counts the models used that month with no price, so Cost is
	// known to leave them out.
	Unpriced int `json:"unpriced"`
}

const usageMonths = 6

func minTimeForUsage(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func cacheSelect() string {
	if usagePurposeReady.Load() {
		return ",cache_read_tokens,cache_write_tokens"
	}
	return ",0,0"
}
func (s *Service) UsageReport(ctx context.Context, days int) (UsageReport, error) {
	if err := s.ready(); err != nil {
		return UsageReport{}, err
	}
	if days < 1 || days > 90 {
		days = 30
	}
	now := s.cfg.Now().UTC()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	report := UsageReport{Budget: s.Budget(ctx), MonthTokens: s.monthTokens(ctx), Days: []UsageDay{}, Models: []UsageModel{}, Since: since}
	report.Currency = report.Budget.Currency
	if report.Currency == "" {
		report.Currency = "CNY"
	}
	if s.extensions() {
		_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cached_tokens),0) FROM ai_usage_cache WHERE created_at >= ?`, formatTime(monthStart(now))).Scan(&report.MonthCachedTokens)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT created_at, provider_id, model, COALESCE(total_tokens,0), COALESCE(prompt_tokens,0), COALESCE(completion_tokens,0), success, error_code`+cacheSelect()+` FROM ai_usage_records WHERE created_at >= ?`, formatTime(minTimeForUsage(since, monthStart(now))))
	if err != nil {
		return UsageReport{}, err
	}
	defer rows.Close()
	byDay := map[string]*UsageDay{}
	byModel := map[string]*UsageModel{}
	modelDays := map[string]map[string]int64{}
	monthPrompt, monthCompletion := map[string]int64{}, map[string]int64{}
	month := monthStart(now)
	for rows.Next() {
		var created any
		var providerID, model, code string
		var tokens, prompt, completion, cached, written int64
		var success any
		if err := rows.Scan(&created, &providerID, &model, &tokens, &prompt, &completion, &success, &code, &cached, &written); err != nil {
			return UsageReport{}, err
		}
		at := scanTime(created)
		day := at.UTC().Format("2006-01-02")
		entry := byDay[day]
		if entry == nil {
			entry = &UsageDay{Day: day}
			byDay[day] = entry
		}
		key := providerID + "\x00" + model
		item := byModel[key]
		if item == nil {
			item = &UsageModel{ProviderID: providerID, Model: model}
			byModel[key] = item
		}
		if !at.Before(month) {
			item.MonthTokens += tokens
			item.MonthRead += cached
			item.MonthWrite += written
			if prompt == 0 && completion == 0 {
				prompt = tokens
			}
			monthPrompt[key] += prompt
			monthCompletion[key] += completion
		}
		if at.Before(since) {
			continue
		}
		entry.Requests++
		entry.Tokens += tokens
		ok := truthy(success)
		if !ok {
			entry.Failures++
			report.Failures++
		}
		if code == usageEstimatedCode {
			entry.Estimated++
		}
		report.Requests++
		item.Requests++
		item.Tokens += tokens
		if !ok {
			item.Failures++
		}
		if modelDays[key] == nil {
			modelDays[key] = map[string]int64{}
		}
		modelDays[key][day] += tokens
	}
	for day := since; !day.After(now); day = day.AddDate(0, 0, 1) {
		key := day.Format("2006-01-02")
		if entry := byDay[key]; entry != nil {
			report.Days = append(report.Days, *entry)
		} else {
			report.Days = append(report.Days, UsageDay{Day: key})
		}
	}
	for key, item := range byModel {
		item.Days = make([]int64, len(report.Days))
		for i, day := range report.Days {
			item.Days[i] = modelDays[key][day.Day]
		}
		if price, ok := priceFor(report.Budget.Prices, item.ProviderID, item.Model); ok {
			cost := cacheCost(price, monthPrompt[key], monthCompletion[key], item.MonthRead, item.MonthWrite)
			item.MonthCost = &cost
			report.MonthCost += cost
		} else if item.MonthTokens > 0 {
			report.UnpricedModels++
		}
		report.Models = append(report.Models, *item)
	}
	sortModels(report.Models)
	if err := rows.Err(); err != nil {
		return report, err
	}
	months, err := s.usageMonths(ctx, now, report.Budget.Prices)
	if err != nil {
		return report, err
	}
	report.Months = months
	names := s.providerNames(ctx)
	for index := range report.Models {
		report.Models[index].ProviderName = names[report.Models[index].ProviderID]
	}
	return report, nil
}

// usageMonths adds up the last usageMonths calendar months per model and
// prices each with today's prices.
func (s *Service) usageMonths(ctx context.Context, now time.Time, prices []ModelPrice) ([]UsageMonth, error) {
	first := monthStart(now).AddDate(0, -(usageMonths - 1), 0)
	months := make([]UsageMonth, usageMonths)
	index := map[string]int{}
	for i := range months {
		months[i].Month = first.AddDate(0, i, 0).Format("2006-01")
		index[months[i].Month] = i
	}
	type modelTotal struct{ prompt, completion, cached, written int64 }
	perModel := make([]map[[2]string]*modelTotal, usageMonths)
	rows, err := s.db.QueryContext(ctx, `SELECT created_at, provider_id, model, COALESCE(total_tokens,0), COALESCE(prompt_tokens,0), COALESCE(completion_tokens,0), success`+cacheSelect()+` FROM ai_usage_records WHERE created_at >= ?`, formatTime(first))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var created, success any
		var providerID, model string
		var tokens, prompt, completion, cached, written int64
		if err := rows.Scan(&created, &providerID, &model, &tokens, &prompt, &completion, &success, &cached, &written); err != nil {
			return nil, err
		}
		i, ok := index[scanTime(created).UTC().Format("2006-01")]
		if !ok {
			continue
		}
		months[i].Tokens += tokens
		months[i].Requests++
		if !truthy(success) {
			months[i].Failures++
		}
		if prompt == 0 && completion == 0 {
			prompt = tokens
		}
		if perModel[i] == nil {
			perModel[i] = map[[2]string]*modelTotal{}
		}
		key := [2]string{providerID, model}
		total := perModel[i][key]
		if total == nil {
			total = &modelTotal{}
			perModel[i][key] = total
		}
		total.prompt += prompt
		total.completion += completion
		total.cached += cached
		total.written += written
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range months {
		for key, total := range perModel[i] {
			if price, ok := priceFor(prices, key[0], key[1]); ok {
				months[i].Cost += cacheCost(price, total.prompt, total.completion, total.cached, total.written)
			} else if total.prompt+total.completion > 0 {
				months[i].Unpriced++
			}
		}
	}
	return months, nil
}

// providerNames maps provider ids to their names; best effort.
func (s *Service) providerNames(ctx context.Context) map[string]string {
	names := map[string]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT id,name FROM ai_providers`)
	if err != nil {
		return names
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil && name != "" {
			names[id] = name
		}
	}
	return names
}

const usageEstimatedCode = "usage_estimated"

func scanTime(value any) time.Time {
	switch typed := value.(type) {
	case time.Time:
		return typed
	case string:
		at, _ := time.Parse(time.RFC3339Nano, typed)
		return at
	case []byte:
		at, _ := time.Parse(time.RFC3339Nano, string(typed))
		return at
	}
	return time.Time{}
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case int64:
		return typed != 0
	case int:
		return typed != 0
	case string:
		return typed == "1" || typed == "true" || typed == "t"
	case []byte:
		return string(typed) == "1" || string(typed) == "true" || string(typed) == "t"
	}
	return false
}

func sortModels(items []UsageModel) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Tokens > items[j-1].Tokens; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// recordTurnUsage stores the usage of one chat turn once, with the tokens
// the meter collected over all of its provider calls.
func (s *Service) recordTurnUsage(ctx context.Context, record usageRecord) error {
	meter := meterFrom(ctx)
	var previous []modelUsageSegment
	if meter != nil {
		meter.mu.Lock()
		if meter.recorded {
			meter.mu.Unlock()
			return nil
		}
		meter.recorded = true
		active := meter.segmentLocked()
		previous = meter.previous
		noCalls := meter.calls == 0
		meter.mu.Unlock()
		if active.total == 0 && noCalls && len(previous) == 0 {
			// A budget stop before the first request isn't a model request.
			return nil
		}
		active.fill(&record)
	}
	record.CreatedAt = s.cfg.Now().UTC()
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	cached := meter.Cached()
	if len(previous) == 0 && (cached == 0 || !s.extensions()) {
		return s.RecordUsage(storeCtx, record)
	}
	// A fallback may have a different price. Commit both segments together.
	tx, err := s.db.BeginTx(storeCtx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if cached > 0 && s.extensions() {
		if _, err = tx.ExecContext(storeCtx, "INSERT INTO ai_usage_cache (created_at,cached_tokens) VALUES (?, ?)", formatTime(record.CreatedAt), cached); err != nil {
			return err
		}
	}
	for _, part := range previous {
		earlier := usageRecord{UserID: record.UserID, ConversationID: record.ConversationID, CreatedAt: record.CreatedAt, Purpose: record.Purpose, Streaming: record.Streaming, ErrorCode: "AI_PROVIDER_FALLBACK"}
		part.fill(&earlier)
		if err := recordUsage(storeCtx, tx, earlier); err != nil {
			return err
		}
	}
	if record.TotalTokens.Valid {
		if err := recordUsage(storeCtx, tx, record); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func rejectsField(message string, fields ...string) bool {
	message = strings.ToLower(message)
	return mentions(message, fields...) && mentions(message, "unknown", "unsupported", "not supported", "does not support", "unrecognized", "not allowed", "not permitted", "unexpected", "extra inputs", "不支持", "未知参数")
}

// retryWithoutUsage drops stream_options after a 400/422 on the first
// attempt: some compatible gateways reject the field.
func retryWithoutUsage(response *http.Response, payload map[string]any, attempt int) bool {
	if attempt > 0 || response == nil || (response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusUnprocessableEntity) {
		return false
	}
	if _, ok := payload["stream_options"]; !ok {
		return false
	}
	detail, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	// Preserve unrelated provider errors for context, image and retry handling.
	msg := strings.ToLower(string(detail))
	if err != nil || !rejectsField(msg, "stream_options", "include_usage") {
		response.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(detail), response.Body), response.Body}
		return false
	}
	response.Body.Close()
	delete(payload, "stream_options")
	return true
}

func (part modelUsageSegment) fill(record *usageRecord) {
	if part.model != "" {
		record.ProviderID, record.Model = part.providerID, part.model
	}
	if part.total <= 0 {
		return
	}
	record.CacheRead, record.CacheWrite = part.cached, part.written
	record.PromptTokens = sqlInt64(part.prompt)
	record.CompletionTokens = sqlInt64(part.completion)
	record.TotalTokens = sqlInt64(part.total)
	if !part.reported && record.Success {
		record.ErrorCode = usageEstimatedCode
	}
}
