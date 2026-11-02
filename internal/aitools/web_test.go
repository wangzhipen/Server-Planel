package aitools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestWebAddressGuard(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "172.16.5.5", "192.168.1.1", "169.254.169.254", "100.100.100.200", "0.0.0.0", "::1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "224.0.0.1", "198.18.0.1"} {
		if webAddressAllowed(net.ParseIP(address)) {
			t.Errorf("%s was allowed", address)
		}
	}
	for _, address := range []string{"1.1.1.1", "111.229.222.68", "2606:4700::1111"} {
		if !webAddressAllowed(net.ParseIP(address)) {
			t.Errorf("%s was refused", address)
		}
	}
}

func TestWebFetchRefusesInternalAddresses(t *testing.T) {
	var reached bool
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer internal.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, internal.URL, http.StatusFound)
	}))
	defer redirect.Close()
	deps := &Deps{WebGuard: func(net.IP) bool { return false }}
	for _, address := range []string{internal.URL, redirect.URL} {
		_, err := deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": address}})
		if !errors.Is(err, errWebPrivate) {
			t.Errorf("%s: %v", address, err)
		}
	}
	if reached {
		t.Fatal("the internal server was reached")
	}
	// A page redirecting inward is the classic way past a check made before the
	// request. Here only the first connection counts as public.
	connections := 0
	inward := &Deps{WebGuard: func(net.IP) bool {
		connections++
		return connections == 1
	}}
	if _, err := inward.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": redirect.URL}}); !errors.Is(err, errWebPrivate) || reached {
		t.Fatalf("redirect inward: %v, reached %v", err, reached)
	}
	for _, address := range []string{"file:///etc/passwd", "ftp://example.com/x", "http://user:pass@example.com/"} {
		if _, err := deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": address}}); err == nil {
			t.Errorf("%s passed", address)
		}
	}
	if _, err := deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": "https://example.com/" + strings.Repeat("x", webURLLimit)}}); err == nil {
		t.Error("an address long enough to carry data out passed")
	}
}

func TestWebFetchReadsPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/gbk":
			writer.Header().Set("Content-Type", "text/html; charset=gbk")
			_, _ = writer.Write([]byte{'<', 'p', '>', 0xd6, 0xd0, 0xce, 0xc4, '<', '/', 'p', '>'}) // 中文
		case "/json":
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"a":1}`))
		case "/bin":
			writer.Header().Set("Content-Type", "application/zip")
			_, _ = writer.Write([]byte("PK"))
		default:
			writer.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = writer.Write([]byte(`<html><head><title> 标题 </title><style>x{}</style></head><body><nav>菜单</nav><h1>大标题</h1><script>alert(1)</script><p>第一段<a href="/next#frag">下一页</a></p><table><tr><td>a</td><td>b</td></tr></table></body></html>`))
		}
	}))
	defer server.Close()
	deps := &Deps{WebGuard: func(net.IP) bool { return true }}
	got, err := deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": server.URL, "links": true}})
	if err != nil {
		t.Fatal(err)
	}
	page := got.(map[string]any)
	text := page["text"].(string)
	if page["title"] != "标题" || !strings.Contains(text, "大标题") || !strings.Contains(text, "第一段") || strings.Contains(text, "alert") || strings.Contains(text, "菜单") || !strings.Contains(text, "a | b") {
		t.Fatalf("%q %+v", text, page)
	}
	links := page["links"].([]map[string]string)
	if len(links) != 1 || links[0]["url"] != server.URL+"/next" {
		t.Fatalf("%+v", links)
	}
	got, err = deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": server.URL + "/gbk"}})
	if err != nil || !strings.Contains(got.(map[string]any)["text"].(string), "中文") {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": server.URL + "/json"}})
	if err != nil || got.(map[string]any)["text"] != `{"a":1}` {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = deps.webFetch(context.Background(), ai.LocalCall{Arguments: map[string]any{"url": server.URL + "/bin"}}); err == nil {
		t.Fatal("a binary file was returned as text")
	}
}

func TestSearchResultParsers(t *testing.T) {
	target := "https://example.com/page"
	bing := `<ol><li class="b_algo"><h2><a href="https://www.bing.com/ck/a?!&&p=1&u=a1` + base64.RawURLEncoding.EncodeToString([]byte(target)) + `&ntb=1">示例 <strong>标题</strong></a></h2><div class="b_caption"><p class="b_lineclamp2">一段摘要</p></div></li><li class="b_algo"><h2><a href="https://b.example/">B</a></h2></li></ol>`
	results := parseBing([]byte(bing))
	if len(results) != 2 || results[0].URL != target || results[0].Title != "示例 标题" || results[0].Snippet != "一段摘要" || results[1].URL != "https://b.example/" {
		t.Fatalf("%+v", results)
	}
	duck := `<div class="result results_links"><h2><a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fd&rut=x">D 标题</a></h2><a class="result__snippet" href="x">D 摘要</a></div>`
	results = parseDuckDuckGo([]byte(duck))
	if len(results) != 1 || results[0].URL != "https://example.com/d" || results[0].Title != "D 标题" || results[0].Snippet != "D 摘要" {
		t.Fatalf("%+v", results)
	}
}

func TestProjectRootsAndArchive(t *testing.T) {
	for _, bad := range []string{"", "/", "/etc", "/etc/nginx", "/var/www", "/var/www/", "/var/www/../../etc", "relative/x", "/root/x"} {
		if safeProjectRoot(bad) {
			t.Errorf("%q passed", bad)
		}
	}
	for _, good := range []string{"/var/www/a.com", "/opt/server-panel/www/a", "/srv/app"} {
		if !safeProjectRoot(good) {
			t.Errorf("%q refused", good)
		}
	}
	data, err := projectArchive(ai.Project{Files: []ai.ProjectFile{{Path: "index.html", Content: "<h1>a</h1>"}, {Path: "页面/b.js", Content: "b"}}})
	if err != nil {
		t.Fatal(err)
	}
	zipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(zipped)
	seen := map[string]string{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(reader)
		seen[header.Name] = string(body)
	}
	if seen["index.html"] != "<h1>a</h1>" || seen["页面/b.js"] != "b" {
		t.Fatalf("%v", seen)
	}
	first := ai.Project{Files: []ai.ProjectFile{{Path: "a", Content: "1"}}}
	second := ai.Project{Files: []ai.ProjectFile{{Path: "a", Content: "2"}}}
	if projectVersion(first) == projectVersion(second) {
		t.Fatal("two versions look the same")
	}
}
