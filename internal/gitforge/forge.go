// Package gitforge talks to the git platforms the AI assistant opens and
// reads pull requests on (DA10): GitHub and Gitee. It knows a repository
// from its remote URL and uses the person's own token. A token never appears
// in an error: request errors are rebuilt without the URL.
package gitforge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Platforms.
const (
	GitHub = "github"
	Gitee  = "gitee"
)

// Repo is a repository on a platform.
type Repo struct {
	Platform string `json:"platform"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
}

// Web is the repository's page.
func (r Repo) Web() string {
	host := "github.com"
	if r.Platform == Gitee {
		host = "gitee.com"
	}
	return "https://" + host + "/" + r.Owner + "/" + r.Name
}

var (
	// ErrNotForge: the remote is not on GitHub or Gitee.
	ErrNotForge = errors.New("远端不在 GitHub 或 Gitee 上，不能创建 PR")
	partPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	prURL       = regexp.MustCompile(`^https://(github\.com|gitee\.com)/([^/]+)/([^/]+)/pulls?/(\d+)`)
)

// ParseRemote reads a remote URL: https://github.com/o/r(.git),
// git@github.com:o/r.git, ssh://git@gitee.com/o/r.git.
func ParseRemote(remote string) (Repo, error) {
	value := strings.TrimSpace(remote)
	var host, path string
	switch {
	case strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "ssh://"):
		parsed, err := url.Parse(value)
		if err != nil {
			return Repo{}, ErrNotForge
		}
		host, path = parsed.Hostname(), parsed.Path
	case strings.Contains(value, "@") && strings.Contains(value, ":"):
		_, rest, _ := strings.Cut(value, "@")
		host, path, _ = strings.Cut(rest, ":")
	default:
		return Repo{}, ErrNotForge
	}
	platform := ""
	switch strings.ToLower(host) {
	case "github.com", "www.github.com":
		platform = GitHub
	case "gitee.com", "www.gitee.com":
		platform = Gitee
	default:
		return Repo{}, ErrNotForge
	}
	parts := strings.Split(strings.Trim(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/"), "/")
	if len(parts) != 2 || !partPattern.MatchString(parts[0]) || !partPattern.MatchString(parts[1]) {
		return Repo{}, ErrNotForge
	}
	return Repo{Platform: platform, Owner: parts[0], Name: parts[1]}, nil
}

// ParsePRURL reads a pull request's page address.
func ParsePRURL(address string) (Repo, int, bool) {
	match := prURL.FindStringSubmatch(strings.TrimSpace(address))
	if match == nil || !partPattern.MatchString(match[2]) || !partPattern.MatchString(match[3]) {
		return Repo{}, 0, false
	}
	number, err := strconv.Atoi(match[4])
	if err != nil || number <= 0 {
		return Repo{}, 0, false
	}
	platform := GitHub
	if match[1] == "gitee.com" {
		platform = Gitee
	}
	return Repo{Platform: platform, Owner: match[2], Name: match[3]}, number, true
}

// Client calls one platform with one token.
type Client struct {
	Platform string
	Token    string
	// Base overrides the API address (tests).
	Base string
	HTTP *http.Client
}

// New is a client for platform.
func New(platform, token string) (*Client, error) {
	if platform != GitHub && platform != Gitee {
		return nil, ErrNotForge
	}
	return &Client{Platform: platform, Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}, nil
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	if c.Platform == Gitee {
		return "https://gitee.com/api/v5"
	}
	return "https://api.github.com"
}

// APIError is a refusal from the platform.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized:
		return "访问令牌无效或已过期"
	case http.StatusForbidden:
		return "访问令牌没有这个仓库的权限：" + e.Message
	case http.StatusNotFound:
		return "找不到仓库或 PR（令牌可能没有读这个仓库的权限）"
	}
	if e.Message == "" {
		return fmt.Sprintf("平台返回 HTTP %d", e.Status)
	}
	return fmt.Sprintf("平台返回 HTTP %d：%s", e.Status, e.Message)
}

// call sends one request and decodes a JSON answer into out.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	if query == nil {
		query = url.Values{}
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	if c.Platform == Gitee {
		// Gitee documents the token as a parameter.
		query.Set("access_token", c.Token)
	}
	address := c.base() + path
	if encoded := query.Encode(); encoded != "" {
		address += "?" + encoded
	}
	request, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return errors.New("请求无法创建")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "server-panel")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.Platform == GitHub {
		request.Header.Set("Authorization", "Bearer "+c.Token)
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		// A url.Error carries the address, and Gitee's has the token in it.
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return errors.New("连接平台超时")
		}
		return fmt.Errorf("连不上 %s：%s", c.Platform, networkReason(err))
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if response.StatusCode >= 300 {
		var problem struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &problem)
		return &APIError{Status: response.StatusCode, Message: clip(strings.TrimSpace(problem.Message), 300)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("平台的回答无法解析")
	}
	return nil
}

// networkReason is the cause of a failed connection without the address.
func networkReason(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	text := err.Error()
	if strings.Contains(text, "access_token") {
		return "网络错误"
	}
	return clip(text, 200)
}

func clip(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// User is the account a token belongs to.
func (c *Client) User(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := c.call(ctx, http.MethodGet, "/user", nil, nil, &user); err != nil {
		return "", err
	}
	return user.Login, nil
}

// RepoInfo is what the PR tools need about a repository.
type RepoInfo struct {
	DefaultBranch string `json:"defaultBranch"`
	Private       bool   `json:"private"`
}

// Repository reads a repository's default branch.
func (c *Client) Repository(ctx context.Context, repo Repo) (RepoInfo, error) {
	var raw struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
	}
	if err := c.call(ctx, http.MethodGet, "/repos/"+repo.Owner+"/"+repo.Name, nil, nil, &raw); err != nil {
		return RepoInfo{}, err
	}
	return RepoInfo{DefaultBranch: raw.DefaultBranch, Private: raw.Private}, nil
}

// PR is a pull request.
type PR struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	State     string `json:"state"`
	URL       string `json:"url"`
	Author    string `json:"author,omitempty"`
	Head      string `json:"head"`
	Base      string `json:"base"`
	Draft     bool   `json:"draft,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
}

type rawPR struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
	Draft   bool   `json:"draft"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
}

func (r rawPR) pr() PR {
	return PR{Number: r.Number, Title: r.Title, Body: clip(r.Body, 6000), State: r.State, URL: r.HTMLURL, Author: r.User.Login, Head: r.Head.Ref, Base: r.Base.Ref, Draft: r.Draft, Additions: r.Additions, Deletions: r.Deletions}
}

// NewPR is what CreatePR opens.
type NewPR struct {
	Title string
	Body  string
	Head  string
	Base  string
	Draft bool
}

// CreatePR opens a pull request from head into base.
func (c *Client) CreatePR(ctx context.Context, repo Repo, input NewPR) (PR, error) {
	body := map[string]any{"title": input.Title, "head": input.Head, "base": input.Base, "body": input.Body}
	if input.Draft {
		body["draft"] = true
	}
	var raw rawPR
	if err := c.call(ctx, http.MethodPost, "/repos/"+repo.Owner+"/"+repo.Name+"/pulls", nil, body, &raw); err != nil {
		return PR{}, err
	}
	return raw.pr(), nil
}

// PullRequest reads one pull request.
func (c *Client) PullRequest(ctx context.Context, repo Repo, number int) (PR, error) {
	var raw rawPR
	if err := c.call(ctx, http.MethodGet, "/repos/"+repo.Owner+"/"+repo.Name+"/pulls/"+strconv.Itoa(number), nil, nil, &raw); err != nil {
		return PR{}, err
	}
	return raw.pr(), nil
}

// PRFile is one changed file of a pull request.
type PRFile struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch,omitempty"`
}

// Files are a pull request's changed files with their patches (the first
// 100).
func (c *Client) Files(ctx context.Context, repo Repo, number int) ([]PRFile, error) {
	var raw []struct {
		Filename  string `json:"filename"`
		Status    string `json:"status"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
		Patch     string `json:"patch"`
	}
	query := url.Values{"per_page": {"100"}}
	if err := c.call(ctx, http.MethodGet, "/repos/"+repo.Owner+"/"+repo.Name+"/pulls/"+strconv.Itoa(number)+"/files", query, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]PRFile, 0, len(raw))
	for _, item := range raw {
		out = append(out, PRFile{Path: item.Filename, Status: item.Status, Additions: item.Additions, Deletions: item.Deletions, Patch: item.Patch})
	}
	return out, nil
}

// Comment is one comment on a pull request.
type Comment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
	At     string `json:"at"`
}

type rawComment struct {
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Body      string `json:"body"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	CreatedAt string `json:"created_at"`
}

func (r rawComment) comment() Comment {
	return Comment{Author: r.User.Login, Body: clip(r.Body, 3000), Path: r.Path, Line: r.Line, At: r.CreatedAt}
}

// Comments are a pull request's conversation and line comments (up to 100
// of each).
func (c *Client) Comments(ctx context.Context, repo Repo, number int) ([]Comment, error) {
	query := url.Values{"per_page": {"100"}}
	paths := []string{"/repos/" + repo.Owner + "/" + repo.Name + "/pulls/" + strconv.Itoa(number) + "/comments"}
	if c.Platform == GitHub {
		// GitHub keeps the conversation under the issue.
		paths = append(paths, "/repos/"+repo.Owner+"/"+repo.Name+"/issues/"+strconv.Itoa(number)+"/comments")
	}
	out := []Comment{}
	for _, path := range paths {
		var raw []rawComment
		if err := c.call(ctx, http.MethodGet, path, query, nil, &raw); err != nil {
			return nil, err
		}
		for _, item := range raw {
			out = append(out, item.comment())
		}
	}
	return out, nil
}

// AddComment posts a comment on a pull request's conversation and returns
// its address.
func (c *Client) AddComment(ctx context.Context, repo Repo, number int, body string) (string, error) {
	path := "/repos/" + repo.Owner + "/" + repo.Name + "/issues/" + strconv.Itoa(number) + "/comments"
	if c.Platform == Gitee {
		path = "/repos/" + repo.Owner + "/" + repo.Name + "/pulls/" + strconv.Itoa(number) + "/comments"
	}
	var raw struct {
		HTMLURL string `json:"html_url"`
	}
	if err := c.call(ctx, http.MethodPost, path, nil, map[string]any{"body": body}, &raw); err != nil {
		return "", err
	}
	return raw.HTMLURL, nil
}
