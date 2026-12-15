package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Telegram channels with AckButton put an "acknowledge" button under each
// alert. RunTelegramAck asks Telegram for button presses (getUpdates, so the
// panel needs no public address) and acknowledges the alert in the panel
// when the press comes from the channel's own chat.

// AckFunc acknowledges alert centre event eventID on behalf of user.
type AckFunc func(ctx context.Context, eventID, user string) error

func ackKeyboard(text, data string) map[string]any {
	return map[string]any{"inline_keyboard": [][]map[string]string{{{"text": text, "callback_data": data}}}}
}

type telegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Callback *struct {
		ID   string `json:"id"`
		Data string `json:"data"`
		From struct {
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
			ID        int64  `json:"id"`
		} `json:"from"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID       int64  `json:"id"`
				Username string `json:"username"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}

// sameChat says whether a chat is the one a channel posts to (a numeric id
// or an @name).
func sameChat(configured string, id int64, username string) bool {
	configured = strings.TrimSpace(configured)
	if strings.HasPrefix(configured, "@") {
		return username != "" && strings.EqualFold(configured, "@"+username)
	}
	return configured == strconv.FormatInt(id, 10)
}

// RunTelegramAck polls until stop closes. Channels that share a bot token
// share one poll: Telegram allows a single getUpdates per bot (a second
// gets 409 and they steal each other's updates), and a press is handed to
// the channel whose chat it came from.
func (c *Channels) RunTelegramAck(stop <-chan struct{}, ack AckFunc) {
	if c == nil || ack == nil {
		return
	}
	offsets := map[string]int64{}
	resting := map[string]time.Time{}
	for {
		select {
		case <-stop:
			return
		default:
		}
		items, _ := c.load(context.Background())
		polled := 0
		for token, group := range telegramAckGroups(items, c.open) {
			if time.Now().Before(resting[token]) {
				continue
			}
			polled++
			err := c.pollTelegram(stop, token, group, offsets, ack)
			for _, item := range group {
				c.setAckError(item.ID, err)
			}
			if err != nil {
				resting[token] = time.Now().Add(time.Minute)
			}
		}
		if polled == 0 {
			select {
			case <-stop:
				return
			case <-time.After(30 * time.Second):
			}
		}
	}
}

// telegramAckGroups is the enabled Telegram channels with the button, by
// API address and bot token.
func telegramAckGroups(items []Channel, open func(string) string) map[string][]Channel {
	groups := map[string][]Channel{}
	for _, item := range items {
		if !item.Enabled || item.Type != "telegram" || !item.AckButton || strings.TrimSpace(item.Secret) == "" {
			continue
		}
		key := strings.TrimRight(open(item.URL), "/") + "|" + open(item.Secret)
		groups[key] = append(groups[key], item)
	}
	return groups
}

// ErrTelegramWebhook means the bot delivers updates to a webhook, so the
// panel cannot read button presses with getUpdates.
var ErrTelegramWebhook = errors.New("this bot has a webhook set, so the panel cannot read button presses; remove it (deleteWebhook) or use another bot / 这个 bot 设置了 webhook，面板读不到按钮点击；请删除 webhook（deleteWebhook）或换一个 bot")

func (c *Channels) setAckError(id string, err error) {
	c.ackMu.Lock()
	defer c.ackMu.Unlock()
	if c.ackErrors == nil {
		c.ackErrors = map[string]string{}
	}
	if err == nil {
		delete(c.ackErrors, id)
		return
	}
	c.ackErrors[id] = err.Error()
}

func (c *Channels) ackError(id string) string {
	c.ackMu.Lock()
	defer c.ackMu.Unlock()
	return c.ackErrors[id]
}

func (c *Channels) telegramBase(item Channel) string {
	base := strings.TrimRight(c.open(item.URL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	return base + "/bot" + c.open(item.Secret)
}

func (c *Channels) pollTelegram(stop <-chan struct{}, token string, group []Channel, offsets map[string]int64, ack AckFunc) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	base := c.telegramBase(group[0])
	body, _ := json.Marshal(map[string]any{"offset": offsets[token], "timeout": 25, "limit": 20, "allowed_updates": []string{"callback_query"}})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/getUpdates", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	client := c.Client
	if client == nil {
		plain := c.httpClient()
		client = &http.Client{Timeout: 35 * time.Second, Transport: plain.Transport, CheckRedirect: plain.CheckRedirect}
	}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("could not reach Telegram")
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	var reply struct {
		OK          bool             `json:"ok"`
		Description string           `json:"description"`
		Result      []telegramUpdate `json:"result"`
	}
	_ = json.Unmarshal(raw, &reply)
	if response.StatusCode == http.StatusConflict {
		if strings.Contains(strings.ToLower(reply.Description), "webhook") {
			return ErrTelegramWebhook
		}
		return errors.New("another program is reading this bot's updates (getUpdates 409) / 另一个程序正在读取这个 bot 的更新")
	}
	if !reply.OK {
		if reply.Description != "" {
			return errors.New("telegram refused getUpdates: " + truncate(reply.Description, 160))
		}
		return errors.New("telegram refused getUpdates")
	}
	for _, update := range reply.Result {
		if update.UpdateID >= offsets[token] {
			offsets[token] = update.UpdateID + 1
		}
		c.handleTelegramPress(ctx, base, telegramChannelFor(group, update), update, ack)
	}
	return nil
}

// telegramChannelFor is the channel of the chat a press came from; the
// first channel (which then refuses it) when no channel posts there.
func telegramChannelFor(group []Channel, update telegramUpdate) Channel {
	if press := update.Callback; press != nil && press.Message != nil {
		for _, item := range group {
			if sameChat(item.ChatID, press.Message.Chat.ID, press.Message.Chat.Username) {
				return item
			}
		}
	}
	return group[0]
}

func (c *Channels) handleTelegramPress(ctx context.Context, base string, item Channel, update telegramUpdate, ack AckFunc) {
	press := update.Callback
	if press == nil || press.Message == nil {
		return
	}
	answer := func(text string) {
		_ = c.post(ctx, base+"/answerCallbackQuery", map[string]any{"callback_query_id": press.ID, "text": text}, nil, nil)
	}
	if !sameChat(item.ChatID, press.Message.Chat.ID, press.Message.Chat.Username) {
		answer("这个按钮不属于这个会话 / Not this chat's button")
		return
	}
	eventID, isAck := strings.CutPrefix(press.Data, "ack:")
	if !isAck {
		answer("已确认过 / Already acknowledged")
		return
	}
	who := press.From.Username
	if who != "" {
		who = "@" + who
	} else {
		who = strings.TrimSpace(press.From.FirstName)
		if who == "" {
			who = strconv.FormatInt(press.From.ID, 10)
		}
	}
	if err := ack(ctx, eventID, "telegram:"+who); err != nil {
		answer("确认失败 / Could not acknowledge")
		return
	}
	answer("已确认 / Acknowledged")
	_ = c.post(ctx, base+"/editMessageReplyMarkup", map[string]any{"chat_id": press.Message.Chat.ID, "message_id": press.Message.MessageID, "reply_markup": ackKeyboard("✅ "+who+" 已确认 / acknowledged", "done")}, nil, nil)
}
