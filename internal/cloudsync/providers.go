package cloudsync

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ClientOptions allows unit tests to inject a mock HTTP client or endpoint.
type ClientOptions struct {
	HTTPClient       *http.Client
	EndpointOverride string
	Now              func() time.Time
}

func (o ClientOptions) httpClient() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (o ClientOptions) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// normalizeExpiryDate converts RFC3339 / ISO8601 cloud expiry strings to YYYY-MM-DD.
func normalizeExpiryDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 10 {
		prefix := raw[:10]
		if _, err := time.Parse("2006-01-02", prefix); err == nil {
			return prefix
		}
	}
	return ""
}

// syncAliyunECS performs a read-only Aliyun ECS DescribeInstances query (POP API v1).
func syncAliyunECS(ctx context.Context, accessKeyID, accessSecret, region string, opts ClientOptions) ([]CloudInstance, error) {
	endpoint := opts.EndpointOverride
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://ecs.%s.aliyuncs.com/", url.PathEscape(region))
	}
	params := map[string]string{
		"Action":           "DescribeInstances",
		"Format":           "JSON",
		"Version":          "2014-05-26",
		"AccessKeyId":      accessKeyID,
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        opts.now().Format("2006-01-02T15:04:05Z"),
		"SignatureVersion": "1.0",
		"SignatureNonce":   uuid.NewString(),
		"RegionId":         region,
		"PageSize":         "100",
	}
	canonical := canonicalAliyunQuery(params)
	stringToSign := "GET&" + aliyunPercentEncode("/") + "&" + aliyunPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(accessSecret+"&"))
	_, _ = mac.Write([]byte(stringToSign))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	fullURL := strings.TrimRight(endpoint, "/") + "/?" + canonical + "&Signature=" + aliyunPercentEncode(sig)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := opts.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("aliyun ecs http %d", resp.StatusCode)
	}
	var payload struct {
		Instances struct {
			Instance []struct {
				InstanceID      string `json:"InstanceId"`
				InstanceName    string `json:"InstanceName"`
				RegionID        string `json:"RegionId"`
				Status          string `json:"Status"`
				CPU             int    `json:"Cpu"`
				Memory          int    `json:"Memory"`
				ExpiredTime     string `json:"ExpiredTime"`
				PublicIPAddress struct {
					IPAddress []string `json:"IpAddress"`
				} `json:"PublicIpAddress"`
				EipAddress struct {
					IPAddress string `json:"IpAddress"`
				} `json:"EipAddress"`
				VpcAttributes struct {
					PrivateIPAddress struct {
						IPAddress []string `json:"IpAddress"`
					} `json:"PrivateIpAddress"`
				} `json:"VpcAttributes"`
			} `json:"Instance"`
		} `json:"Instances"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode aliyun ecs response: %w", err)
	}
	out := make([]CloudInstance, 0, len(payload.Instances.Instance))
	for _, inst := range payload.Instances.Instance {
		pub := ""
		if len(inst.PublicIPAddress.IPAddress) > 0 {
			pub = inst.PublicIPAddress.IPAddress[0]
		} else if inst.EipAddress.IPAddress != "" {
			pub = inst.EipAddress.IPAddress
		}
		priv := ""
		if len(inst.VpcAttributes.PrivateIPAddress.IPAddress) > 0 {
			priv = inst.VpcAttributes.PrivateIPAddress.IPAddress[0]
		}
		spec := ""
		if inst.CPU > 0 {
			memGB := inst.Memory / 1024
			if memGB > 0 {
				spec = fmt.Sprintf("%dvCPU / %dGB", inst.CPU, memGB)
			} else {
				spec = fmt.Sprintf("%dvCPU", inst.CPU)
			}
		}
		out = append(out, CloudInstance{
			InstanceID: inst.InstanceID,
			Name:       inst.InstanceName,
			Provider:   ProviderAliyun,
			Region:     inst.RegionID,
			PublicIP:   pub,
			PrivateIP:  priv,
			Spec:       spec,
			Status:     strings.ToLower(inst.Status),
			ExpiresOn:  normalizeExpiryDate(inst.ExpiredTime),
		})
	}
	return out, nil
}

func canonicalAliyunQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

func aliyunPercentEncode(s string) string {
	encoded := url.QueryEscape(s)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

// syncTencentCVM performs a read-only Tencent Cloud CVM DescribeInstances query (TC3-HMAC-SHA256).
func syncTencentCVM(ctx context.Context, secretID, secretKey, region string, opts ClientOptions) ([]CloudInstance, error) {
	endpoint := opts.EndpointOverride
	host := "cvm.tencentcloudapi.com"
	if endpoint == "" {
		endpoint = "https://" + host + "/"
	} else if parsed, err := url.Parse(endpoint); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	payloadBytes := []byte(`{"Limit":100}`)
	now := opts.now()
	timestamp := strconv.FormatInt(now.Unix(), 10)
	date := now.Format("2006-01-02")
	service := "cvm"

	hashedPayload := sha256Hex(payloadBytes)
	canonicalHeaders := fmt.Sprintf("content-type:application/json; charset=utf-8\nhost:%s\nx-tc-action:describeinstances\n", host)
	signedHeaders := "content-type;host;x-tc-action"
	canonicalRequest := strings.Join([]string{
		"POST", "/", "", canonicalHeaders, signedHeaders, hashedPayload,
	}, "\n")
	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	stringToSign := strings.Join([]string{
		"TC3-HMAC-SHA256", timestamp, credentialScope, sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	secretDate := hmacSHA256([]byte("TC3"+secretKey), date)
	secretService := hmacSHA256(secretDate, service)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))
	authHeader := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		secretID, credentialScope, signedHeaders, signature)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Host", host)
	req.Header.Set("X-TC-Action", "DescribeInstances")
	req.Header.Set("X-TC-Version", "2017-03-12")
	req.Header.Set("X-TC-Timestamp", timestamp)
	req.Header.Set("X-TC-Region", region)
	req.Header.Set("Authorization", authHeader)

	resp, err := opts.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("tencent cvm http %d", resp.StatusCode)
	}
	var parsed struct {
		Response struct {
			Error *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
			InstanceSet []struct {
				InstanceID         string   `json:"InstanceId"`
				InstanceName       string   `json:"InstanceName"`
				CPU                int      `json:"CPU"`
				Memory             int      `json:"Memory"`
				InstanceState      string   `json:"InstanceState"`
				ExpiredTime        string   `json:"ExpiredTime"`
				PublicIPAddresses  []string `json:"PublicIpAddresses"`
				PrivateIPAddresses []string `json:"PrivateIpAddresses"`
				Placement          struct {
					Zone string `json:"Zone"`
				} `json:"Placement"`
			} `json:"InstanceSet"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode tencent cvm response: %w", err)
	}
	if parsed.Response.Error != nil {
		return nil, fmt.Errorf("tencent cvm error: %s", parsed.Response.Error.Code)
	}
	out := make([]CloudInstance, 0, len(parsed.Response.InstanceSet))
	for _, inst := range parsed.Response.InstanceSet {
		pub := ""
		if len(inst.PublicIPAddresses) > 0 {
			pub = inst.PublicIPAddresses[0]
		}
		priv := ""
		if len(inst.PrivateIPAddresses) > 0 {
			priv = inst.PrivateIPAddresses[0]
		}
		spec := ""
		if inst.CPU > 0 {
			spec = fmt.Sprintf("%dvCPU / %dGB", inst.CPU, inst.Memory)
		}
		out = append(out, CloudInstance{
			InstanceID: inst.InstanceID,
			Name:       inst.InstanceName,
			Provider:   ProviderTencent,
			Region:     region,
			PublicIP:   pub,
			PrivateIP:  priv,
			Spec:       spec,
			Status:     strings.ToLower(inst.InstanceState),
			ExpiresOn:  normalizeExpiryDate(inst.ExpiredTime),
		})
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(msg))
	return mac.Sum(nil)
}

// syncCloudflareDNS fetches zones and DNS records using a read-only Cloudflare API Token.
func syncCloudflareDNS(ctx context.Context, apiToken string, opts ClientOptions) ([]DNSRecord, error) {
	base := strings.TrimRight(opts.EndpointOverride, "/")
	if base == "" {
		base = "https://api.cloudflare.com"
	}
	doGet := func(path string, target any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("Accept", "application/json")
		resp, err := opts.httpClient().Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return err
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("cloudflare api http %d", resp.StatusCode)
		}
		return json.Unmarshal(body, target)
	}

	var zonesResp struct {
		Success bool `json:"success"`
		Result  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := doGet("/client/v4/zones?per_page=20", &zonesResp); err != nil {
		return nil, err
	}
	if !zonesResp.Success {
		return nil, fmt.Errorf("cloudflare zones request failed")
	}

	records := make([]DNSRecord, 0, 32)
	for _, zone := range zonesResp.Result {
		var recResp struct {
			Success bool `json:"success"`
			Result  []struct {
				Name    string `json:"name"`
				Type    string `json:"type"`
				Content string `json:"content"`
				TTL     int    `json:"ttl"`
				Proxied bool   `json:"proxied"`
			} `json:"result"`
		}
		if err := doGet("/client/v4/zones/"+url.PathEscape(zone.ID)+"/dns_records?per_page=100", &recResp); err != nil {
			return records, err
		}
		for _, r := range recResp.Result {
			records = append(records, DNSRecord{
				Zone:    zone.Name,
				Name:    r.Name,
				Type:    r.Type,
				Content: r.Content,
				TTL:     r.TTL,
				Proxied: r.Proxied,
			})
		}
	}
	return records, nil
}
