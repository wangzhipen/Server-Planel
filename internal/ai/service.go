package ai

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Config struct {
	ProviderID   string
	ProviderName string
	BaseURL      string
	Model        string
	APIKey       string
	Reasoning    bool
	AllowHTTP    bool
	AllowPrivate bool
	HTTPClient   *http.Client
	Context      func(context.Context, string, string, string, string) (string, error)
	Now          func() time.Time
}

type Service struct {
	db  *sql.DB
	cfg Config
}

func NewService(db *sql.DB, cfg Config) *Service {
	if cfg.ProviderID == "" {
		cfg.ProviderID = "default"
	}
	if cfg.ProviderName == "" {
		cfg.ProviderName = cfg.ProviderID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	service := &Service{db: db, cfg: cfg}
	if db != nil {
		_ = ensureSchema(context.Background(), db)
	}
	return service
}

func (s *Service) Providers() []Provider {
	if s == nil || s.db == nil || strings.TrimSpace(s.cfg.BaseURL) == "" || strings.TrimSpace(s.cfg.Model) == "" {
		return []Provider{}
	}
	return []Provider{{ID: s.cfg.ProviderID, Name: s.cfg.ProviderName, Model: s.cfg.Model, Reasoning: s.cfg.Reasoning}}
}

func (s *Service) CreateConversation(ctx context.Context, userID, title, hostID string) (Conversation, error) {
	if s == nil || s.db == nil {
		return Conversation{}, ErrUnavailable
	}
	userID, title, hostID = strings.TrimSpace(userID), strings.TrimSpace(title), strings.TrimSpace(hostID)
	if userID == "" || title == "" || len(title) > 160 || len(hostID) > 128 {
		return Conversation{}, ErrInvalid
	}
	now := s.cfg.Now().UTC()
	item := Conversation{ID: uuidString(), Title: title, UserID: userID, DefaultHostID: hostID, CreatedAt: now, UpdatedAt: now}
	if err := createConversation(ctx, s.db, item); err != nil {
		return Conversation{}, err
	}
	return item, nil
}

func (s *Service) ListConversations(ctx context.Context, userID string, limit, offset int) ([]Conversation, int, error) {
	if s == nil || s.db == nil {
		return nil, 0, ErrUnavailable
	}
	return listConversations(ctx, s.db, userID, limit, offset)
}

func (s *Service) GetConversation(ctx context.Context, userID, id string) (Conversation, error) {
	if s == nil || s.db == nil {
		return Conversation{}, ErrUnavailable
	}
	item, err := getConversation(ctx, s.db, userID, id)
	if err == sql.ErrNoRows {
		return Conversation{}, ErrNotFound
	}
	return item, err
}

func (s *Service) UpdateConversation(ctx context.Context, userID, id, title, hostID string) (Conversation, error) {
	item, err := s.GetConversation(ctx, userID, id)
	if err != nil {
		return Conversation{}, err
	}
	if strings.TrimSpace(title) != "" {
		item.Title = strings.TrimSpace(title)
	}
	if hostID != "" {
		item.DefaultHostID = strings.TrimSpace(hostID)
	}
	if item.Title == "" || len(item.Title) > 160 || len(item.DefaultHostID) > 128 {
		return Conversation{}, ErrInvalid
	}
	item.UpdatedAt = s.cfg.Now().UTC()
	if err := updateConversation(ctx, s.db, userID, item); err != nil {
		return Conversation{}, err
	}
	return item, nil
}

func (s *Service) DeleteConversation(ctx context.Context, userID, id string) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	return deleteConversation(ctx, s.db, userID, id)
}

func (s *Service) AddMessage(ctx context.Context, userID, conversationID string, item Message) (Message, error) {
	if s == nil || s.db == nil {
		return Message{}, ErrUnavailable
	}
	item.Role, item.Content = strings.TrimSpace(item.Role), strings.TrimSpace(item.Content)
	if (item.Role != "user" && item.Role != "assistant") || item.Content == "" || len(item.Content) > 12000 {
		return Message{}, ErrInvalid
	}
	return addMessage(ctx, s.db, userID, conversationID, item)
}

func (s *Service) Messages(ctx context.Context, userID, conversationID string, limit, offset int) ([]Message, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	return listMessages(ctx, s.db, userID, conversationID, limit, offset)
}
func (s *Service) UsageSummary(ctx context.Context, userID string, from time.Time) (UsageSummary, error) {
	if s == nil || s.db == nil {
		return UsageSummary{}, ErrUnavailable
	}
	return usageSummary(ctx, s.db, userID, from)
}

func (s *Service) RecordUsage(ctx context.Context, item usageRecord) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = s.cfg.Now().UTC()
	}
	return recordUsage(ctx, s.db, item)
}

func (s *Service) APIKey() string {
	if s == nil {
		return ""
	}
	return s.cfg.APIKey
}
func (s *Service) BaseURL() string {
	if s == nil {
		return ""
	}
	return s.cfg.BaseURL
}
func (s *Service) DefaultModel() string {
	if s == nil {
		return ""
	}
	return s.cfg.Model
}
func (s *Service) ProviderID() string {
	if s == nil {
		return ""
	}
	return s.cfg.ProviderID
}

func uuidString() string { return uuid.NewString() }
