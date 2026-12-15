package ai

import "time"

type Provider struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Model        string            `json:"model"`
	Reasoning    bool              `json:"reasoning"`
	Enabled      bool              `json:"enabled"`
	Capabilities *CapabilityReport `json:"capabilities,omitempty"`
}

type Conversation struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	UserID        string    `json:"-"`
	DefaultHostID string    `json:"defaultHostId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	// Tokens is what the whole conversation has used so far.
	Tokens int64 `json:"tokens,omitempty"`
	// Match is the text that matched a search, when not the title.
	Match string `json:"match,omitempty"`
}

type Message struct {
	Images         []string  `json:"images,omitempty"`
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	Role           string    `json:"role"`
	Content        string    `json:"content"`
	Model          string    `json:"model,omitempty"`
	ProviderID     string    `json:"providerId,omitempty"`
	HostID         string    `json:"hostId,omitempty"`
	ContextType    string    `json:"contextType,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	// Tokens is the usage of the turn that produced an assistant message.
	Tokens int64 `json:"tokens,omitempty"`
}

type UsageSummary struct {
	Requests    int     `json:"requests"`
	Successes   int     `json:"successes"`
	KnownTokens int64   `json:"knownTokens"`
	AvgLatency  float64 `json:"avgLatencyMs"`
}

type ChatMessage struct {
	Images  []string `json:"-"` // restored server-side from the owned conversation
	Role    string   `json:"role"`
	Content string   `json:"content"`
}

// ChatConfirm names the card being approved and how to report it.
type ChatConfirm struct {
	Token  string `json:"token"`
	Source string `json:"source,omitempty"`
	Tool   string `json:"tool,omitempty"`
	HostID string `json:"hostId,omitempty"`
	// NoteOK and NoteFailed are the transcript notes, in the user's language.
	NoteOK     string `json:"noteOk,omitempty"`
	NoteFailed string `json:"noteFailed,omitempty"`
}

type ChatRequest struct {
	RequestID      string        `json:"requestId,omitempty"`
	ProviderID     string        `json:"providerId"`
	Model          string        `json:"model"`
	ConversationID string        `json:"conversationId"`
	Messages       []ChatMessage `json:"messages"`
	HostID         string        `json:"hostId"`
	ContextType    string        `json:"contextType"`
	// Page is what the user was looking at when they asked (plan I1).
	Page      *PageContext `json:"page,omitempty"`
	Reasoning bool         `json:"reasoning"`
	// Mode is "fast", "standard" or "deep"; empty falls back to Reasoning.
	Mode            string `json:"mode,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	// ContextWindow is the context size the person chose, in tokens; 0 leaves
	// it to the model list and the model's family.
	ContextWindow int `json:"contextWindow,omitempty"`
	// Memory turns long-term memory on (nil or true) or off for this turn.
	Memory *bool `json:"memory,omitempty"`
	// Images are screenshots (data URLs) attached to the last user message.
	Images []string `json:"images,omitempty"`
	// Regenerate replaces the conversation's last turn when it asked the
	// same question.
	Regenerate bool `json:"regenerate,omitempty"`
	// ReplaceQuestion is the text of the conversation's last question when
	// it was edited: that turn is dropped and the edited one asked instead.
	ReplaceQuestion string `json:"replaceQuestion,omitempty"`
	// Autonomy "auto" runs L2 changes without a card; L3 always waits for the
	// user. Empty means every change is confirmed.
	Autonomy string `json:"autonomy,omitempty"`
	// PermissionMode is default, acceptEdits, plan or auto (DA6); empty
	// follows Autonomy.
	PermissionMode string `json:"permissionMode,omitempty"`
	// ReviewEdits stages the run's file edits for the person to review
	// before they are written (DA7, D9).
	ReviewEdits bool `json:"reviewEdits,omitempty"`
	// ConfirmActions approves waiting cards and continues the turn with their
	// results, all inside one run.
	ConfirmActions []ChatConfirm `json:"confirmActions,omitempty"`
	// Client is what the Windows client offers in this turn (plan CA2).
	Client *ClientInfo `json:"client,omitempty"`
	// WorkspaceID is the working folder picked for this conversation (DA1):
	// the workspace tools use it when a call names none.
	WorkspaceID string `json:"workspaceId,omitempty"`
	// ClientResults answer client_pending cards and continue the turn.
	ClientResults []ClientToolResult `json:"clientResults,omitempty"`
	// OnAutoAction records a change that ran without a card.
	OnAutoAction func(tool, hostID, summary string, err error) `json:"-"`
	// Headless runs (automation) only get read-only tools and never wait for
	// a confirmation.
	Headless bool `json:"-"`
	// SubAgent marks a sub-agent's run (DA5): its tools, prompt and
	// workspaces; it never asks for a confirmation.
	SubAgent *SubAgentRun `json:"-"`
	UserID   string       `json:"-"`
	UserRole string       `json:"-"`
}

var (
	ErrProviderOutcomeUnknown     = errorText("AI provider request was sent but its outcome is unknown")
	ErrProviderRetryBudget        = errorText("AI provider retry budget exhausted")
	ErrProviderContext            = errorText("AI provider refused the request for its size")
	ErrUnavailable                = errorText("AI service unavailable")
	ErrNotFound                   = errorText("AI conversation not found")
	ErrReasoningEffortUnavailable = errorText("AI reasoning effort is not verified for this provider and model")
	ErrInvalid                    = errorText("AI request is invalid")
	ErrProviderUnavailable        = errorText("AI provider is unavailable")
	ErrProviderAuth               = errorText("AI provider authentication failed")
	ErrProviderQuota              = errorText("AI provider quota exceeded")
	ErrProviderModel              = errorText("AI provider model unavailable")
	ErrProviderTimeout            = errorText("AI provider request timed out")
	ErrConversationHostMismatch   = errorText("AI conversation is bound to a different host")
	ErrDuplicateRequest           = errorText("AI request is already in progress")
)

type errorText string

func (e errorText) Error() string { return string(e) }
