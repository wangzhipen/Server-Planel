// Package dnsprovider creates and removes TXT records through DNS provider
// APIs (Alibaba Cloud DNS, Tencent Cloud DNSPod, Cloudflare), for ACME
// DNS-01 validation. Each call finds the zone that holds the name from the
// domains the account can see.
package dnsprovider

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
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kinds are the supported providers.
const (
	Aliyun     = "aliyun"
	Tencent    = "tencent"
	Cloudflare = "cloudflare"
)

var ErrInvalid = errors.New("invalid DNS provider request")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Credentials authenticate to one provider account. Cloudflare uses Token;
// the others use ID and Secret.
type Credentials struct {
	Kind   string `json:"kind"`
	ID     string `json:"id,omitempty"`
	Secret string `json:"secret,omitempty"`
	Token  string `json:"token,omitempty"`
}

// Check reports what is missing.
func (c Credentials) Check() error {
	switch c.Kind {
	case Aliyun, Tencent:
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Secret) == "" {
			return invalid("请填写 AccessKey ID 和 Secret")
		}
	case Cloudflare:
		if strings.TrimSpace(c.Token) == "" {
			return invalid("请填写 Cloudflare API Token")
		}
	default:
		return invalid("不支持的 DNS 服务商")
	}
	return nil
}

// Record identifies a created record so it can be removed.
type Record struct {
	Zone string `json:"zone"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Client talks to one account. Endpoints are replaceable for tests.
type Client struct {
	Credentials Credentials
	HTTP        *http.Client
	AliyunURL   string
	TencentURL  string
	CloudURL    string
	now         func() time.Time
}

func New(credentials Credentials) *Client {
	return &Client{Credentials: credentials, HTTP: &http.Client{Timeout: 20 * time.Second}, AliyunURL: "https://alidns.aliyuncs.com/", TencentURL: "https://dnspod.tencentcloudapi.com/", CloudURL: "https://api.cloudflare.com/client/v4", now: time.Now}
}

// Zones lists the domains the account manages.
func (c *Client) Zones(ctx context.Context) ([]string, error) {
	if err := c.Credentials.Check(); err != nil {
		return nil, err
	}
	switch c.Credentials.Kind {
	case Aliyun:
		return c.aliyunZones(ctx)
	case Tencent:
		return c.tencentZones(ctx)
	default:
		zones, err := c.cloudZones(ctx)
		names := []string{}
		for _, zone := range zones {
			names = append(names, zone.name)
		}
		return names, err
	}
}

// zoneFor picks the longest zone that contains fqdn.
func zoneFor(fqdn string, zones []string) (zone, sub string, ok bool) {
	fqdn = strings.TrimSuffix(strings.ToLower(fqdn), ".")
	for _, candidate := range zones {
		candidate = strings.TrimSuffix(strings.ToLower(candidate), ".")
		if (fqdn == candidate || strings.HasSuffix(fqdn, "."+candidate)) && len(candidate) > len(zone) {
			zone = candidate
		}
	}
	if zone == "" {
		return "", "", false
	}
	sub = strings.TrimSuffix(strings.TrimSuffix(fqdn, zone), ".")
	if sub == "" {
		sub = "@"
	}
	return zone, sub, true
}

// AddTXT creates a TXT record for fqdn (e.g. _acme-challenge.example.com).
func (c *Client) AddTXT(ctx context.Context, fqdn, value string) (Record, error) {
	if err := c.Credentials.Check(); err != nil {
		return Record{}, err
	}
	switch c.Credentials.Kind {
	case Aliyun:
		zones, err := c.aliyunZones(ctx)
		if err != nil {
			return Record{}, err
		}
		zone, sub, ok := zoneFor(fqdn, zones)
		if !ok {
			return Record{}, invalid("这个阿里云账号下没有 %s 的域名", fqdn)
		}
		var out struct {
			RecordID string `json:"RecordId"`
		}
		err = c.aliyun(ctx, "AddDomainRecord", map[string]string{"DomainName": zone, "RR": sub, "Type": "TXT", "Value": value, "TTL": "600"}, &out)
		return Record{Zone: zone, ID: out.RecordID, Name: fqdn}, err
	case Tencent:
		zones, err := c.tencentZones(ctx)
		if err != nil {
			return Record{}, err
		}
		zone, sub, ok := zoneFor(fqdn, zones)
		if !ok {
			return Record{}, invalid("这个腾讯云账号下没有 %s 的域名", fqdn)
		}
		var out struct {
			RecordID int64 `json:"RecordId"`
		}
		err = c.tencent(ctx, "CreateRecord", map[string]any{"Domain": zone, "SubDomain": sub, "RecordType": "TXT", "RecordLine": "默认", "Value": value, "TTL": 600}, &out)
		return Record{Zone: zone, ID: strconv.FormatInt(out.RecordID, 10), Name: fqdn}, err
	default:
		zones, err := c.cloudZones(ctx)
		if err != nil {
			return Record{}, err
		}
		names := []string{}
		ids := map[string]string{}
		for _, zone := range zones {
			names = append(names, zone.name)
			ids[strings.ToLower(zone.name)] = zone.id
		}
		zone, _, ok := zoneFor(fqdn, names)
		if !ok {
			return Record{}, invalid("这个 Cloudflare 账号下没有 %s 的域名", fqdn)
		}
		var out struct {
			ID string `json:"id"`
		}
		err = c.cloud(ctx, http.MethodPost, "/zones/"+ids[zone]+"/dns_records", map[string]any{"type": "TXT", "name": fqdn, "content": value, "ttl": 120}, &out)
		return Record{Zone: ids[zone], ID: out.ID, Name: fqdn}, err
	}
}

// Remove deletes a record AddTXT created.
func (c *Client) Remove(ctx context.Context, record Record) error {
	if record.ID == "" {
		return nil
	}
	switch c.Credentials.Kind {
	case Aliyun:
		return c.aliyun(ctx, "DeleteDomainRecord", map[string]string{"RecordId": record.ID}, nil)
	case Tencent:
		id, _ := strconv.ParseInt(record.ID, 10, 64)
		return c.tencent(ctx, "DeleteRecord", map[string]any{"Domain": record.Zone, "RecordId": id}, nil)
	default:
		return c.cloud(ctx, http.MethodDelete, "/zones/"+record.Zone+"/dns_records/"+record.ID, nil, nil)
	}
}

func nonce() string {
	buffer := make([]byte, 12)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (c *Client) do(request *http.Request) ([]byte, int, error) {
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("无法连接 DNS 服务商：%w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	return body, response.StatusCode, err
}

// ---- Alibaba Cloud (RPC style, HMAC-SHA1) ----

func aliyunEscape(value string) string {
	escaped := url.QueryEscape(value)
	return strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~").Replace(escaped)
}

// aliyunSign returns the signed query string.
func aliyunSign(secret string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, aliyunEscape(key)+"="+aliyunEscape(params[key]))
	}
	canonical := strings.Join(pairs, "&")
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte("GET&%2F&" + aliyunEscape(canonical)))
	return canonical + "&Signature=" + aliyunEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func (c *Client) aliyun(ctx context.Context, action string, extra map[string]string, out any) error {
	params := map[string]string{"Format": "JSON", "Version": "2015-01-09", "AccessKeyId": strings.TrimSpace(c.Credentials.ID), "SignatureMethod": "HMAC-SHA1", "Timestamp": c.now().UTC().Format("2006-01-02T15:04:05Z"), "SignatureVersion": "1.0", "SignatureNonce": nonce(), "Action": action}
	for key, value := range extra {
		params[key] = value
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.AliyunURL+"?"+aliyunSign(strings.TrimSpace(c.Credentials.Secret), params), nil)
	if err != nil {
		return err
	}
	body, status, err := c.do(request)
	if err != nil {
		return err
	}
	var failure struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	if status != http.StatusOK {
		_ = json.Unmarshal(body, &failure)
		return fmt.Errorf("阿里云 DNS：%s %s", failure.Code, failure.Message)
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

func (c *Client) aliyunZones(ctx context.Context) ([]string, error) {
	zones := []string{}
	for page := 1; page <= 20; page++ {
		var out struct {
			TotalCount int `json:"TotalCount"`
			Domains    struct {
				Domain []struct {
					DomainName string `json:"DomainName"`
				} `json:"Domain"`
			} `json:"Domains"`
		}
		if err := c.aliyun(ctx, "DescribeDomains", map[string]string{"PageNumber": strconv.Itoa(page), "PageSize": "100"}, &out); err != nil {
			return nil, err
		}
		for _, domain := range out.Domains.Domain {
			zones = append(zones, domain.DomainName)
		}
		if len(out.Domains.Domain) < 100 || len(zones) >= out.TotalCount {
			break
		}
	}
	return zones, nil
}

// ---- Tencent Cloud (API 3.0, TC3-HMAC-SHA256) ----

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// tencentAuthorization signs one request.
func tencentAuthorization(id, secret, host string, payload []byte, at time.Time) string {
	date := at.UTC().Format("2006-01-02")
	canonical := "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:" + host + "\n\ncontent-type;host\n" + sha256Hex(payload)
	scope := date + "/dnspod/tc3_request"
	toSign := "TC3-HMAC-SHA256\n" + strconv.FormatInt(at.Unix(), 10) + "\n" + scope + "\n" + sha256Hex([]byte(canonical))
	key := hmacSHA256(hmacSHA256(hmacSHA256([]byte("TC3"+secret), date), "dnspod"), "tc3_request")
	return "TC3-HMAC-SHA256 Credential=" + id + "/" + scope + ", SignedHeaders=content-type;host, Signature=" + hex.EncodeToString(hmacSHA256(key, toSign))
}

func (c *Client) tencent(ctx context.Context, action string, params map[string]any, out any) error {
	payload, _ := json.Marshal(params)
	endpoint, err := url.Parse(c.TencentURL)
	if err != nil {
		return err
	}
	at := c.now()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TencentURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("X-TC-Action", action)
	request.Header.Set("X-TC-Version", "2021-03-23")
	request.Header.Set("X-TC-Timestamp", strconv.FormatInt(at.Unix(), 10))
	request.Header.Set("Authorization", tencentAuthorization(strings.TrimSpace(c.Credentials.ID), strings.TrimSpace(c.Credentials.Secret), endpoint.Host, payload, at))
	body, _, err := c.do(request)
	if err != nil {
		return err
	}
	var envelope struct {
		Response json.RawMessage `json:"Response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("腾讯云 DNS 返回了无法识别的内容")
	}
	var failure struct {
		Error *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	}
	_ = json.Unmarshal(envelope.Response, &failure)
	if failure.Error != nil {
		// An account without domains answers ResourceNotFound.NoDataOfDomain.
		if (action == "DescribeDomainList" || action == "DescribeRecordList") && strings.HasPrefix(failure.Error.Code, "ResourceNotFound") {
			return nil
		}
		return fmt.Errorf("腾讯云 DNS：%s %s", failure.Error.Code, failure.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(envelope.Response, out)
	}
	return nil
}

func (c *Client) tencentZones(ctx context.Context) ([]string, error) {
	var out struct {
		DomainList []struct {
			Name string `json:"Name"`
		} `json:"DomainList"`
	}
	if err := c.tencent(ctx, "DescribeDomainList", map[string]any{"Limit": 3000}, &out); err != nil {
		return nil, err
	}
	zones := []string{}
	for _, domain := range out.DomainList {
		zones = append(zones, domain.Name)
	}
	return zones, nil
}

// ---- Cloudflare (API token) ----

type cloudZone struct{ id, name string }

func (c *Client) cloud(ctx context.Context, method, path string, input any, out any) error {
	var body io.Reader
	if input != nil {
		payload, _ := json.Marshal(input)
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.CloudURL+path, body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Credentials.Token))
	request.Header.Set("Content-Type", "application/json")
	data, _, err := c.do(request)
	if err != nil {
		return err
	}
	var envelope struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("Cloudflare 返回了无法识别的内容")
	}
	if !envelope.Success {
		messages := []string{}
		for _, item := range envelope.Errors {
			messages = append(messages, item.Message)
		}
		return fmt.Errorf("Cloudflare：%s", strings.Join(messages, "; "))
	}
	if out != nil && len(envelope.Result) > 0 {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

func (c *Client) cloudZones(ctx context.Context) ([]cloudZone, error) {
	zones := []cloudZone{}
	for page := 1; page <= 20; page++ {
		var out []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := c.cloud(ctx, http.MethodGet, "/zones?per_page=50&page="+strconv.Itoa(page), nil, &out); err != nil {
			return nil, err
		}
		for _, zone := range out {
			zones = append(zones, cloudZone{zone.ID, zone.Name})
		}
		if len(out) < 50 {
			break
		}
	}
	return zones, nil
}

// ---- propagation ----

// Resolvers are used when a zone's own nameservers cannot be found.
var Resolvers = []string{"223.5.5.5:53", "119.29.29.29:53", "1.1.1.1:53"}

// Nameservers returns the zone's authoritative servers (host:53), which is
// where the certificate authority looks, or the public resolvers.
func Nameservers(ctx context.Context, zone string) []string {
	lookupCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	records, err := net.DefaultResolver.LookupNS(lookupCtx, zone)
	if err != nil || len(records) == 0 {
		return Resolvers
	}
	servers := []string{}
	for _, record := range records {
		servers = append(servers, net.JoinHostPort(strings.TrimSuffix(record.Host, "."), "53"))
	}
	return servers
}

// Lookup reads TXT values for name from one resolver.
type Lookup func(ctx context.Context, server, name string) ([]string, error)

func lookupTXT(ctx context.Context, server, name string) ([]string, error) {
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, server)
	}}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return resolver.LookupTXT(lookupCtx, name)
}

// Wait polls servers until each that answers has every value for its name,
// or the time runs out. A server that cannot be reached is skipped, as long
// as at least one answers.
func Wait(ctx context.Context, servers []string, want map[string][]string, timeout, interval time.Duration, lookup Lookup) error {
	if lookup == nil {
		lookup = lookupTXT
	}
	deadline := time.Now().Add(timeout)
	for {
		pending := ""
		answered := false
		for name, values := range want {
			for _, server := range servers {
				got, err := lookup(ctx, server, name)
				var dnsErr *net.DNSError
				if err != nil && !(errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
					continue
				}
				answered = true
				for _, value := range values {
					if !contains(got, value) {
						pending = name
					}
				}
			}
		}
		if pending == "" && answered {
			return nil
		}
		if time.Now().After(deadline) {
			if !answered {
				return errors.New("无法连接 DNS 服务器检查解析记录")
			}
			return fmt.Errorf("TXT 记录 %s 在 %d 秒内没有在权威 DNS 生效", pending, int(timeout.Seconds()))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
