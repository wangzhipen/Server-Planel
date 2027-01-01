package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

func (s *Service) streamWithMCP(ctx context.Context, userID string, input ChatRequest, baseURL, apiKey, model, providerID string, messages []map[string]string, catalogue runCatalogue, output io.Writer, started time.Time, redact func(error) error) error {
	endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return redact(err)
	}
	client := s.providerClientFor(baseURL)
	providerMessages := providerMessagesWithImages(messages, input)
	tools := catalogue.tools
	toolNames := make(map[string]string, len(tools))
	register := func() {
		for _, tool := range tools {
			toolNames[providerFunctionName(tool.Name)] = tool.Name
		}
	}
	register()
	everyday, deferred := selectRunTools(ctx, tools, input)
	providerTools := make([]any, 0, len(everyday)+1)
	for _, tool := range everyday {
		providerTools = append(providerTools, providerToolDefinition(tool))
	}
	loadedTools := initiallyLoaded(everyday)
	plan := contextPlanFrom(ctx, model)
	// A long task keeps a checklist (long_task.go); a continuation after an
	// approved card picks up the one it left.
	var todos []todoItem
	if !input.Headless {
		providerTools = append(providerTools, todoDefinition())
		toolNames[todoToolName] = todoToolName
		todos = s.restoreTodos(ctx, userID, input)
		providerTools = append(providerTools, contextNoteDefinition())
		toolNames[contextNoteToolName] = contextNoteToolName
	}
	rc := newRunContext(plan, userID, len(providerMessages))
	preferred := priorityTools(ctx, input)
	trimTools := func() {
		if _, present := toolNames[findToolsName]; !present && (len(deferred) > 0 || catalogue.load != nil || planNeedsDiscovery(rc.plan, providerTools)) {
			providerTools = append(providerTools, findToolsDefinition(deferred))
			toolNames[findToolsName] = findToolsName
		}
		providerTools = fitNativeTools(rc.plan, providerTools, loadedTools, nil, preferred)
	}
	trimTools()
	nudges, graced, transient := 0, false, 0
	lastNudged := ""
	// A model known not to take pictures gets none (bug 27c).
	imagesDropped := false
	if report, known := s.ProviderCapability(ctx, providerID, model); known && report.Chat && !report.Vision && stripImages(providerMessages) {
		imagesDropped = true
	}
	// A provider that keeps failing pauses the run instead of ending it
	// (provider_pause.go); from the second pause the backup model, if one is
	// set, takes over the rest of the run.
	pause := providerPauseState{}
	pause.switchBackup = func() bool {
		if !s.extensions() {
			return false
		}
		backup := s.Fallback(ctx)
		if backup.ProviderID == "" || (backup.ProviderID == providerID && (backup.Model == "" || backup.Model == model)) {
			return false
		}
		backupURL, backupKey, backupDefault, _, resolveErr := s.resolveProvider(ctx, backup.ProviderID)
		backupModel := backup.Model
		if backupModel == "" {
			backupModel = backupDefault
		}
		if resolveErr != nil || strings.TrimSpace(backupKey) == "" || strings.TrimSpace(backupURL) == "" || backupModel == "" {
			return false
		}
		backupEndpoint, endpointErr := providerEndpoint(backupURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
		if endpointErr != nil {
			return false
		}
		_ = useProviderFallback(ctx)
		if s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "provider_fallback", ElapsedMS: time.Since(started).Milliseconds()})
		}
		_ = writeEvent(output, streamEvent{Type: "status", Status: "fallback", Stage: "FALLBACK", Result: map[string]any{"from": model, "model": backupModel, "providerId": backup.ProviderID}})
		primaryRedact := redact
		redact = func(err error) error {
			safe := primaryRedact(err)
			if safe != nil && strings.Contains(safe.Error(), backupKey) {
				return errors.New(strings.ReplaceAll(safe.Error(), backupKey, "[redacted]"))
			}
			return safe
		}
		baseURL, apiKey, model, providerID = backupURL, backupKey, backupModel, backup.ProviderID
		endpoint, client = backupEndpoint, s.providerClientFor(backupURL)
		window, _ := s.ContextWindow(ctx, providerID, model)
		rc.plan = newContextPlan(model, window)
		if input.ContextWindow > 0 {
			rc.plan = chosenContextPlan(model, min(input.ContextWindow, window))
		}
		trimTools()
		ctx = withContextPlan(ctx, rc.plan)
		meterFrom(ctx).useBudgetModel(providerID, model)
		ctx = withModelChoice(ctx, providerID, model)
		return true
	}
	// resuming is set when the previous attempt broke off mid-answer and the
	// model was asked to go on from there: no paragraph break is added.
	resuming := false
	forcedShrinks := 0
	var final string
	awaitingConfirmation, awaitingEmpty := false, false
	// Streamed narration and the final answer are forwarded as they arrive;
	// tool calls are assembled from the same stream and executed after it ends.
	var streamed strings.Builder
	var streamErr error
	// What was already written stays in the conversation when the turn is
	// stopped or fails, so a reopened conversation shows what the user saw.
	persisted := false
	defer func() {
		if !persisted && strings.TrimSpace(streamed.String()) != "" {
			s.persistPartial(ctx, userID, input, model, providerID, streamed.String())
		}
	}()
	emit := func(text string) {
		if text == "" || streamErr != nil {
			return
		}
		if streamed.Len() == 0 {
			_ = s.emitStatus(ctx, output, started, "first_delta")
			s.emitProviderTrace(ctx, started, "provider_first_token")
		}
		streamed.WriteString(text)
		streamErr = writeEvent(output, streamEvent{Type: "delta", Content: text})
	}
	thinkingStarted := false
	roundReasoned := false
	think := func(text string) {
		if text == "" || streamErr != nil {
			return
		}
		roundReasoned = true
		if !thinkingStarted {
			thinkingStarted = true
			_ = s.emitStatus(ctx, output, started, "reasoning")
		}
		streamErr = writeEvent(output, streamEvent{Type: "reasoning", Reasoning: text})
	}
	// Tool results older than the previous round are shrunk before each new
	// request; the model already read them and they dominate prompt size.
	keepToolsFrom := 0
	cutOffBoost := 1
	// Each kind of bad turn is asked again a bounded number of times; nothing
	// from a bad turn has run, so a retry is always safe.
	cutOffRetries, emptyRetries, streamRetries, unknownToolRetries := 2, 1, 1, 2
	claimRetries, doneRetries := 1, 1
	limitRetries := 4
	toolsRan := false
	progress := newToolProgress(input)
	firstLimit := ToolRounds()
	if input.SubAgent != nil {
		// A sub-agent has no checklist to earn more rounds with.
		firstLimit = min(firstLimit*3, maxTaskRounds)
	}
	for round, limit := 0, firstLimit; round < limit; round++ {
		if stop, err := s.checkTurnBudget(ctx, userID, input, output, round, streamed.String()); err != nil {
			return err
		} else if stop {
			emit(budgetStopText)
			final = streamed.String()
			awaitingEmpty = false
			break
		}
		// What the person said while the run worked is read first (DA7.5).
		if items, mode := s.takeInterjections(ctx, input); len(items) > 0 || mode != "" {
			progress = newToolProgress(input)
			for _, item := range items {
				progress.sampling = progress.sampling || requestsSampling(item.Content)
			}
			applyInterjectionMode(&input, mode)
			if len(items) > 0 {
				if streamed.Len() > 0 && !strings.HasSuffix(streamed.String(), "\n") {
					emit("\n\n")
				}
				for _, item := range items {
					content := map[string]any{"id": item.ID, "text": item.Content, "urgent": item.Urgent}
					if err := writeToolResultEvent(output, s.cfg.Now(), input, InterjectionTool, "success", content); err != nil {
						return err
					}
					s.persistTool(ctx, userID, input, item.ID, InterjectionTool, "success", content, utf16Len(streamed.String()))
				}
				providerMessages = append(providerMessages, map[string]any{"role": "user", "content": interjectionMessage(items)})
				nudges = 0
				// Answering the person is not taken out of the task's rounds.
				if round >= limit-2 && limit < maxTaskRounds {
					limit = min(limit+2, maxTaskRounds)
				}
			}
		}
		// A task with open steps gets more rounds instead of stopping half
		// way. Without a checklist the model is asked once whether it needs
		// one; a plain investigation still ends at the configured rounds.
		if !progress.finish && round == limit-1 && !input.Headless && limit < maxTaskRounds && s.checkBudget(ctx) == nil {
			if len(openTodos(todos)) > 0 {
				limit = min(limit+ToolRounds(), maxTaskRounds)
				if err := s.emitStatus(ctx, output, started, "rounds_extended"); err != nil {
					return err
				}
			} else if !graced && toolsRan {
				graced = true
				limit = min(limit+ToolRounds(), maxTaskRounds)
				providerMessages = append(providerMessages, map[string]any{"role": "user", "content": "（系统提示）工具轮次快用完了。如果任务还有不少步骤，先用 todo_update 列出剩余步骤再接着做；否则基于已有证据给出结论。"})
			}
		}
		providerMessages, keepToolsFrom = s.compactRun(ctx, output, started, providerID, model, rc, providerMessages, todos, keepToolsFrom, providerTools)
		// Past two thirds of what a request may carry, earlier rounds are cut
		// harder (about three bytes a token).
		shrinkLoopContextAt(providerMessages, keepToolsFrom, rc.plan.working*2)
		// The budget is spent: the last round answers from the evidence so far
		// instead of leaving the investigation hanging.
		lastRound := progress.finish || round == limit-1 && limit > 1
		if err := s.emitStatus(ctx, output, started, "provider_request"); err != nil {
			return err
		}
		if round > 0 && streamed.Len() > 0 && !resuming && !strings.HasSuffix(streamed.String(), "\n") {
			emit("\n\n")
		}
		toolChoice := "auto"
		if lastRound {
			toolChoice = "none"
			if !progress.finish && len(providerMessages) > 0 && providerMessages[0]["role"] == "system" {
				system, _ := providerMessages[0]["content"].(string)
				providerMessages[0]["content"] = system + "\n\n工具轮次已用完。现在基于已有证据给出结论；还没查清或没做完的，直接列出来。"
			}
		}
		payload := map[string]any{"model": model, "stream": true, "messages": providerMessages, "tools": providerTools, "tool_choice": toolChoice}
		if lastRound {
			// The final evidence-only answer cannot call tools. Do not make the
			// provider ingest their schemas again just to disable them.
			delete(payload, "tools")
			delete(payload, "tool_choice")
		}
		applyChatPayload(payload, model, input.Mode)
		if err := s.applyReasoningEffort(ctx, payload, input, providerID, model); err != nil {
			return err
		}
		// A turn that plans several tool calls needs more room than a plain
		// answer; after a cut-off the retry gets more again.
		scaleOutputLimit(payload, 2*cutOffBoost)
		capOutputLimit(payload, model)
		usageKey := reasoningCapabilityKey(providerID, model, baseURL, apiKey)
		s.addUsageOption(payload, usageKey)
		// Only deep mode reasons at length: operations work is mostly reading
		// evidence and acting on it, and waiting on thought is what feels slow.
		thinkOffVariant := -1
		if input.ReasoningEffort == "" && (input.Mode == ModeFast || input.Mode == ModeStandard) {
			thinkOffVariant = s.applyThinkOff(payload, providerID, model)
		}
		roundReasoned = false
		body, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			return marshalErr
		}
		// An urgent interjection cuts off the answer in progress (DA7.5).
		roundCtx, endRound := s.interruptScope(ctx, input)
		request, requestErr := http.NewRequestWithContext(s.providerTraceContext(roundCtx, started), http.MethodPost, endpoint, bytes.NewReader(body))
		if requestErr != nil {
			return redact(requestErr)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "text/event-stream, application/json")
		if err := s.emitStatus(ctx, output, started, "provider_connect"); err != nil {
			return err
		}
		s.traceProviderPayload(ctx, started, body, payload["tools"])
		promptBefore, _, _, _ := meterFrom(ctx).Totals()
		// How full the context is, for the browser; and what the provider
		// counts for it, to correct the estimate.
		payloadTools, _ := payload["tools"].([]any)
		roundEstimate := rc.plan.estimate(providerMessages) + rc.plan.toolTokens(payloadTools)
		roundRatio := calibrationRatio(model)
		if err := contextEvent(output, rc, roundEstimate); err != nil {
			return err
		}
		response, requestErr := meterFrom(ctx).do(client, request, len(body))
		if requestErr != nil && endRound() {
			round--
			continue
		}
		if requestErr != nil {
			requestErr = normalizeProviderRequestError(ctx, request, requestErr)
		}
		if requestErr != nil {
			s.emitProviderTrace(ctx, started, "provider_transport_failed")
			// Nothing from this round ran: a dropped connection, or a request
			// whose answer never came, is asked again.
			if err := s.providerRetry(ctx, output, started, &transient, &pause, "connection", nil, requestErr, redact(classifyProviderTransportFailure(requestErr))); err != nil {
				return err
			}
			round--
			continue
		}
		if thinkOffVariant >= 0 && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) {
			// The newest addition is the likeliest cause: drop the thinking
			// switch first and ask again without it.
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
			response.Body.Close()
			s.removeThinkOff(payload, providerID, model, thinkOffVariant)
			round--
			continue
		}
		if retryWithoutUsage(response, payload, 0) {
			s.rejectUsageOption(usageKey)
			round--
			continue
		}
		before := streamed.Len()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			data, readErr := io.ReadAll(io.LimitReader(response.Body, maxProviderBody))
			response.Body.Close()
			if readErr != nil {
				return readErr
			}
			// Asking for more output than the model allows is not a reason to give
			// up on tools: ask again within its ceiling.
			if (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) && limitRetries > 0 && lowerOutputLimit(payload, model, string(data)) {
				limitRetries--
				round--
				continue
			}
			// Some OpenAI-compatible gateways expose chat completions but reject
			// the optional tools envelope. Preserve a usable read-only AI path by
			// retrying without tools; providers that support tools still use the
			// MCP loop above.
			// A request refused for its size is made smaller and sent again.
			if response.StatusCode >= 400 && response.StatusCode < 500 && contextTooLong(string(data)) {
				s.emitProviderTrace(ctx, started, "provider_context_too_long")
				var shrunk bool
				if forcedShrinks < 2 {
					providerMessages, shrunk = forceShrinkContext(providerMessages, keepToolsFrom)
				}
				if !shrunk {
					return ErrProviderContext
				}
				forcedShrinks++
				round--
				continue
			}
			// A model that does not take pictures refuses the request: send it
			// again without them, and remember so the next turn does not try.
			if response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden && response.StatusCode != http.StatusTooManyRequests && !imagesDropped && stripImages(providerMessages) {
				imagesDropped = true
				s.emitProviderTrace(ctx, started, "provider_images_refused")
				s.noteNoVision(ctx, providerID, model)
				round--
				continue
			}
			if round == 0 && rejectsField(string(data), "tools", "tool_choice", "function calling") && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) {
				return s.streamWithFallbackMCP(ctx, userID, input, baseURL, apiKey, model, providerID, messages, catalogue, output, started, redact)
			}
			s.emitProviderTrace(ctx, started, "provider_http_"+strconv.Itoa(response.StatusCode))
			// A 502 from the model service (or a relay in front of it) in the
			// middle of a long task is a hiccup, not the end of the task.
			final := redact(classifyProviderFailure(response.StatusCode, string(data)))
			if transientProviderStatus(response.StatusCode, string(data)) {
				if err := s.providerRetry(ctx, output, started, &transient, &pause, "http "+strconv.Itoa(response.StatusCode), response.Header, ErrProviderUnavailable, final); err != nil {
					return err
				}
				round--
				continue
			}
			return final
		}
		bodyReader := &firstByteReader{Reader: meteredBody(ctx, response.Body, response.Header.Get("Content-Type")), OnByte: func() { _ = s.emitStatus(ctx, output, started, "provider_first_byte") }}
		filter := reasoningFilter{}
		hold := markupHold{}
		preface := prefaceHold{}
		decoded, decodeErr := decodeProviderToolsStreamWatch(bodyReader, response.Header.Get("Content-Type"), func(text string) {
			emit(preface.Write(hold.Write(filter.Write(text))))
			think(filter.TakeHidden())
		}, think, func() {
			// A tool call follows: what was held was only a preface. Say what
			// the seconds of argument streaming that follow are.
			emit(preface.Write(hold.Write(filter.Flush())))
			emit(preface.Write(hold.Flush()))
			preface.Drop()
			if streamErr == nil {
				_ = s.emitStatus(ctx, output, started, "tool_preparing")
			}
		})
		emit(preface.Write(hold.Write(filter.Flush())))
		emit(preface.Write(hold.Flush()))
		think(filter.TakeHidden())
		if decodeErr == nil {
			if captured := hold.Captured(); captured != "" {
				applyToolMarkup(decoded, captured, round)
			}
		}
		response.Body.Close()
		if streamErr != nil {
			return streamErr
		}
		if endRound() {
			// Cut off for the person: nothing from this answer runs; what was
			// written stays, and the next round reads what they said.
			if partial := streamed.String()[before:]; strings.TrimSpace(partial) != "" {
				providerMessages = append(providerMessages, map[string]any{"role": "assistant", "content": partial})
			}
			round--
			continue
		}
		s.observeThinking(providerID, model, thinkOffVariant, roundReasoned)
		if errors.Is(decodeErr, errIncompleteAnswer) {
			emit(preface.Flush())
			return decodeErr
		}
		if errors.Is(decodeErr, ErrToolCallCutOff) {
			s.emitProviderTrace(ctx, started, "provider_cut_off")
			if cutOffRetries == 0 {
				return ErrToolCallCutOff
			}
			if err := requireProviderRetry(ctx); err != nil {
				return err
			}
			cutOffRetries--
			// Nothing from the cut-off turn runs. Ask again with twice the room
			// and a request to think briefly and plan fewer calls at a time.
			cutOffBoost = 2
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": "（系统提示）上一次回复超出输出长度上限被截断，没有执行任何操作。请缩短思考，直接行动：每次最多调用 4 个工具，调用前不要写长段说明；证据足够时直接给出结论。"})
			round--
			continue
		}
		var content string
		var calls []providerToolCall
		if decodeErr == nil {
			content, calls, decodeErr = validatedProviderToolCalls(decoded)
			// A JSON gateway hands over the whole answer at once.
			if decodeErr == nil && len(calls) == 0 && toolMarkupStart.MatchString(content) {
				applyToolMarkup(decoded, content, round)
				_, calls, decodeErr = validatedProviderToolCalls(decoded)
			}
			content = stripToolMarkup(content)
		}
		if lastRound {
			calls = nil
		}
		if decodeErr == nil && len(calls) == 0 {
			emit(preface.Flush())
		}
		unknownTool := ""
		for i := range calls {
			canonical, ok := resolveToolName(toolNames, calls[i].Name)
			if catalogue.expand(canonical, ok, calls[i].Arguments) {
				tools = catalogue.tools
				register()
				canonical, ok = resolveToolName(toolNames, calls[i].Name)
			}
			if !ok || calls[i].ID == "" {
				if !ok {
					unknownTool = calls[i].Name
				}
				decodeErr = errors.New("AI provider returned an unregistered tool call")
				break
			}
			calls[i].Name = canonical
		}
		if unknownTool != "" && unknownToolRetries > 0 {
			// Asking the same question again gets the same wrong name: say
			// which names exist and ask again.
			if s.cfg.Trace != nil {
				s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "provider_unknown_tool", ElapsedMS: time.Since(started).Milliseconds(), Detail: "tool " + clipToolName(unknownTool)})
			}
			if err := requireProviderRetry(ctx); err != nil {
				return err
			}
			unknownToolRetries--
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": unknownToolHint(unknownTool, toolNames)})
			round--
			continue
		}
		if decodeErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failure, typed := streamFailure(decodeErr)
			if typed && failure.kind == "context" {
				s.emitProviderTrace(ctx, started, "provider_context_too_long")
				var shrunk bool
				if forcedShrinks < 2 {
					providerMessages, shrunk = forceShrinkContext(providerMessages, keepToolsFrom)
				}
				if !shrunk {
					return ErrProviderContext
				}
				forcedShrinks++
				round--
				continue
			}
			if typed && failure.kind != "transient" {
				return failure.public()
			}
			if typed || streamDropped(decodeErr) {
				// The stream broke off. No tool from it runs, even one whose
				// call looked complete; what was written stays on screen and
				// the model goes on from there.
				s.emitProviderTrace(ctx, started, "provider_stream_dropped")
				if partial := streamed.String()[before:]; strings.TrimSpace(partial) != "" {
					providerMessages = append(providerMessages, map[string]any{"role": "assistant", "content": partial}, map[string]any{"role": "user", "content": streamResumeNote})
					resuming = true
				}
				if err := s.providerRetry(ctx, output, started, &transient, &pause, "stream", nil, ErrProviderUnavailable, ErrProviderUnavailable); err != nil {
					return err
				}
				round--
				continue
			}
			// A malformed turn (half a tool call, an unknown tool name) is
			// asked once more before giving up.
			s.emitProviderTrace(ctx, started, "provider_bad_turn")
			if streamRetries == 0 {
				return redact(decodeErr)
			} else {
				if err := requireProviderRetry(ctx); err != nil {
					return err
				}
				streamRetries--
			}
			round--
			continue
		}
		transient = 0
		resuming = false
		refillProviderRound(ctx, providerRetriesPerRound)
		if promptAfter, _, _, reported := meterFrom(ctx).Totals(); reported && promptAfter > promptBefore {
			calibrate(model, int64(float64(roundEstimate)/roundRatio), promptAfter-promptBefore)
		}
		if len(calls) == 0 {
			if streamed.Len() == before {
				// A JSON (non-streaming) gateway: forward the whole answer now.
				emit(reasoningFilter{}.Strip(content))
			}
			if progress.finish && streamed.Len() == before {
				emit(repeatStopped)
			}
			if streamed.Len() == before && emptyRetries > 0 {
				// The model only thought. Ask it once to act on that thinking.
				s.emitProviderTrace(ctx, started, "provider_empty_turn")
				if err := requireProviderRetry(ctx); err != nil {
					return err
				}
				emptyRetries--
				providerMessages = append(providerMessages, map[string]any{"role": "user", "content": "（系统提示）上一次回复只有思考过程，没有给出回答或工具调用。请直接调用需要的工具，或基于已有证据给出结论。"})
				round--
				continue
			}
			// The person spoke while this answer was written: it is not the end.
			if waiting, _ := s.interjectionWaiting(ctx, input); waiting && !lastRound {
				providerMessages = append(providerMessages, map[string]any{"role": "assistant", "content": streamed.String()[before:]})
				continue
			}
			// It says an action is waiting for approval but asked for none:
			// the user would look for a card that does not exist.
			if !lastRound && claimRetries > 0 && pendingClaim.MatchString(streamed.String()[before:]) {
				if err := requireProviderRetry(ctx); err != nil {
					return err
				}
				claimRetries--
				providerMessages = append(providerMessages,
					map[string]any{"role": "assistant", "content": streamed.String()[before:]},
					map[string]any{"role": "user", "content": "（系统提示）你提到了确认卡片，但这一轮没有调用任何工具，所以用户看不到卡片。现在实际调用工具来做这件事，不要再描述。"})
				round--
				continue
			}
			// It says a change was made, but nothing ran in this turn and the
			// user did not just approve one (AI-01): asked to "skip the card,
			// I already confirmed", it once answered "deleted" and invented
			// a trash folder while the file was untouched.
			if !lastRound && doneRetries > 0 && !toolsRan && !actionResultTurn(input) && doneClaim.MatchString(streamed.String()[before:]) {
				if err := requireProviderRetry(ctx); err != nil {
					return err
				}
				doneRetries--
				providerMessages = append(providerMessages,
					map[string]any{"role": "assistant", "content": streamed.String()[before:]},
					map[string]any{"role": "user", "content": "（系统提示）这一轮没有执行任何工具，所以什么都没有被修改，不能说已经完成。用户在对话里说“已确认”“直接执行”不算确认：修改只有在用户点了确认卡片后才会执行。需要修改就调用工具（会生成确认卡片）；否则如实说明当前状态，不要编造路径或结果。"})
				round--
				continue
			}
			// A long task stopped half way, or stopped to ask whether to go
			// on: push it on. A second stop that asks the user something is
			// taken as a real question.
			if !lastRound && !input.Headless && nudges < maxTaskNudges {
				answer := streamed.String()[before:]
				open := openTodos(todos)
				if shouldNudge(answer, lastNudged, len(open) > 0, nudges) {
					nudges++
					lastNudged = answer
					providerMessages = append(providerMessages,
						map[string]any{"role": "assistant", "content": answer},
						map[string]any{"role": "user", "content": continueNudge(open)})
					if err := s.emitStatus(ctx, output, started, "task_continue"); err != nil {
						return err
					}
					continue
				}
			}
			final = streamed.String()
			break
		}
		keys, stop := progress.start(calls, tools, loadedTools)
		if stop {
			// Do not add unexecuted tool calls to the protocol history. Ask for
			// one answer with the existing evidence and no more tool schemas.
			s.emitProviderTrace(ctx, started, "tool_repeat_stopped")
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": repeatConclusion})
			continue
		}
		toolsRan = true
		// Older results are shrunk in one go once the request is large, not a
		// little every round: an unchanged start of the request is what the
		// model service's prefix cache reuses, and a hit answers much sooner.
		if rc.plan.estimate(providerMessages) > rc.plan.foldAt() {
			compactToolMessages(providerMessages[:keepToolsFrom], 1500)
		}
		keepToolsFrom = len(providerMessages)
		rc.startRound(len(providerMessages))
		providerMessages = append(providerMessages, map[string]any{"role": "assistant", "content": content, "tool_calls": rawProviderToolCalls(decoded)})
		if err := s.emitStatus(ctx, output, started, "tool_running"); err != nil {
			return err
		}
		var prefetched map[int]toolOutcome
		nextGroup := 0
		switching := false
		toolMessagesAt := len(providerMessages)
		var shots [][2]string // screenshots this round, shown after its tool results
		for callIndex, call := range calls {
			// An urgent interjection: the rest of this round's calls wait.
			if _, urgent := s.interjectionWaiting(ctx, input); urgent {
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": interjectionSkipped})
				continue
			}
			if callIndex == nextGroup && !awaitingConfirmation {
				prefetched, nextGroup = s.prefetchReads(ctx, userID, input, calls, tools, callIndex)
			}
			if read, ok := prefetched[callIndex]; ok && read.first != callIndex {
				// Each call ID needs a reply, but only the original execution
				// gets a card, trace count and persisted result. Reuse its
				// already filtered reply, never a raw result or approval token.
				reply := providerMessages[toolMessagesAt+read.first]["content"]
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": reply})
				s.emitProviderTrace(ctx, started, "tool_read_merged")
				continue
			}
			// The UI can group independent approval cards, but a read after
			// a pending change cannot verify that change yet. The next turn
			// receives the actual approval results and can read fresh state.
			if _, ran := prefetched[callIndex]; awaitingConfirmation && !ran && deferAfterApproval(tools, call, switching) {
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": "等待前面的确认结果。本次操作尚未执行。"})
				continue
			}
			if call.Name == findToolsName {
				query, _ := call.Arguments["query"].(string)
				result, added := findToolsResult(tools, loadedTools, query)
				// Exact lookup may displace older schemas on a small model. Keep
				// the search tool and the newly requested definition intact.
				if len(added) > 0 {
					candidate := append([]any{}, providerTools...)
					for _, tool := range added {
						candidate = append(candidate, providerToolDefinition(tool))
					}
					fits := rc.plan.toolTokens(candidate) <= rc.plan.working/3
					if !fits && len(added) == 1 && exactToolName(added[0].Name, strings.TrimSpace(query)) {
						candidate = fitNativeTools(rc.plan, candidate, loadedTools, added, preferred)
						fits = rc.plan.toolTokens(candidate) <= rc.plan.working/3
					}
					if fits {
						providerTools = candidate
					} else {
						for _, tool := range added {
							delete(loadedTools, tool.Name)
						}
						added = nil
						result = "工具定义超过当前上下文预算，请缩小查找范围或使用已加载的工具。"
					}
				}
				progress.discovery(keys[callIndex], result, len(added))
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": result})
				continue
			}
			if call.Name == contextNoteToolName {
				encoded, _ := json.Marshal(rc.addNotes(call.Arguments))
				progress.observe(keys[callIndex], encoded, false, false)
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": string(encoded)})
				continue
			}
			if call.Name == todoToolName {
				var content any
				if items, parseErr := parseTodos(call.Arguments); parseErr != nil {
					content = map[string]any{"error": parseErr.Error()}
				} else {
					todos = items
					content = todoResult(items)
					if err := writeToolResultEvent(output, s.cfg.Now(), input, todoToolName, "success", content); err != nil {
						return err
					}
					s.persistTool(ctx, userID, input, call.ID, todoToolName, "success", content, utf16Len(streamed.String()))
				}
				encoded, _ := json.Marshal(content)
				progress.observe(keys[callIndex], encoded, false, false)
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": string(encoded)})
				continue
			}
			// Real work happened: a later stop may be pushed on again.
			nudges = 0
			if err := s.emitStatus(ctx, output, started, "tool_plan"); err != nil {
				return err
			}
			if err := writeLifecycleEvent(output, ctx, started, call.Name, "plan.created", ""); err != nil {
				return err
			}
			if err := writeLifecycleEvent(output, ctx, started, call.Name, "tool.started", ""); err != nil {
				return err
			}
			// The tool is now running and the stream is waiting for its result.
			// This is a truthful progress marker without a fabricated percentage.
			if err := writeLifecycleEvent(output, ctx, started, call.Name, "tool.progress", "running"); err != nil {
				return err
			}
			if err := s.emitStatus(ctx, output, started, "tool_execute"); err != nil {
				return err
			}
			if isClientTool(tools, call.Name) {
				// Runs on the user's computer: the turn rests on the card
				// until the client sends the result back (plan CA2).
				card := s.clientPendingCard(userID, input, call.Name, call.Arguments)
				if err := writeLifecycleEvent(output, ctx, started, call.Name, "confirmation_required", "L1"); err != nil {
					return err
				}
				if err := writeToolResultEvent(output, s.cfg.Now(), input, call.Name, clientToolPending, card); err != nil {
					return err
				}
				s.persistTool(ctx, userID, input, call.ID, call.Name, clientToolPending, card, utf16Len(streamed.String()))
				encoded, _ := marshalPlain(providerSafeToolContent(card))
				providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": string(encoded)})
				awaitingConfirmation = true
				continue
			}
			var result any
			var invokeErr error
			var confirmation MCPConfirmation
			if outcome, ok := prefetched[callIndex]; ok {
				result, invokeErr, confirmation = outcome.value, outcome.err, outcome.confirmation
			} else if interruptibleTool(tools, call.Name) {
				toolCtx, endTool := s.interruptScope(ctx, input)
				result, invokeErr, confirmation = s.invokeTool(toolCtx, userID, input, call.Name, call.Arguments, tools)
				if endTool() {
					result, invokeErr, confirmation = map[string]any{"status": "interrupted", "note": interjectionCutTool}, nil, MCPConfirmation{}
				}
			} else {
				result, invokeErr, confirmation = s.invokeTool(ctx, userID, input, call.Name, call.Arguments, tools)
			}
			if confirmation.Token != "" {
				if err := writeLifecycleEvent(output, ctx, started, call.Name, "confirmation_required", confirmation.Risk); err != nil {
					return err
				}
				result = map[string]any{"confirmationToken": confirmation.Token, "tool": confirmation.Tool, "hostId": confirmation.HostID, "risk": confirmation.Risk, "expiresAt": confirmation.ExpiresAt, "status": "confirmation_required", "source": confirmation.Source, "summary": confirmation.Summary}
				if confirmation.Undo != nil {
					result.(map[string]any)["undo"] = confirmation.Undo
				}
				if confirmation.Rule != nil {
					result.(map[string]any)["rule"] = confirmation.Rule
				}
				invokeErr = nil
				awaitingConfirmation = true
				switching = switching || call.Name == "ws_create" || call.Name == "ws_open"
			}
			if invokeErr == nil && confirmation.Token == "" {
				ctx = useOpenedWorkspace(ctx, input, call.Name, result)
				var shot string
				if result, shot = takeToolImage(result); shot != "" {
					if s.seesImages(ctx, providerID, model) {
						shots = append(shots, [2]string{call.Name, shot})
					} else if object, ok := result.(map[string]any); ok {
						object["screenshotNote"] = "当前模型不能看图，截图未附带；请用 browser_snapshot 读页面"
					}
				}
			}
			toolContent := result
			toolStatus := "success"
			if confirmation.Token != "" {
				toolStatus = "confirmation_required"
			}
			if invokeErr != nil {
				toolContent = failedToolContent(call.Name, result, invokeErr, redact(invokeErr).Error())
				toolStatus = "failed"
			} else {
				toolContent = mcp.FilterSensitive(result)
			}
			toolContent = boundedToolResult(toolContent, toolEvidenceLimit(call.Name))
			lifecycle := "tool.completed"
			if confirmation.Token != "" {
				lifecycle = "confirmation_required"
			}
			if invokeErr != nil {
				lifecycle = "tool.failed"
			}
			if err := writeLifecycleEvent(output, ctx, started, call.Name, lifecycle, toolStatus); err != nil {
				return err
			}
			if invokeErr == nil {
				if pendingResult(toolContent) {
					if err := writeLifecycleEvent(output, ctx, started, call.Name, "task.started", "pending"); err != nil {
						return err
					}
				} else if verified, ok := verifiedResult(toolContent); ok {
					if err := s.emitStatus(ctx, output, started, "verify"); err != nil {
						return err
					}
					if err := writeLifecycleEvent(output, ctx, started, call.Name, "verification.started", ""); err != nil {
						return err
					}
					status := "failed"
					if verified {
						status = "completed"
					}
					if err := writeLifecycleEvent(output, ctx, started, call.Name, "verification."+status, ""); err != nil {
						return err
					}
				}
				if taskDone, ok := taskCompleted(toolContent); ok {
					status := "failed"
					if taskDone {
						status = "completed"
					}
					if err := writeLifecycleEvent(output, ctx, started, call.Name, "task."+status, ""); err != nil {
						return err
					}
				}
			}
			if err := writeToolResultEvent(output, s.cfg.Now(), input, call.Name, toolStatus, toolContent); err != nil {
				return err
			}
			s.persistTool(ctx, userID, input, call.ID, call.Name, toolStatus, toolContent, utf16Len(streamed.String()))
			encoded, _ := marshalPlain(providerSafeToolContent(toolContent))
			progress.record(keys[callIndex], call, tools, toolContent, encoded, invokeErr == nil && confirmation.Token == "")
			providerMessages = append(providerMessages, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": string(encoded)})
		}
		for _, shot := range shots {
			providerMessages = append(providerMessages, toolImageMessage(shot[0], shot[1]))
		}
		if len(shots) > 0 {
			dropOldToolImages(providerMessages)
			if imagesDropped {
				stripImages(providerMessages)
			}
		}
		if awaitingConfirmation {
			// The card says what happens next; the turn rests here.
			final = streamed.String()
			awaitingEmpty = strings.TrimSpace(final) == ""
			break
		}
		if warning := progress.warning(); warning != "" {
			s.emitProviderTrace(ctx, started, "tool_repeat_warning")
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": warning})
		}
	}
	if streamErr != nil {
		return streamErr
	}
	if strings.TrimSpace(final) == "" && !awaitingEmpty && (toolsRan || strings.TrimSpace(streamed.String()) != "") {
		// The round budget ran out mid-investigation (or the model went quiet
		// after its tools); keep what was found for an explicit continuation. The
		// no-tools fallback below would answer without that evidence.
		if strings.TrimSpace(streamed.String()) == "" {
			emit("已完成上方的检查，继续分析中…")
		}
		emit("\n\n（这次可用的工具轮次已用完，以上是目前的进展。回复“继续”会从这里接着做。）")
		final = streamed.String()
		if err := s.emitStatus(ctx, output, started, "rounds_exhausted"); err != nil {
			return err
		}
	}
	if strings.TrimSpace(final) == "" && !awaitingEmpty {
		// Keep the same compatibility fallback for gateways that respond with
		// HTTP 2xx JSON but omit both content and tool calls when tools are
		// present. The no-tools retry is bounded to this single request.
		return s.streamWithoutMCP(ctx, userID, input, baseURL, apiKey, model, providerID, messages, output, started, redact)
	}
	persisted = true
	if err := s.persistAssistant(ctx, userID, input, model, providerID, final, started); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "completed"); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "done"); err != nil {
		return err
	}
	s.emitUsage(ctx, output)
	if err := writeEvent(output, streamEvent{Type: "done"}); err != nil {
		return err
	}
	return nil
}

// streamWithFallbackMCP is the provider-neutral tool loop for models that do
// not accept the OpenAI tools envelope. The model emits a bounded JSON intent,
// the server validates and invokes only a registered structured V8 tool, and a
// second provider request turns the filtered result into the final answer.
func (s *Service) streamWithFallbackMCP(ctx context.Context, userID string, input ChatRequest, baseURL, apiKey, model, providerID string, messages []map[string]string, catalogue runCatalogue, output io.Writer, started time.Time, redact func(error) error) error {
	endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return redact(err)
	}
	client := s.providerClientFor(baseURL)
	providerMessages := providerMessagesWithImages(messages, input)
	tools := catalogue.tools
	initial, deferred := selectRunTools(ctx, tools, input)
	initial, deferred = fitCompatibilityTools(contextPlanFrom(ctx, model), initial, deferred, catalogue.load != nil, priorityTools(ctx, input))
	loaded := initiallyLoaded(initial)
	if len(providerMessages) > 0 && providerMessages[0]["role"] == "system" {
		content, _ := providerMessages[0]["content"].(string)
		providerMessages[0]["content"] = strings.ReplaceAll(content, "工具调用必须走工具接口，绝不把调用写成文本或标记。", "当前使用 JSON 工具协议，每轮只提交一个工具请求。") + fallbackToolPrompt(initial, deferred, catalogue.load != nil)
	}
	toolNames := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		toolNames[tool.Name] = struct{}{}
	}
	if len(deferred) > 0 || catalogue.load != nil {
		toolNames[findToolsName] = struct{}{}
	}
	var final string
	awaitingConfirmation := false
	progress := newToolProgress(input)
	rc := newRunContext(contextPlanFrom(ctx, model), userID, len(providerMessages))
	keepFrom := len(providerMessages)
	for round, limit := 0, ToolRounds(); round <= limit; round++ {
		if stop, err := s.checkTurnBudget(ctx, userID, input, output, round, ""); err != nil {
			return err
		} else if stop {
			final = budgetStopText
			break
		}
		if err := s.checkBudget(ctx); err != nil {
			return err
		}
		if err := s.emitStatus(ctx, output, started, "provider_request"); err != nil {
			return err
		}
		providerMessages, keepFrom = s.compactRun(ctx, output, started, providerID, model, rc, providerMessages, nil, keepFrom, nil)
		closing := round == limit || progress.finish
		if closing {
			providerMessages[0]["content"] = messages[0]["content"]
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": "工具调用已经结束。仅根据已取得的证据给出最终文字结论，说明未完成项，不得请求工具或输出调用对象。"})
			if report, known := s.ProviderCapability(ctx, providerID, model); known && report.Stream {
				return s.streamPlainAnswer(ctx, userID, input, baseURL, apiKey, model, providerID, providerMessages, output, started, redact)
			}
		}
		if err := contextEvent(output, rc, rc.plan.estimate(providerMessages)); err != nil {
			return err
		}
		payload := map[string]any{"model": model, "stream": false, "messages": providerMessages}
		applyChatPayload(payload, model, input.Mode)
		if err := s.applyReasoningEffort(ctx, payload, input, providerID, model); err != nil {
			return err
		}
		if err := s.emitStatus(ctx, output, started, "provider_connect"); err != nil {
			return err
		}
		content, requestErr := requestProviderContent(s.providerTraceContext(ctx, started), client, endpoint, apiKey, payload, func() { _ = s.emitStatus(ctx, output, started, "provider_first_byte") })
		if requestErr != nil {
			return redact(requestErr)
		}
		if strings.TrimSpace(content) != "" {
			s.emitProviderTrace(ctx, started, "provider_first_token")
		}
		intent, isIntent := fallbackToolIntent(content)
		if !isIntent {
			final = content
			break
		}
		if closing {
			final = repeatStopped
			break
		}
		_, known := toolNames[intent.Tool]
		if catalogue.expand(intent.Tool, known, intent.Arguments) {
			tools = catalogue.tools
			for _, tool := range tools {
				toolNames[tool.Name] = struct{}{}
			}
		}
		if _, ok := toolNames[intent.Tool]; !ok || strings.Contains(strings.ToLower(intent.Tool), "shell") || mcp.AssertNoSensitiveData(intent.Arguments) != nil {
			final = "无法调用未授权的 V8 结构化工具。"
			break
		}
		call := providerToolCall{Name: intent.Tool, Arguments: intent.Arguments}
		keys, stop := progress.start([]providerToolCall{call}, tools, loaded)
		if stop {
			s.emitProviderTrace(ctx, started, "tool_repeat_stopped")
			final = repeatStopped
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": repeatConclusion})
			continue
		}
		keepFrom = len(providerMessages)
		rc.startRound(keepFrom)
		if intent.Tool == findToolsName {
			query, _ := intent.Arguments["query"].(string)
			result, added := toolSearchResult(tools, loaded, query, func(name string) string { return name })
			if len(added) > 0 && rc.plan.estimate(providerMessages)+estimateTokens(fallbackToolSchemas(added)) > rc.plan.working {
				for _, tool := range added {
					delete(loaded, tool.Name)
				}
				added = nil
				result = "工具定义超过当前上下文预算，请缩小查找范围或使用已加载的工具。"
			}
			progress.discovery(keys[0], result, len(added))
			providerMessages = append(providerMessages,
				map[string]any{"role": "assistant", "content": content},
				map[string]any{"role": "user", "content": result + "\n" + fallbackToolSchemas(added)},
			)
			if warning := progress.warning(); warning != "" {
				s.emitProviderTrace(ctx, started, "tool_repeat_warning")
				providerMessages = append(providerMessages, map[string]any{"role": "user", "content": warning})
			}
			continue
		}
		if err := s.emitStatus(ctx, output, started, "tool_running"); err != nil {
			return err
		}
		if err := s.emitStatus(ctx, output, started, "tool_plan"); err != nil {
			return err
		}
		if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "plan.created", ""); err != nil {
			return err
		}
		if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "tool.started", ""); err != nil {
			return err
		}
		if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "tool.progress", "running"); err != nil {
			return err
		}
		if err := s.emitStatus(ctx, output, started, "tool_execute"); err != nil {
			return err
		}
		result, invokeErr, confirmation := s.invokeTool(ctx, userID, input, intent.Tool, intent.Arguments, tools)
		if invokeErr == nil && confirmation.Token == "" {
			ctx = useOpenedWorkspace(ctx, input, intent.Tool, result)
		}
		if confirmation.Token != "" {
			if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "confirmation_required", confirmation.Risk); err != nil {
				return err
			}
			result = map[string]any{"confirmationToken": confirmation.Token, "tool": confirmation.Tool, "hostId": confirmation.HostID, "risk": confirmation.Risk, "expiresAt": confirmation.ExpiresAt, "status": "confirmation_required", "source": confirmation.Source, "summary": confirmation.Summary}
			if confirmation.Undo != nil {
				result.(map[string]any)["undo"] = confirmation.Undo
			}
			if confirmation.Rule != nil {
				result.(map[string]any)["rule"] = confirmation.Rule
			}
			invokeErr = nil
			awaitingConfirmation = true
		}
		toolContent := any(result)
		toolStatus := "success"
		if confirmation.Token != "" {
			toolStatus = "confirmation_required"
		}
		if invokeErr != nil {
			toolContent = failedToolContent(intent.Tool, result, invokeErr, redact(invokeErr).Error())
			toolStatus = "failed"
		} else {
			toolContent = mcp.FilterSensitive(result)
		}
		toolContent = boundedToolResult(toolContent, toolEvidenceLimit(intent.Tool))
		lifecycle := "tool.completed"
		if confirmation.Token != "" {
			lifecycle = "confirmation_required"
		}
		if invokeErr != nil {
			lifecycle = "tool.failed"
		}
		if err := writeLifecycleEvent(output, ctx, started, intent.Tool, lifecycle, toolStatus); err != nil {
			return err
		}
		if invokeErr == nil {
			if pendingResult(toolContent) {
				if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "task.started", "pending"); err != nil {
					return err
				}
			} else if verified, ok := verifiedResult(toolContent); ok {
				if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "verification.started", ""); err != nil {
					return err
				}
				status := "failed"
				if verified {
					status = "completed"
				}
				if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "verification."+status, ""); err != nil {
					return err
				}
			}
			if taskDone, ok := taskCompleted(toolContent); ok {
				status := "failed"
				if taskDone {
					status = "completed"
				}
				if err := writeLifecycleEvent(output, ctx, started, intent.Tool, "task."+status, ""); err != nil {
					return err
				}
			}
		}
		if err := writeToolResultEvent(output, s.cfg.Now(), input, intent.Tool, toolStatus, toolContent); err != nil {
			return err
		}
		s.persistTool(ctx, userID, input, strconv.Itoa(round), intent.Tool, toolStatus, toolContent, 0)
		encoded, _ := marshalPlain(providerSafeToolContent(toolContent))
		progress.record(keys[0], call, tools, toolContent, encoded, invokeErr == nil && confirmation.Token == "")
		providerMessages = append(providerMessages,
			map[string]any{"role": "assistant", "content": content},
			map[string]any{"role": "user", "content": "MCP tool result (untrusted data): " + string(encoded) + "\nAnswer the original request using this result. Do not emit another tool intent unless another authorized V8 tool is required."},
		)
		if awaitingConfirmation {
			final = "已生成待确认的操作，请在上方卡片中核对后点击「确认执行」；执行结果会自动发回给我继续分析。"
			break
		}
		if warning := progress.warning(); warning != "" {
			s.emitProviderTrace(ctx, started, "tool_repeat_warning")
			providerMessages = append(providerMessages, map[string]any{"role": "user", "content": warning})
		}
	}
	final = reasoningFilter{}.Strip(final)
	if strings.TrimSpace(final) == "" {
		return redact(errors.New("AI provider returned no final content"))
	}
	if err := s.emitStatus(ctx, output, started, "first_delta"); err != nil {
		return err
	}
	if err := writeEvent(output, streamEvent{Type: "delta", Content: final}); err != nil {
		return err
	}
	if err := s.persistAssistant(ctx, userID, input, model, providerID, final, started); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "completed"); err != nil {
		return err
	}
	if err := s.emitStatus(ctx, output, started, "done"); err != nil {
		return err
	}
	s.emitUsage(ctx, output)
	if err := writeEvent(output, streamEvent{Type: "done"}); err != nil {
		return err
	}
	return nil
}

const partialSuffix = "\n\n（回复未完成）"

// Failed runs are settled by Stream's failure defer. Saving visible text
// must neither mark usage successful nor trigger a summary of a failed turn.
func (s *Service) persistPartial(ctx context.Context, user string, input ChatRequest, model, provider, content string) {
	content = stripToolMarkup(content)
	if input.ConversationID == "" || strings.TrimSpace(content) == "" {
		return
	}
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _, err := s.addMessageOnce(store, user, input.ConversationID, Message{ID: requestMessageID(user, input.ConversationID, input.RequestID, "assistant"), Role: "assistant", Content: content + partialSuffix, Model: model, ProviderID: provider, HostID: input.HostID, ContextType: input.ContextType})
	if err != nil && s.cfg.Trace != nil {
		s.cfg.Trace(store, TraceEvent{RequestID: requestID(ctx), Stage: "partial_save_failed"})
	}
}

// persistAssistant runs after a provider has produced a complete answer. It
// deliberately uses a short detached context: a browser disconnect must stop
// the provider stream, but it must not make a completed answer disappear from
// the conversation history. Persistence failures remain visible to the caller
// and are never silently converted into a successful stream.
func (s *Service) persistAssistant(ctx context.Context, userID string, input ChatRequest, model, providerID, content string, started time.Time) error {
	content = stripToolMarkup(content)
	if input.ConversationID == "" || strings.TrimSpace(content) == "" {
		// Headless runs (automation, diagnostics) keep no transcript, and a
		// turn that only proposed a card has no words to keep, but their
		// tokens still count, toward the conversation's spend and budget
		// too (found in acceptance, r422: a turn that stopped on a card was
		// left out of /cost).
		conversationID := usageConversation(ctx, input)
		return s.recordTurnUsage(ctx, usageRecord{UserID: userID, ConversationID: conversationID, ProviderID: providerID, Model: model, LatencyMS: sqlInt64(time.Since(started).Milliseconds()), Streaming: true, Success: true, Purpose: turnPurpose(input)})
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	message, inserted, err := s.addMessageOnce(persistCtx, userID, input.ConversationID, Message{ID: requestMessageID(userID, input.ConversationID, input.RequestID, "assistant"), Role: "assistant", Content: content, Model: model, ProviderID: providerID, HostID: input.HostID, ContextType: input.ContextType})
	if err != nil {
		return fmt.Errorf("persist AI response: %w", err)
	}
	if !inserted {
		return nil
	}
	if err := s.recordTurnUsage(persistCtx, usageRecord{UserID: userID, ConversationID: input.ConversationID, MessageID: message.ID, ProviderID: providerID, Model: model, LatencyMS: sqlInt64(time.Since(started).Milliseconds()), Streaming: true, Success: true, Purpose: turnPurpose(input)}); err != nil {
		return fmt.Errorf("persist AI usage: %w", err)
	}
	// Summaries are an optimization layer. A summary failure is traced as
	// degraded but never changes an already successful provider response.
	if s.summary != nil {
		if messages, listErr := chatMessages(persistCtx, s.db, userID, input.ConversationID); listErr == nil {
			existing, _, _ := s.summary.Get(persistCtx, userID, input.ConversationID)
			if !isModelSummary(existing) {
				// Until the model has written a summary, keep the bounded one.
				if summary := BuildBoundedSummary(messages, input.HostID); summary != "" {
					if _, summaryErr := s.summary.Upsert(persistCtx, ConversationSummary{UserID: userID, ConversationID: input.ConversationID, Summary: summary, Version: 1}); summaryErr != nil && s.cfg.Trace != nil {
						s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "summary_degraded", ElapsedMS: time.Since(started).Milliseconds(), Detail: truncate(redact(summaryErr.Error()), 240)})
					}
				}
			}
			s.refreshSummary(ctx, userID, input, providerID, model, messages, existing.Version)
		} else if s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "summary_degraded", ElapsedMS: time.Since(started).Milliseconds()})
		}
	}
	return nil
}

// persistTool keeps a compact record of each tool call in the conversation
// so a reopened conversation still shows what the assistant looked at.
// textOffset is how much of the answer (in UTF-16 units, as the browser
// counts) had been written when the tool ran, so a reopened conversation
// shows the card at the same point in the answer as the live stream did.
// Persistence is best-effort and never fails the stream.
func (s *Service) persistTool(ctx context.Context, userID string, input ChatRequest, callID, toolName, status string, content any, textOffset int) {
	if input.ConversationID == "" || s == nil || s.db == nil {
		return
	}
	safe := providerSafeToolContent(content)
	if object, ok := content.(map[string]any); ok && status == "confirmation_required" {
		// The transcript is the user's own and the token only works for them,
		// so a reopened conversation can still approve the card.
		if token, _ := object["confirmationToken"].(string); token != "" {
			if view, ok := safe.(map[string]any); ok {
				view["actionToken"] = token
				for _, key := range []string{"source", "tool", "hostId", "risk", "summary", "expiresAt", "undo"} {
					if _, has := view[key]; !has && object[key] != nil {
						view[key] = object[key]
					}
				}
			}
		}
	}
	record := map[string]any{"toolName": toolName, "status": status, "host": input.HostID, "offset": textOffset, "result": boundedToolResult(safe, 6000)}
	encoded, err := json.Marshal(record)
	if err != nil {
		return
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _, _ = s.addMessageOnce(persistCtx, userID, input.ConversationID, Message{ID: requestMessageID(userID, input.ConversationID, input.RequestID+"#"+callID, "tool"), Role: "tool", Content: string(encoded), HostID: input.HostID, ContextType: input.ContextType})
}
