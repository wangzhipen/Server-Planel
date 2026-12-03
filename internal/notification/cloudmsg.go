package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// SMS ("sms") and phone call ("voice") channels go through Alibaba Cloud
// (Dysms, Dyvms) or Tencent Cloud (SMS, VMS). Both need a template approved
// at the provider; the message fills its variables:
//
//	Alibaba Cloud SMS: ${title} and ${content}; voice: ${title}
//	Tencent Cloud SMS: {1} title, {2} content; voice: {1} title
//
// Providers cap a variable's length and refuse links, so both are cut short
// and lines with addresses are dropped.

var phoneShape = regexp.MustCompile(`^\+?[0-9]{6,15}$`)

func validatePhoneChannel(item Channel) error {
	if item.Provider != "aliyun" && item.Provider != "tencent" {
		return fmt.Errorf("%w: %s needs a provider (aliyun or tencent)", ErrInvalid, item.Name)
	}
	if strings.TrimSpace(item.AccessKeyID) == "" || len(item.AccessKeyID) > 128 {
		return fmt.Errorf("%w: %s needs an AccessKey ID", ErrInvalid, item.Name)
	}
	if strings.TrimSpace(item.TemplateID) == "" || len(item.TemplateID) > 64 {
		return fmt.Errorf("%w: %s needs a template ID", ErrInvalid, item.Name)
	}
	if item.Type == "sms" && (strings.TrimSpace(item.SignName) == "" || len(item.SignName) > 64) {
		return fmt.Errorf("%w: %s needs an SMS signature", ErrInvalid, item.Name)
	}
	if item.Provider == "tencent" && (strings.TrimSpace(item.AppID) == "" || len(item.AppID) > 32) {
		return fmt.Errorf("%w: %s needs the Tencent Cloud application ID", ErrInvalid, item.Name)
	}
	if len(item.Phones) == 0 || len(item.Phones) > 10 {
		return fmt.Errorf("%w: 1 to 10 phone numbers", ErrInvalid)
	}
	for _, phone := range item.Phones {
		if !phoneShape.MatchString(phone) {
			return fmt.Errorf("%w: invalid phone number %q", ErrInvalid, phone)
		}
	}
	if len(item.Region) > 32 || len(item.CallerNumber) > 20 {
		return fmt.Errorf("%w: region or caller number too long", ErrInvalid)
	}
	return nil
}

// shortText keeps the first limit characters of the lines without links.
func shortText(value string, limit int) string {
	kept := []string{}
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "://") {
			continue
		}
		kept = append(kept, line)
	}
	value = strings.Join(kept, " ")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit-1]) + "…"
}

func mainlandNumber(phone string) string {
	return strings.TrimPrefix(strings.TrimPrefix(phone, "+86"), "0086")
}

func e164(phone string) string {
	if strings.HasPrefix(phone, "+") {
		return phone
	}
	return "+86" + phone
}

func (c *Channels) sendPhone(ctx context.Context, item Channel, message Message) error {
	title := shortText(levelMark(message.Level)+" "+message.Title, 30)
	content := shortText(message.Text, 30)
	secret := strings.TrimSpace(c.open(item.Secret))
	id := strings.TrimSpace(item.AccessKeyID)
	override := strings.TrimRight(c.open(item.URL), "/")
	var failures []string
	switch {
	case item.Type == "sms" && item.Provider == "aliyun":
		phones := make([]string, 0, len(item.Phones))
		for _, phone := range item.Phones {
			phones = append(phones, mainlandNumber(phone))
		}
		params, _ := json.Marshal(map[string]string{"title": title, "content": content})
		return c.aliyunCall(ctx, orDefault(override, "https://dysmsapi.aliyuncs.com"), "2017-05-25", "SendSms", id, secret, map[string]string{
			"PhoneNumbers": strings.Join(phones, ","), "SignName": item.SignName, "TemplateCode": item.TemplateID, "TemplateParam": string(params),
		})
	case item.Type == "sms":
		phones := make([]string, 0, len(item.Phones))
		for _, phone := range item.Phones {
			phones = append(phones, e164(phone))
		}
		return c.tencentCall(ctx, orDefault(override, "https://sms.tencentcloudapi.com"), "sms", "2021-01-11", "SendSms", orDefault(item.Region, "ap-guangzhou"), id, secret, map[string]any{
			"PhoneNumberSet": phones, "SmsSdkAppId": item.AppID, "SignName": item.SignName, "TemplateId": item.TemplateID, "TemplateParamSet": []string{title, content},
		}, func(response map[string]any) error {
			statuses, _ := response["SendStatusSet"].([]any)
			for _, raw := range statuses {
				status, _ := raw.(map[string]any)
				if code, _ := status["Code"].(string); code != "" && code != "Ok" {
					detail, _ := status["Message"].(string)
					return fmt.Errorf("腾讯云短信：%s %s", code, truncate(detail, 120))
				}
			}
			return nil
		})
	case item.Provider == "aliyun":
		params, _ := json.Marshal(map[string]string{"title": title})
		for _, phone := range item.Phones {
			args := map[string]string{"CalledNumber": mainlandNumber(phone), "TtsCode": item.TemplateID, "TtsParam": string(params), "PlayTimes": "2"}
			if item.CallerNumber != "" {
				args["CalledShowNumber"] = item.CallerNumber
			}
			if err := c.aliyunCall(ctx, orDefault(override, "https://dyvmsapi.aliyuncs.com"), "2017-05-25", "SingleCallByTts", id, secret, args); err != nil {
				failures = append(failures, err.Error())
			}
		}
	default:
		for _, phone := range item.Phones {
			if err := c.tencentCall(ctx, orDefault(override, "https://vms.tencentcloudapi.com"), "vms", "2020-09-02", "SendTtsVoice", orDefault(item.Region, "ap-guangzhou"), id, secret, map[string]any{
				"TemplateId": item.TemplateID, "TemplateParamSet": []string{title}, "CalledNumber": e164(phone), "VoiceSdkAppid": item.AppID, "PlayTimes": 2,
			}, nil); err != nil {
				failures = append(failures, err.Error())
			}
		}
	}
	// A call that reached one number counts: the alert was heard.
	if len(failures) == len(item.Phones) && len(failures) > 0 {
		return errors.New(failures[0])
	}
	return nil
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func cloudEscape(value string) string {
	return strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~").Replace(url.QueryEscape(value))
}

// aliyunCall makes an RPC-style Alibaba Cloud call (HMAC-SHA1) and requires
// Code "OK".
func (c *Channels) aliyunCall(ctx context.Context, endpoint, version, action, id, secret string, extra map[string]string) error {
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	params := map[string]string{"Format": "JSON", "Version": version, "AccessKeyId": id, "SignatureMethod": "HMAC-SHA1", "Timestamp": time.Now().UTC().Format("2006-01-02T15:04:05Z"), "SignatureVersion": "1.0", "SignatureNonce": hex.EncodeToString(raw), "Action": action}
	for key, value := range extra {
		params[key] = value
	}
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, cloudEscape(key)+"="+cloudEscape(params[key]))
	}
	canonical := strings.Join(pairs, "&")
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte("GET&%2F&" + cloudEscape(canonical)))
	target := endpoint + "/?" + canonical + "&Signature=" + cloudEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return errors.New("invalid provider address")
	}
	request.Header.Set("User-Agent", "ServerPanel-Notify")
	response, err := c.httpClient().Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("could not reach the provider: %v", urlErr.Err)
		}
		return errors.New("could not reach the provider")
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
	var reply struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	_ = json.Unmarshal(body, &reply)
	if reply.Code != "OK" {
		if reply.Code == "" {
			return fmt.Errorf("阿里云返回 HTTP %d", response.StatusCode)
		}
		return fmt.Errorf("阿里云：%s %s", reply.Code, truncate(reply.Message, 120))
	}
	return nil
}

// tencentCall makes a Tencent Cloud API 3.0 call (TC3-HMAC-SHA256); check
// reads the Response object of a call that did not fail outright.
func (c *Channels) tencentCall(ctx context.Context, endpoint, service, version, action, region, id, secret string, params map[string]any, check func(map[string]any) error) error {
	payload, _ := json.Marshal(params)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return errors.New("invalid provider address")
	}
	at := time.Now()
	date := at.UTC().Format("2006-01-02")
	sum := func(data []byte) string { digest := sha256.Sum256(data); return hex.EncodeToString(digest[:]) }
	sign := func(key []byte, data string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(data))
		return mac.Sum(nil)
	}
	canonical := "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:" + parsed.Host + "\n\ncontent-type;host\n" + sum(payload)
	scope := date + "/" + service + "/tc3_request"
	toSign := "TC3-HMAC-SHA256\n" + strconv.FormatInt(at.Unix(), 10) + "\n" + scope + "\n" + sum([]byte(canonical))
	key := sign(sign(sign([]byte("TC3"+secret), date), service), "tc3_request")
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid provider address")
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("User-Agent", "ServerPanel-Notify")
	request.Header.Set("X-TC-Action", action)
	request.Header.Set("X-TC-Version", version)
	request.Header.Set("X-TC-Region", region)
	request.Header.Set("X-TC-Timestamp", strconv.FormatInt(at.Unix(), 10))
	request.Header.Set("Authorization", "TC3-HMAC-SHA256 Credential="+id+"/"+scope+", SignedHeaders=content-type;host, Signature="+hex.EncodeToString(sign(key, toSign)))
	response, err := c.httpClient().Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("could not reach the provider: %v", urlErr.Err)
		}
		return errors.New("could not reach the provider")
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
	var envelope struct {
		Response map[string]any `json:"Response"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.Response == nil {
		return fmt.Errorf("腾讯云返回 HTTP %d", response.StatusCode)
	}
	if failure, ok := envelope.Response["Error"].(map[string]any); ok {
		code, _ := failure["Code"].(string)
		detail, _ := failure["Message"].(string)
		return fmt.Errorf("腾讯云：%s %s", code, truncate(detail, 120))
	}
	if check != nil {
		return check(envelope.Response)
	}
	return nil
}
