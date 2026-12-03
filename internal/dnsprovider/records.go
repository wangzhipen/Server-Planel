package dnsprovider

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// DNSRecord is one record of a zone. Name is relative to the zone ("@" for
// the zone itself), as the domestic providers show it.
type DNSRecord struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	TTL      int    `json:"ttl"`
	Priority int    `json:"priority,omitempty"`
	Proxied  bool   `json:"proxied,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// RecordTypes the panel edits.
var RecordTypes = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "TXT": true, "MX": true, "NS": true, "SRV": true, "CAA": true}

var recordName = regexp.MustCompile(`^(@|\*|(\*\.)?[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,62}))*)$`)

// CheckRecord refuses a record the providers would refuse less clearly.
func CheckRecord(record DNSRecord) error {
	record.Type = strings.ToUpper(strings.TrimSpace(record.Type))
	switch {
	case !RecordTypes[record.Type]:
		return invalid("不支持的记录类型")
	case !recordName.MatchString(record.Name) || len(record.Name) > 200:
		return invalid("主机记录不正确（@ 表示域名本身）")
	case strings.TrimSpace(record.Value) == "" || len(record.Value) > 2000 || strings.ContainsAny(record.Value, "\r\n"):
		return invalid("记录值不能为空")
	case record.TTL != 0 && (record.TTL < 1 || record.TTL > 86400):
		return invalid("TTL 需在 1–86400 秒之间")
	}
	switch record.Type {
	case "A":
		if ip := net.ParseIP(record.Value); ip == nil || ip.To4() == nil {
			return invalid("A 记录的值需要是 IPv4 地址")
		}
	case "AAAA":
		if ip := net.ParseIP(record.Value); ip == nil || ip.To4() != nil {
			return invalid("AAAA 记录的值需要是 IPv6 地址")
		}
	case "MX":
		if record.Priority < 0 || record.Priority > 65535 {
			return invalid("MX 优先级需在 0–65535 之间")
		}
	}
	return nil
}

func fqdnOf(name, zone string) string {
	if name == "@" || name == "" {
		return zone
	}
	return name + "." + zone
}

func relative(fqdn, zone string) string {
	fqdn = strings.TrimSuffix(strings.ToLower(fqdn), ".")
	zone = strings.ToLower(zone)
	if fqdn == zone {
		return "@"
	}
	return strings.TrimSuffix(fqdn, "."+zone)
}

func ttlOr(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return value
}

// Records lists the records of zone (a name from Zones).
func (c *Client) Records(ctx context.Context, zone string) ([]DNSRecord, error) {
	if err := c.Credentials.Check(); err != nil {
		return nil, err
	}
	records := []DNSRecord{}
	switch c.Credentials.Kind {
	case Aliyun:
		for page := 1; page <= 20; page++ {
			var out struct {
				TotalCount    int `json:"TotalCount"`
				DomainRecords struct {
					Record []struct {
						RecordID string `json:"RecordId"`
						RR       string `json:"RR"`
						Type     string `json:"Type"`
						Value    string `json:"Value"`
						TTL      int    `json:"TTL"`
						Priority int    `json:"Priority"`
						Status   string `json:"Status"`
					} `json:"Record"`
				} `json:"DomainRecords"`
			}
			if err := c.aliyun(ctx, "DescribeDomainRecords", map[string]string{"DomainName": zone, "PageNumber": strconv.Itoa(page), "PageSize": "500"}, &out); err != nil {
				return nil, err
			}
			for _, item := range out.DomainRecords.Record {
				records = append(records, DNSRecord{ID: item.RecordID, Name: item.RR, Type: item.Type, Value: item.Value, TTL: item.TTL, Priority: item.Priority, Enabled: item.Status != "DISABLE"})
			}
			if len(out.DomainRecords.Record) < 500 || len(records) >= out.TotalCount {
				break
			}
		}
	case Tencent:
		var out struct {
			RecordList []struct {
				RecordID int64  `json:"RecordId"`
				Name     string `json:"Name"`
				Type     string `json:"Type"`
				Value    string `json:"Value"`
				TTL      int    `json:"TTL"`
				MX       int    `json:"MX"`
				Status   string `json:"Status"`
			} `json:"RecordList"`
		}
		if err := c.tencent(ctx, "DescribeRecordList", map[string]any{"Domain": zone, "Limit": 3000}, &out); err != nil {
			return nil, err
		}
		for _, item := range out.RecordList {
			records = append(records, DNSRecord{ID: strconv.FormatInt(item.RecordID, 10), Name: item.Name, Type: item.Type, Value: strings.TrimSuffix(item.Value, "."), TTL: item.TTL, Priority: item.MX, Enabled: item.Status != "DISABLE"})
		}
	default:
		id, err := c.cloudZoneID(ctx, zone)
		if err != nil {
			return nil, err
		}
		for page := 1; page <= 20; page++ {
			var out []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Type     string `json:"type"`
				Content  string `json:"content"`
				TTL      int    `json:"ttl"`
				Priority int    `json:"priority"`
				Proxied  bool   `json:"proxied"`
			}
			if err := c.cloud(ctx, http.MethodGet, "/zones/"+id+"/dns_records?per_page=500&page="+strconv.Itoa(page), nil, &out); err != nil {
				return nil, err
			}
			for _, item := range out {
				records = append(records, DNSRecord{ID: item.ID, Name: relative(item.Name, zone), Type: item.Type, Value: item.Content, TTL: item.TTL, Priority: item.Priority, Proxied: item.Proxied, Enabled: true})
			}
			if len(out) < 500 {
				break
			}
		}
	}
	return records, nil
}

func (c *Client) cloudZoneID(ctx context.Context, zone string) (string, error) {
	zones, err := c.cloudZones(ctx)
	if err != nil {
		return "", err
	}
	for _, item := range zones {
		if strings.EqualFold(item.name, zone) {
			return item.id, nil
		}
	}
	return "", invalid("这个 Cloudflare 账号下没有 %s", zone)
}

// SaveRecord creates record in zone, or changes it when it has an ID, and
// returns its ID.
func (c *Client) SaveRecord(ctx context.Context, zone string, record DNSRecord) (string, error) {
	if err := c.Credentials.Check(); err != nil {
		return "", err
	}
	record.Type = strings.ToUpper(strings.TrimSpace(record.Type))
	if err := CheckRecord(record); err != nil {
		return "", err
	}
	switch c.Credentials.Kind {
	case Aliyun:
		params := map[string]string{"RR": record.Name, "Type": record.Type, "Value": record.Value, "TTL": strconv.Itoa(ttlOr(record.TTL, 600))}
		if record.Type == "MX" {
			params["Priority"] = strconv.Itoa(ttlOr(record.Priority, 10))
		}
		var out struct {
			RecordID string `json:"RecordId"`
		}
		if record.ID == "" {
			params["DomainName"] = zone
			err := c.aliyun(ctx, "AddDomainRecord", params, &out)
			return out.RecordID, err
		}
		params["RecordId"] = record.ID
		err := c.aliyun(ctx, "UpdateDomainRecord", params, &out)
		// Aliyun refuses an update that changes nothing.
		if err != nil && strings.Contains(err.Error(), "DomainRecordDuplicate") {
			err = nil
		}
		return record.ID, err
	case Tencent:
		params := map[string]any{"Domain": zone, "SubDomain": record.Name, "RecordType": record.Type, "RecordLine": "默认", "Value": record.Value, "TTL": ttlOr(record.TTL, 600)}
		if record.Type == "MX" {
			params["MX"] = ttlOr(record.Priority, 10)
		}
		if record.ID == "" {
			var out struct {
				RecordID int64 `json:"RecordId"`
			}
			err := c.tencent(ctx, "CreateRecord", params, &out)
			return strconv.FormatInt(out.RecordID, 10), err
		}
		id, _ := strconv.ParseInt(record.ID, 10, 64)
		params["RecordId"] = id
		return record.ID, c.tencent(ctx, "ModifyRecord", params, nil)
	default:
		zoneID, err := c.cloudZoneID(ctx, zone)
		if err != nil {
			return "", err
		}
		body := map[string]any{"type": record.Type, "name": fqdnOf(record.Name, zone), "content": record.Value, "ttl": ttlOr(record.TTL, 1)}
		if record.Type == "MX" {
			body["priority"] = record.Priority
		}
		if record.Type == "A" || record.Type == "AAAA" || record.Type == "CNAME" {
			body["proxied"] = record.Proxied
		}
		var out struct {
			ID string `json:"id"`
		}
		if record.ID == "" {
			err = c.cloud(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", body, &out)
			return out.ID, err
		}
		err = c.cloud(ctx, http.MethodPut, "/zones/"+zoneID+"/dns_records/"+url.PathEscape(record.ID), body, &out)
		return record.ID, err
	}
}

// DeleteRecord removes one record of zone.
func (c *Client) DeleteRecord(ctx context.Context, zone, id string) error {
	if err := c.Credentials.Check(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return invalid("记录不存在")
	}
	switch c.Credentials.Kind {
	case Aliyun:
		return c.aliyun(ctx, "DeleteDomainRecord", map[string]string{"RecordId": id}, nil)
	case Tencent:
		number, _ := strconv.ParseInt(id, 10, 64)
		return c.tencent(ctx, "DeleteRecord", map[string]any{"Domain": zone, "RecordId": number}, nil)
	default:
		zoneID, err := c.cloudZoneID(ctx, zone)
		if err != nil {
			return err
		}
		return c.cloud(ctx, http.MethodDelete, "/zones/"+zoneID+"/dns_records/"+url.PathEscape(id), nil, nil)
	}
}
