package dnsprovider

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestZoneFor(t *testing.T) {
	zones := []string{"example.com", "dev.example.com", "other.cn"}
	cases := map[string][2]string{
		"_acme-challenge.example.com":         {"example.com", "_acme-challenge"},
		"_acme-challenge.www.dev.example.com": {"dev.example.com", "_acme-challenge.www"},
		"_acme-challenge.EXAMPLE.com.":        {"example.com", "_acme-challenge"},
	}
	for fqdn, want := range cases {
		zone, sub, ok := zoneFor(fqdn, zones)
		if !ok || zone != want[0] || sub != want[1] {
			t.Fatalf("%s = %s %s %v", fqdn, zone, sub, ok)
		}
	}
	if _, _, ok := zoneFor("_acme-challenge.notexample.com", zones); ok {
		t.Fatal("suffix without a dot matched")
	}
}

func TestCheck(t *testing.T) {
	if (Credentials{Kind: Aliyun, ID: "a"}).Check() == nil || (Credentials{Kind: Cloudflare}).Check() == nil || (Credentials{Kind: "x", Token: "t"}).Check() == nil {
		t.Fatal("incomplete credentials accepted")
	}
	if (Credentials{Kind: Tencent, ID: "a", Secret: "b"}).Check() != nil {
		t.Fatal("complete credentials rejected")
	}
}

func TestAliyunFlow(t *testing.T) {
	var actions []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		actions = append(actions, query)
		if query.Get("Signature") == "" || query.Get("AccessKeyId") != "id1" || query.Get("SignatureMethod") != "HMAC-SHA1" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"Code":"IncompleteSignature","Message":"bad"}`)
			return
		}
		switch query.Get("Action") {
		case "DescribeDomains":
			_, _ = io.WriteString(w, `{"TotalCount":2,"Domains":{"Domain":[{"DomainName":"example.com"},{"DomainName":"b.cn"}]}}`)
		case "AddDomainRecord":
			_, _ = io.WriteString(w, `{"RecordId":"9001"}`)
		case "DeleteDomainRecord":
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Aliyun, ID: "id1", Secret: "s1"})
	client.AliyunURL = server.URL + "/"
	record, err := client.AddTXT(context.Background(), "_acme-challenge.www.example.com", "token-value")
	if err != nil || record.ID != "9001" || record.Zone != "example.com" {
		t.Fatalf("record = %+v %v", record, err)
	}
	add := actions[1]
	if add.Get("DomainName") != "example.com" || add.Get("RR") != "_acme-challenge.www" || add.Get("Type") != "TXT" || add.Get("Value") != "token-value" {
		t.Fatalf("add = %v", add)
	}
	if err := client.Remove(context.Background(), record); err != nil || actions[2].Get("RecordId") != "9001" {
		t.Fatalf("remove: %v %v", err, actions[2])
	}
	if _, err := client.AddTXT(context.Background(), "_acme-challenge.nothere.org", "x"); err == nil {
		t.Fatal("unknown zone accepted")
	}
	bad := New(Credentials{Kind: Aliyun, ID: "other", Secret: "s"})
	bad.AliyunURL = server.URL + "/"
	if _, err := bad.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "IncompleteSignature") {
		t.Fatalf("error = %v", err)
	}
}

func TestAliyunSignIsStable(t *testing.T) {
	params := map[string]string{"Action": "A", "Value": "a b*~"}
	one, two := aliyunSign("k", params), aliyunSign("k", params)
	if one != two || !strings.Contains(one, "Value=a%20b%2A~") || !strings.HasPrefix(one, "Action=A&Value=") {
		t.Fatalf("signed = %s", one)
	}
	if aliyunSign("other", params) == one {
		t.Fatal("secret ignored")
	}
}

func TestTencentFlow(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "TC3-HMAC-SHA256 Credential=sid/") || r.Header.Get("X-TC-Version") != "2021-03-23" {
			_, _ = io.WriteString(w, `{"Response":{"Error":{"Code":"AuthFailure","Message":"bad"}}}`)
			return
		}
		switch r.Header.Get("X-TC-Action") {
		case "DescribeDomainList":
			_, _ = io.WriteString(w, `{"Response":{"DomainList":[{"Name":"example.com"}]}}`)
		case "CreateRecord":
			_, _ = io.WriteString(w, `{"Response":{"RecordId":1234}}`)
		case "DeleteRecord":
			_, _ = io.WriteString(w, `{"Response":{}}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Tencent, ID: "sid", Secret: "skey"})
	client.TencentURL = server.URL + "/"
	record, err := client.AddTXT(context.Background(), "_acme-challenge.example.com", "v")
	if err != nil || record.ID != "1234" || bodies[1]["SubDomain"] != "_acme-challenge" || bodies[1]["RecordLine"] != "默认" {
		t.Fatalf("record = %+v %v %v", record, err, bodies)
	}
	if err := client.Remove(context.Background(), record); err != nil || bodies[2]["RecordId"] != float64(1234) {
		t.Fatalf("remove: %v %v", err, bodies[2])
	}
	bad := New(Credentials{Kind: Tencent, ID: "x", Secret: "y"})
	bad.TencentURL = server.URL + "/"
	if _, err := bad.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "AuthFailure") {
		t.Fatalf("error = %v", err)
	}
	header := tencentAuthorization("id", "secret", "dnspod.tencentcloudapi.com", []byte(`{}`), time.Unix(1700000000, 0))
	if !strings.Contains(header, "Credential=id/2023-11-14/dnspod/tc3_request") || !strings.Contains(header, "SignedHeaders=content-type;host") {
		t.Fatalf("header = %s", header)
	}
}

func TestCloudflareFlow(t *testing.T) {
	var created map[string]any
	deleted := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"Invalid API Token"}]}`)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"z1","name":"example.com"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/dns_records":
			_ = json.NewDecoder(r.Body).Decode(&created)
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r1"}}`)
		case r.Method == http.MethodDelete:
			deleted = r.URL.Path
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r1"}}`)
		}
	}))
	defer server.Close()
	client := New(Credentials{Kind: Cloudflare, Token: "tok"})
	client.CloudURL = server.URL
	record, err := client.AddTXT(context.Background(), "_acme-challenge.example.com", "v")
	if err != nil || record.Zone != "z1" || record.ID != "r1" || created["type"] != "TXT" || created["name"] != "_acme-challenge.example.com" {
		t.Fatalf("record = %+v %v %v", record, err, created)
	}
	if err := client.Remove(context.Background(), record); err != nil || deleted != "/zones/z1/dns_records/r1" {
		t.Fatalf("remove: %v %s", err, deleted)
	}
	bad := New(Credentials{Kind: Cloudflare, Token: "nope"})
	bad.CloudURL = server.URL
	if _, err := bad.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "Invalid API Token") {
		t.Fatalf("error = %v", err)
	}
}

func TestWait(t *testing.T) {
	calls := 0
	lookup := func(_ context.Context, server, name string) ([]string, error) {
		calls++
		if server == "down:53" {
			return nil, &net.OpError{Op: "dial"}
		}
		if calls < 4 {
			return nil, &net.DNSError{IsNotFound: true}
		}
		return []string{"a", "b"}, nil
	}
	servers := []string{"ns1:53", "down:53"}
	if err := Wait(context.Background(), servers, map[string][]string{"_acme-challenge.x.com": {"a", "b"}}, time.Second, time.Millisecond, lookup); err != nil {
		t.Fatal(err)
	}
	never := func(context.Context, string, string) ([]string, error) { return []string{"old"}, nil }
	if err := Wait(context.Background(), servers, map[string][]string{"n": {"a"}}, 20*time.Millisecond, 5*time.Millisecond, never); err == nil {
		t.Fatal("stale answer accepted")
	}
	unreachable := func(context.Context, string, string) ([]string, error) { return nil, &net.OpError{Op: "dial"} }
	if err := Wait(context.Background(), servers, map[string][]string{"n": {"a"}}, 20*time.Millisecond, 5*time.Millisecond, unreachable); err == nil || !strings.Contains(err.Error(), "无法连接") {
		t.Fatalf("unreachable = %v", err)
	}
}
