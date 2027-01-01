package ai

import (
	"context"
	"strings"
	"time"
)

// Context compression. A conversation's model-written summary covers its
// questions and answers up to some point; from then on those messages are
// not sent to the model again, only the summary and what came after it (and
// always the last few turns, so the conversation reads on naturally). Before
// this, the summary was sent on top of the full recent history and saved
// nothing.
//
// Summaries are written automatically every few turns of a long
// conversation and on demand ("compress now"). What each compression and
// each compressed request saved is kept per conversation in ai_settings, so
// no schema change is needed and deleting the conversation removes it.

// compressKeepRecent is how many recent messages are always sent in full.
const compressKeepRecent = 4

// ErrNothingToCompress means the conversation is too short to compress.
var ErrNothingToCompress = errorText("对话还很短，暂不需要压缩")

// CompressionStats is what compression did for one conversation. Token
// counts are estimates (the panel does not run the provider's tokenizer).
type CompressionStats struct {
	Compressions     int       `json:"compressions"`
	AutoCompressions int       `json:"autoCompressions"`
	CoveredMessages  int       `json:"coveredMessages"`
	LastBeforeTokens int       `json:"lastBeforeTokens"`
	LastAfterTokens  int       `json:"lastAfterTokens"`
	SavedTokens      int64     `json:"savedTokens"`
	Requests         int       `json:"requests"`
	LastAt           time.Time `json:"lastAt"`
	// Filled in on reads, not stored.
	Messages int    `json:"messages"`
	Summary  string `json:"summary,omitempty"`
}

func compressionKey(userID, conversationID string) string {
	return "context:" + userID + ":" + conversationID
}

// estimateTokens approximates provider tokens: about 0.7 per CJK character
// and one per four other characters.
func estimateTokens(text string) int {
	return countTokenChars(text).tokens()
}

// Combine unrounded character counts for independently encoded schemas.
type tokenChars struct{ cjk, other int }

func countTokenChars(text string) tokenChars {
	var count tokenChars
	for _, r := range text {
		if r >= 0x2E80 {
			count.cjk++
		} else {
			count.other++
		}
	}
	return count
}

func (c tokenChars) tokens() int {
	return c.cjk*7/10 + (c.other+3)/4
}

func sentTokens(messages []ChatMessage) int {
	return historyTokens(messages, DefaultContextBudget.RecentChars)
}
func historyTokens(messages []ChatMessage, budget int) int {
	total := 0
	for _, message := range boundedRecentMessages(messages, budget) {
		total += estimateTokens(message["content"])
	}
	return total
}

func asChat(messages []Message) []ChatMessage {
	out := make([]ChatMessage, 0, len(messages))
	for _, message := range messages {
		out = append(out, ChatMessage{Role: message.Role, Content: message.Content, Images: message.Images})
	}
	return out
}

func (s *Service) compressionStats(ctx context.Context, userID, conversationID string) CompressionStats {
	var stats CompressionStats
	_ = s.Setting(ctx, compressionKey(userID, conversationID), &stats)
	return stats
}

func (s *Service) saveCompressionStats(ctx context.Context, userID, conversationID string, stats CompressionStats) {
	stats.Messages, stats.Summary = 0, ""
	_ = s.SetSetting(ctx, compressionKey(userID, conversationID), stats)
}

// recordCompression notes a new summary: how much history it replaces.
func (s *Service) recordCompression(ctx context.Context, userID, conversationID string, chat []Message, summary string, auto bool) {
	stats := s.compressionStats(ctx, userID, conversationID)
	if auto {
		stats.AutoCompressions++
	} else {
		stats.Compressions++
	}
	history := asChat(chat)
	keep := history
	if len(keep) > compressKeepRecent {
		keep = keep[len(keep)-compressKeepRecent:]
	}
	stats.CoveredMessages = len(chat)
	stats.LastBeforeTokens = sentTokens(history)
	stats.LastAfterTokens = estimateTokens(summary) + sentTokens(keep)
	stats.LastAt = s.cfg.Now().UTC()
	s.saveCompressionStats(ctx, userID, conversationID, stats)
}

// compressHistory drops the history a model summary already covers from a
// chat request. It returns how many messages it dropped and the tokens that
// saved (the summary itself was sent before this too).
func (s *Service) compressHistory(ctx context.Context, userID string, input ChatRequest) ([]ChatMessage, int, int) {
	messages := input.Messages
	if s.summary == nil || input.ConversationID == "" || len(messages) < 2 {
		return messages, 0, 0
	}
	summary, ok, err := s.summary.Get(ctx, userID, input.ConversationID)
	if err != nil || !ok || containsSensitiveMemory(summary.Summary) || !isModelSummary(summary) {
		return messages, 0, 0 // no model summary yet: nothing replaces the history
	}
	var stored int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_messages WHERE conversation_id=? AND role IN ('user','assistant')`, input.ConversationID).Scan(&stored); err != nil {
		return messages, 0, 0
	}
	history, current := messages[:len(messages)-1], messages[len(messages)-1]
	keep := max(stored-summary.Version, compressKeepRecent)
	if keep >= len(history) {
		return messages, 0, 0
	}
	kept := append(append([]ChatMessage{}, history[len(history)-keep:]...), current)
	budget := contextPlanFrom(ctx, input.Model).budget()
	// Include the current question on both sides: it consumes recent space too.
	saved := max(0, historyTokens(messages, budget.RecentChars)-historyTokens(kept, budget.RecentChars)-estimateTokens(summaryBlock(summary.Summary, budget.SummaryChars)))
	stats := s.compressionStats(ctx, userID, input.ConversationID)
	stats.Requests++
	stats.SavedTokens += int64(saved)
	s.saveCompressionStats(ctx, userID, input.ConversationID, stats)
	return kept, len(history) - keep, saved
}

// ConversationCompression reports what compression did for a conversation.
func (s *Service) ConversationCompression(ctx context.Context, userID, conversationID string) (CompressionStats, error) {
	if err := s.ready(); err != nil {
		return CompressionStats{}, err
	}
	chat, err := chatMessages(ctx, s.db, userID, conversationID)
	if err != nil {
		return CompressionStats{}, err
	}
	stats := s.compressionStats(ctx, userID, conversationID)
	stats.Messages = len(chat)
	if s.summary != nil {
		if summary, ok, _ := s.summary.Get(ctx, userID, conversationID); ok && isModelSummary(summary) {
			stats.Summary = summary.Summary
		}
	}
	return stats, nil
}

// CompressConversation writes a model summary of the whole conversation now,
// so the next request sends that summary instead of the history.
func (s *Service) CompressConversation(ctx context.Context, userID, conversationID, providerID, model string) (CompressionStats, error) {
	if err := s.ready(); err != nil {
		return CompressionStats{}, err
	}
	if s.summary == nil {
		return CompressionStats{}, ErrUnavailable
	}
	chat, err := chatMessages(ctx, s.db, userID, conversationID)
	if err != nil {
		return CompressionStats{}, err
	}
	if len(chat) <= compressKeepRecent+1 {
		return CompressionStats{}, ErrNothingToCompress
	}
	// The model the conversation is switching to (when given) writes the
	// summary it will read; otherwise the one that answered last.
	if strings.TrimSpace(providerID) == "" {
		for i := len(chat) - 1; i >= 0; i-- {
			if chat[i].Role == "assistant" && strings.TrimSpace(chat[i].ProviderID) != "" {
				providerID, model = chat[i].ProviderID, chat[i].Model
				break
			}
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := s.writeModelSummary(runCtx, userID, conversationID, providerID, model, chat, false); err != nil {
		return CompressionStats{}, err
	}
	return s.ConversationCompression(ctx, userID, conversationID)
}

func (s *Service) deleteCompressionStats(ctx context.Context, userID, conversationID string) {
	if s.extensions() {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_settings WHERE key=?`, compressionKey(userID, conversationID))
	}
}

// modelSummaryHeader starts every model-written summary; the bounded
// fallback summary never does. A manual compression of a short conversation
// covers fewer messages than the automatic threshold, so the count alone
// cannot tell the two apart.
const modelSummaryHeader = "对话摘要（模型生成"

func isModelSummary(summary ConversationSummary) bool {
	return strings.HasPrefix(summary.Summary, modelSummaryHeader)
}
