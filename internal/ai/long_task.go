package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A long task (design a site, build it, deploy it, verify it) takes far more
// rounds than a question. The model keeps a checklist with todo_update; while
// steps are open the turn is given more rounds and is not allowed to stop and
// ask "shall I continue?". A run still ends at maxTaskRounds, the monthly
// budget, or runMaxDuration.
const (
	todoToolName   = "todo_update"
	todoMaxItems   = 30
	maxTaskRounds  = 400
	maxTaskNudges  = 2
	transientTries = 6
	// loopContextChars is where a long loop starts shrinking what earlier
	// rounds sent and received; the model has already acted on it.
	loopContextChars = 160_000
	// loopCompactChars is where earlier tool results start being shortened.
	loopCompactChars = 60_000
)

type todoItem struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

func todoDefinition() map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        todoToolName,
		"description": "长任务的进度清单。任务要 3 步以上（如设计并开发前后端网站、部署到服务器、验证上线）时，开始前先列出全部步骤；每开始或完成一步就再调用一次，提交完整清单和最新状态。清单里还有没完成的步骤时，不要结束回答，也不要问用户是否继续。",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"items": map[string]any{"type": "array", "description": "完整清单，按执行顺序", "items": map[string]any{"type": "object", "properties": map[string]any{
				"title":  map[string]any{"type": "string", "description": "这一步做什么，一句话"},
				"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "skipped"}},
			}, "required": []string{"title", "status"}}},
		}, "required": []string{"items"}},
	}}
}

func parseTodos(arguments map[string]any) ([]todoItem, error) {
	raw, _ := arguments["items"].([]any)
	if len(raw) == 0 {
		return nil, errors.New("items is required")
	}
	if len(raw) > todoMaxItems {
		raw = raw[:todoMaxItems]
	}
	items := make([]todoItem, 0, len(raw))
	for _, value := range raw {
		entry, _ := value.(map[string]any)
		title := strings.TrimSpace(stringArgument(entry, "title"))
		if title == "" {
			continue
		}
		if utf8.RuneCountInString(title) > 200 {
			title = string([]rune(title)[:200])
		}
		status := strings.ToLower(strings.TrimSpace(stringArgument(entry, "status")))
		switch status {
		case "pending", "in_progress", "done", "skipped":
		case "completed", "complete", "finished":
			status = "done"
		case "running", "doing", "active":
			status = "in_progress"
		default:
			status = "pending"
		}
		items = append(items, todoItem{Title: title, Status: status})
	}
	if len(items) == 0 {
		return nil, errors.New("items is required")
	}
	return items, nil
}

// openTodos are the steps not done or skipped yet.
func openTodos(items []todoItem) []string {
	open := []string{}
	for _, item := range items {
		if item.Status == "pending" || item.Status == "in_progress" {
			open = append(open, item.Title)
		}
	}
	return open
}

func todoResult(items []todoItem) map[string]any {
	done := 0
	for _, item := range items {
		if item.Status == "done" || item.Status == "skipped" {
			done++
		}
	}
	return map[string]any{"items": items, "done": done, "total": len(items)}
}

// restoreTodos picks up the checklist of the task a continuation belongs to:
// an approved card ends one run, and the next run carries on with it.
func (s *Service) restoreTodos(ctx context.Context, userID string, input ChatRequest) []todoItem {
	if s == nil || s.db == nil || input.ConversationID == "" || len(input.Messages) == 0 {
		return nil
	}
	last := strings.TrimSpace(input.Messages[len(input.Messages)-1].Content)
	if !strings.HasPrefix(last, "[操作结果]") && !continueRequest.MatchString(last) {
		return nil
	}
	rows, err := listMessages(ctx, s.db, userID, input.ConversationID, 120, LatestMessages)
	if err != nil {
		return nil
	}
	for index := len(rows) - 1; index >= 0; index-- {
		if strings.HasPrefix(rows[index].Content, conversationScopeNote) {
			return nil
		}
		if rows[index].Role != "tool" {
			continue
		}
		var stored struct {
			ToolName string `json:"toolName"`
			Result   struct {
				Items []todoItem `json:"items"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(rows[index].Content), &stored) != nil || stored.ToolName != todoToolName {
			continue
		}
		if len(openTodos(stored.Result.Items)) == 0 {
			return nil
		}
		return stored.Result.Items
	}
	return nil
}

// continueRequest is the user telling a stopped task to go on.
var continueRequest = regexp.MustCompile(`^(继续|接着做|接着来|继续执行|继续做|go on|continue|proceed)[。.!！\s]*$`)

// askingToContinue is an answer that stops a task to ask for permission to
// carry on, which a long task must not do.
var askingToContinue = regexp.MustCompile(`(是否|要不要|需不需要|需要我|要我|可以)(现在)?(继续|接着|开始|进行下一|执行下一)|回复.{0,4}继续|(确认|告诉我)(后|之后)?(我)?(再)?(继续|开始)|继续吗|(?i:shall i (continue|proceed)|should i (continue|proceed)|want me to (continue|proceed))`)

func asksToContinue(text string) bool {
	text = strings.TrimSpace(text)
	if len(text) > 600 {
		cut := len(text) - 600
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		text = text[cut:]
	}
	return askingToContinue.MatchString(text)
}

func endsWithQuestion(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasSuffix(text, "？") || strings.HasSuffix(text, "?")
}

func continueNudge(open []string) string {
	var builder strings.Builder
	builder.WriteString("（系统提示）任务还没有完成，不要停下来问是否继续，直接接着做。")
	if len(open) > 0 {
		builder.WriteString("剩余步骤：")
		for index, title := range open {
			if index > 0 {
				builder.WriteString("；")
			}
			builder.WriteString(title)
		}
		builder.WriteString("。")
	}
	builder.WriteString("只有缺少必须由用户提供的信息（密码、域名、付费账号等）或必须由用户在几个方案里做选择时，才停下来只问这一件事。每完成一步用 todo_update 更新清单，全部完成并验证后再总结。")
	return builder.String()
}

// transientProviderStatus is an upstream answer worth asking again: the model
// service or a relay in front of it hiccupped. Exhausted quota is not.
func transientProviderStatus(status int, body string) bool {
	switch {
	case status == http.StatusTooManyRequests:
		lower := strings.ToLower(body)
		for _, word := range []string{"quota", "credit", "balance", "insufficient", "billing", "余额", "额度", "欠费"} {
			if strings.Contains(lower, word) {
				return false
			}
		}
		return true
	case status == http.StatusRequestTimeout, status == http.StatusTooEarly, status == http.StatusInternalServerError,
		status == http.StatusBadGateway, status == http.StatusServiceUnavailable, status == http.StatusGatewayTimeout:
		return true
	case status >= 520 && status <= 529:
		return true
	}
	return false
}

// streamDropped is a stream that broke off in transit (a relay closed it, the
// network dropped), as opposed to a reply that arrived whole but malformed.
func streamDropped(err error) bool {
	if err == nil {
		return false
	}
	var networkErr net.Error
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &networkErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, word := range []string{"unexpected eof", "connection reset", "broken pipe", "stream error", "http2", "internal_error", "closed network connection"} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// transientTransport is a dropped or refused connection, not the user
// stopping the turn.
func transientTransport(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrProviderOutcomeUnknown) && !errors.Is(err, ErrProviderRetryBudget)
}

// retryDelays is how long each retry waits; tests shorten it.
var retryDelays = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// retryDelay grows 2s, 4s, 8s, 15s, 30s, 60s; a Retry-After up to two minutes wins.
func retryDelay(attempt int, header http.Header) time.Duration {
	if header != nil {
		if seconds, err := strconv.Atoi(strings.TrimSpace(header.Get("Retry-After"))); err == nil && seconds > 0 {
			return time.Duration(min(seconds, 120)) * time.Second
		}
	}
	delays := retryDelays
	if attempt < 0 {
		attempt = 0
	}
	if attempt >= len(delays) {
		attempt = len(delays) - 1
	}
	return delays[attempt]
}

// waitRetry tells the browser why the turn is pausing, then waits.
func (s *Service) waitRetry(ctx context.Context, output interface{ Write([]byte) (int, error) }, started time.Time, attempt int, reason string, header http.Header) error {
	if err := requireProviderRetry(ctx); err != nil {
		return err
	}
	delay := retryDelay(attempt, header)
	progress, maximum := providerRetryProgress(ctx, attempt)
	if s.cfg.Trace != nil {
		s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "provider_retry", ElapsedMS: time.Since(started).Milliseconds(), Detail: fmt.Sprintf("%s, attempt %d, wait %s", reason, progress, delay)})
	}
	if err := writeEvent(output, streamEvent{Type: "status", Status: "provider_retry", RequestID: requestID(ctx), Result: map[string]any{"attempt": progress, "max": maximum, "reason": reason, "waitSeconds": int(delay / time.Second)}}); err != nil {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// shrinkLoopContext keeps a long loop's request bounded: results, file bodies
// and narration of rounds before keepFrom are cut to a preview once the whole
// conversation passes loopContextChars. The newest round stays whole.
func shrinkLoopContext(messages []map[string]any, keepFrom int) {
	shrinkLoopContextAt(messages, keepFrom, loopContextChars)
}

// shrinkLoopContextAt is shrinkLoopContext with the size, in bytes, past
// which it cuts; a run sets it from its model's window (AG2).
func shrinkLoopContextAt(messages []map[string]any, keepFrom, limit int) {
	if keepFrom <= 1 || keepFrom > len(messages) {
		return
	}
	encoded, err := json.Marshal(messages)
	if err != nil || len(encoded) <= limit {
		return
	}
	older := messages[1:keepFrom]
	compactToolMessages(older, 400)
	for _, message := range older {
		if message["role"] != "assistant" {
			continue
		}
		if content, ok := message["content"].(string); ok && len(content) > 800 {
			message["content"] = clipText(content, 800) + "…"
		}
		calls, ok := message["tool_calls"].([]any)
		if !ok {
			continue
		}
		for _, call := range calls {
			entry, _ := call.(map[string]any)
			function, _ := entry["function"].(map[string]any)
			arguments, _ := function["arguments"].(string)
			if len(arguments) <= 600 {
				continue
			}
			short, _ := json.Marshal(map[string]any{"compacted": true, "preview": clipText(arguments, 400)})
			function["arguments"] = string(short)
		}
	}
}

func clipText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// clipLongestText shortens the longest text field of a result (file content,
// command output, page body), looking one level into a wrapped "result", so
// the result fits in limit bytes once encoded. The model is told the field
// was cut and where to read on.
func clipLongestText(value any, limit int) (any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	clone := make(map[string]any, len(object)+2)
	for key, item := range object {
		clone[key] = item
	}
	target, key := clone, ""
	longest := 0
	for name, item := range clone {
		if text, ok := item.(string); ok && len(text) > longest {
			key, longest = name, len(text)
		}
	}
	if inner, ok := clone["result"].(map[string]any); ok {
		innerClone := make(map[string]any, len(inner)+2)
		innerKey, innerLongest := "", 0
		for name, item := range inner {
			innerClone[name] = item
			if text, ok := item.(string); ok && len(text) > innerLongest {
				innerKey, innerLongest = name, len(text)
			}
		}
		if innerLongest > longest {
			clone["result"] = innerClone
			target, key, longest = innerClone, innerKey, innerLongest
		}
	}
	if key == "" || longest < 2000 {
		return nil, false
	}
	text := target[key].(string)
	keep := len(text)
	for range 6 {
		encoded, err := marshalPlain(clone)
		if err != nil {
			return nil, false
		}
		if len(encoded) <= limit {
			return clone, true
		}
		// Escaping makes the encoded text longer than the text itself; scale
		// the cut by how much longer it came out.
		field, _ := marshalPlain(target[key])
		shownLen := len(target[key].(string))
		overhead := len(encoded) - len(field)
		room := limit - overhead - 512
		if room < 1000 || shownLen == 0 {
			return nil, false
		}
		keep = int(float64(room) * float64(shownLen) / float64(len(field)))
		if keep < 1000 {
			return nil, false
		}
		shown := clipText(text, keep)
		target[key] = shown
		target["truncated"] = true
		target["note"] = fmt.Sprintf("%s 只显示了前 %d 个字节（共 %d）。需要后面的内容时按行范围继续读（project_read 用 startLine，命令用 sed -n 或 tail）。", key, len(shown), len(text))
	}
	return nil, false
}

// marshalPlain encodes for the model: <, > and & stay as they are, so code
// and HTML read as written and cost fewer tokens than \u003c escapes.
func marshalPlain(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

// asksForInput: the answer stops to ask the user for something only they can
// give (a host, a path, a choice), which is a real question, not a pause.
var asksForInput = regexp.MustCompile(`请(你|您)?(指定|提供|告诉我|选择|确认|补充|给出|说明|回复)|需要(你|您)(提供|指定|选择|确认|告诉)|麻烦(你|您)|(你|您)(想|希望|要)(用|选|放|部署到)哪|(?i:please (provide|specify|choose|tell me|confirm)|which (host|one|directory|path|option)|let me know)`)

// shouldNudge decides whether a stopped round is pushed on with "continue":
// a stop with open steps, or one asking whether to go on. A stop that asks
// the user for information is a real question; so is a second stop that
// ends in a question, and an answer that only repeats the last one.
func shouldNudge(answer, lastNudged string, openSteps bool, nudges int) bool {
	if !openSteps && !asksToContinue(answer) {
		return false
	}
	tail := answer
	if len(tail) > 600 {
		cut := len(tail) - 600
		for cut < len(tail) && !utf8.RuneStart(tail[cut]) {
			cut++
		}
		tail = tail[cut:]
	}
	if asksForInput.MatchString(tail) && !asksToContinue(answer) {
		return false
	}
	if nudges > 0 && (endsWithQuestion(answer) || sameAnswer(answer, lastNudged)) {
		return false
	}
	return true
}

func sameAnswer(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if a == b || strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	shorter := len(a)
	if len(b) < shorter {
		shorter = len(b)
	}
	common := 0
	for common < shorter && a[common] == b[common] {
		common++
	}
	return common*10 >= shorter*8
}
