package gitforge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseRemote(t *testing.T) {
	cases := map[string]Repo{
		"https://github.com/acme/shop.git":    {GitHub, "acme", "shop"},
		"https://github.com/acme/shop":        {GitHub, "acme", "shop"},
		"git@github.com:acme/shop.git":        {GitHub, "acme", "shop"},
		"ssh://git@gitee.com/me/site.git":     {Gitee, "me", "site"},
		"https://token@gitee.com/me/site.git": {Gitee, "me", "site"},
	}
	for remote, want := range cases {
		got, err := ParseRemote(remote)
		if err != nil || got != want {
			t.Fatalf("%s: %+v %v", remote, got, err)
		}
	}
	for _, remote := range []string{"https://gitlab.com/a/b.git", "/srv/repo.git", "https://github.com/a", "git@github.com:a/b/c.git", "https://github.com/a/b;rm"} {
		if _, err := ParseRemote(remote); !errors.Is(err, ErrNotForge) {
			t.Fatalf("%s should be refused: %v", remote, err)
		}
	}
	if repo, number, ok := ParsePRURL("https://gitee.com/me/site/pulls/7"); !ok || repo.Platform != Gitee || number != 7 {
		t.Fatalf("gitee pr url: %+v %d %v", repo, number, ok)
	}
	if repo, number, ok := ParsePRURL("https://github.com/acme/shop/pull/42/files"); !ok || repo.Name != "shop" || number != 42 {
		t.Fatalf("github pr url: %+v %d %v", repo, number, ok)
	}
}

func TestGitHubCalls(t *testing.T) {
	var created map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /user":
			_, _ = w.Write([]byte(`{"login":"octo"}`))
		case "GET /repos/acme/shop":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case "POST /repos/acme/shop/pulls":
			_ = json.NewDecoder(r.Body).Decode(&created)
			_, _ = w.Write([]byte(`{"number":12,"title":"Add cart","state":"open","html_url":"https://github.com/acme/shop/pull/12","head":{"ref":"sp/cart"},"base":{"ref":"main"}}`))
		case "GET /repos/acme/shop/pulls/12/files":
			_, _ = w.Write([]byte(`[{"filename":"cart.go","status":"added","additions":10,"deletions":0,"patch":"@@ +1 @@"}]`))
		case "GET /repos/acme/shop/pulls/12/comments":
			_, _ = w.Write([]byte(`[{"user":{"login":"bob"},"body":"nit","path":"cart.go","line":3}]`))
		case "GET /repos/acme/shop/issues/12/comments":
			_, _ = w.Write([]byte(`[{"user":{"login":"amy"},"body":"looks good"}]`))
		case "POST /repos/acme/shop/issues/12/comments":
			_, _ = w.Write([]byte(`{"html_url":"https://github.com/acme/shop/pull/12#c1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := &Client{Platform: GitHub, Token: "ghp_secret", Base: server.URL}
	ctx := context.Background()
	repo := Repo{GitHub, "acme", "shop"}
	if login, err := client.User(ctx); err != nil || login != "octo" {
		t.Fatalf("user: %q %v", login, err)
	}
	if info, err := client.Repository(ctx, repo); err != nil || info.DefaultBranch != "main" {
		t.Fatalf("repo: %+v %v", info, err)
	}
	pr, err := client.CreatePR(ctx, repo, NewPR{Title: "Add cart", Head: "sp/cart", Base: "main", Draft: true})
	if err != nil || pr.Number != 12 || pr.Head != "sp/cart" || created["draft"] != true || created["base"] != "main" {
		t.Fatalf("create: %+v %v %v", pr, err, created)
	}
	files, err := client.Files(ctx, repo, 12)
	if err != nil || len(files) != 1 || files[0].Path != "cart.go" || files[0].Patch == "" {
		t.Fatalf("files: %+v %v", files, err)
	}
	comments, err := client.Comments(ctx, repo, 12)
	if err != nil || len(comments) != 2 || comments[0].Line != 3 {
		t.Fatalf("comments: %+v %v", comments, err)
	}
	if address, err := client.AddComment(ctx, repo, 12, "LGTM"); err != nil || !strings.HasSuffix(address, "#c1") {
		t.Fatalf("comment: %q %v", address, err)
	}
	wrong := &Client{Platform: GitHub, Token: "bad", Base: server.URL}
	if _, err := wrong.User(ctx); err == nil || !strings.Contains(err.Error(), "令牌无效") {
		t.Fatalf("bad token: %v", err)
	}
}

func TestGiteeTokenStaysOutOfErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("access_token") != "gitee_secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/repos/me/site/pulls/3/comments" && r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"html_url":"https://gitee.com/me/site/pulls/3#note_1"}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"no access"}`))
	}))
	client := &Client{Platform: Gitee, Token: "gitee_secret", Base: server.URL}
	ctx := context.Background()
	if address, err := client.AddComment(ctx, Repo{Gitee, "me", "site"}, 3, "ok"); err != nil || address == "" {
		t.Fatalf("gitee comment: %q %v", address, err)
	}
	if _, err := client.PullRequest(ctx, Repo{Gitee, "me", "site"}, 3); err == nil || !strings.Contains(err.Error(), "no access") {
		t.Fatalf("forbidden: %v", err)
	}
	server.Close()
	// The server is gone: the connection error must not carry the address.
	if _, err := client.User(ctx); err == nil || strings.Contains(err.Error(), "gitee_secret") {
		t.Fatalf("network error leaks the token: %v", err)
	}
}
