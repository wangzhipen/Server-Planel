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

// RunTelegramAck polls until stop closes.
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
		for _, item := range items {
			if !item.Enabled || item.Type != "telegram" || !item.AckButton || time.Now().Before(resting[item.ID]) {
				continue
			}
			polled++
			if err := c.pollTelegram(stop, item, offsets, ack); err != nil {
				resting[item.ID] = time.Now().Add(time.Minute)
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

func (c *Channels) telegramBase(item Channel) string {
	base := strings.TrimRight(c.open(item.URL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	return base + "/bot" + c.open(item.Secret)
}

func (c *Channels) pollTelegram(stop <-chan struct{}, item Channel, offsets map[string]int64, ack AckFunc) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	base := c.telegramBase(item)
	body, _ := json.Marshal(map[string]any{"offset": offsets[item.ID], "timeout": 25, "limit": 20, "allowed_updates": []string{"callback_query"}})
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
		OK     bool             `json:"ok"`
		Result []telegramUpdate `json:"result"`
	}
	if json.Unmarshal(raw, &reply) != nil || !reply.OK {
		return errors.New("telegram refused getUpdates")
	}
	for _, update := range reply.Result {
		if update.UpdateID >= offsets[item.ID] {
			offsets[item.ID] = update.UpdateID + 1
		}
		c.handleTelegramPress(ctx, base, item, update, ack)
	}
	return nil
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
