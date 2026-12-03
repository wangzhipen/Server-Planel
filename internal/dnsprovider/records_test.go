package dnsprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckRecord(t *testing.T) {
	for _, bad := range []DNSRecord{
		{Name: "www", Type: "PTR", Value: "x"},
		{Name: "bad name", Type: "A", Value: "1.2.3.4"},
		{Name: "www", Type: "A", Value: "::1"},
		{Name: "www", Type: "AAAA", Value: "1.2.3.4"},
		{Name: "www", Type: "TXT", Value: ""},
		{Name: "www", Type: "TXT", Value: "a\nb"},
		{Name: "www", Type: "A", Value: "1.2.3.4", TTL: 100000},
	} {
		if err := CheckRecord(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	for _, good := range []DNSRecord{{Name: "@", Type: "A", Value: "1.2.3.4"}, {Name: "*.dev", Type: "cname", Value: "x.example.com"}, {Name: "_dmarc", Type: "TXT", Value: "v=DMARC1; p=none"}} {
		if err := CheckRecord(good); err != nil {
			t.Fatal(good, err)
		}
	}
}

func TestAliyunRecords(t *testing.T) {
	actions := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		actions = append(actions, query.Get("Action"))
		switch query.Get("Action") {
		case "DescribeDomainRecords":
			_, _ = io.WriteString(w, `{"TotalCount":1,"DomainRecords":{"Record":[{"RecordId":"9","RR":"www","Type":"A","Value":"1.2.3.4","TTL":600,"Status":"ENABLE"}]}}`)
		case "AddDomainRecord":
			if query.Get("DomainName") != "example.com" || query.Get("RR") != "@" || query.Get("Priority") != "5" {
				w.WriteHeader(400)
			}
			_, _ = io.WriteString(w, `{"RecordId":"10"}`)
		case "UpdateDomainRecord":
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"Code":"DomainRecordDuplicate","Message":"same"}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Aliyun, ID: "id", Secret: "secret"})
	client.AliyunURL = server.URL + "/"
	records, err := client.Records(context.Background(), "example.com")
	if err != nil || len(records) != 1 || records[0].Name != "www" || !records[0].Enabled {
		t.Fatal(records, err)
	}
	if id, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{Name: "@", Type: "MX", Value: "mx.example.com", Priority: 5}); err != nil || id != "10" {
		t.Fatal(id, err)
	}
	if _, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{ID: "9", Name: "www", Type: "A", Value: "1.2.3.4"}); err != nil {
		t.Fatal("an unchanged update is not an error", err)
	}
	if err := client.DeleteRecord(context.Background(), "example.com", "9"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(actions, ",") != "DescribeDomainRecords,AddDomainRecord,UpdateDomainRecord,DeleteDomainRecord" {
		t.Fatal(actions)
	}
}

func TestTencentRecords(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.Header.Get("X-TC-Action") {
		case "DescribeRecordList":
			if body["Domain"] == "empty.com" {
				_, _ = io.WriteString(w, `{"Response":{"Error":{"Code":"ResourceNotFound.NoDataOfRecord","Message":"none"}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"Response":{"RecordList":[{"RecordId":7,"Name":"@","Type":"CNAME","Value":"x.example.net.","TTL":600,"Status":"DISABLE"}]}}`)
		case "ModifyRecord":
			if body["RecordId"] != float64(7) || body["RecordLine"] != "默认" {
				_, _ = io.WriteString(w, `{"Response":{"Error":{"Code":"InvalidParameter","Message":"bad"}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"Response":{}}`)
		default:
			_, _ = io.WriteString(w, `{"Response":{"RecordId":8}}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Tencent, ID: "id", Secret: "secret"})
	client.TencentURL = server.URL + "/"
	records, err := client.Records(context.Background(), "example.com")
	if err != nil || len(records) != 1 || records[0].Value != "x.example.net" || records[0].Enabled {
		t.Fatal(records, err)
	}
	if records, err := client.Records(context.Background(), "empty.com"); err != nil || len(records) != 0 {
		t.Fatal(records, err)
	}
	if _, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{ID: "7", Name: "@", Type: "CNAME", Value: "y.example.net"}); err != nil {
		t.Fatal(err)
	}
	if id, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{Name: "a", Type: "A", Value: "1.2.3.4"}); err != nil || id != "8" {
		t.Fatal(id, err)
	}
}

func TestCloudflareRecords(t *testing.T) {
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/zones":
			_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"z1","name":"example.com"}]}`)
		case r.Method == http.MethodDelete:
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r3"}}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"r1","name":"example.com","type":"A","content":"1.2.3.4","ttl":1,"proxied":true},{"id":"r2","name":"www.example.com","type":"CNAME","content":"example.com","ttl":1}]}`)
		default:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "home.example.com" {
				_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"bad name"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r3"}}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Cloudflare, Token: "token"})
	client.CloudURL = server.URL
	records, err := client.Records(context.Background(), "example.com")
	if err != nil || len(records) != 2 || records[0].Name != "@" || !records[0].Proxied || records[1].Name != "www" {
		t.Fatal(records, err)
	}
	if id, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{Name: "home", Type: "A", Value: "1.2.3.4"}); err != nil || id != "r3" {
		t.Fatal(id, err)
	}
	if _, err := client.SaveRecord(context.Background(), "example.com", DNSRecord{ID: "r3", Name: "home", Type: "A", Value: "1.2.3.5"}); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteRecord(context.Background(), "example.com", "r3"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(seen, ","), "PUT /zones/z1/dns_records/r3") || !strings.Contains(strings.Join(seen, ","), "DELETE /zones/z1/dns_records/r3") {
		t.Fatal(seen)
	}
}
