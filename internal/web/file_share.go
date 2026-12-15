package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/fileshare"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

const fileSharesKey = "files.shares"

// shareGuard serialises changes to the share list and counts wrong access
// codes per link.
var shareGuard = struct {
	sync.Mutex
	wrong map[string][]time.Time
}{wrong: map[string][]time.Time{}}

type shareSettings interface {
	GetJSON(context.Context, string, any) (bool, error)
	SetJSON(context.Context, string, any) error
}

func loadShares(ctx context.Context, settings shareSettings) ([]fileshare.Share, error) {
	shares := []fileshare.Share{}
	_, err := settings.GetJSON(ctx, fileSharesKey, &shares)
	if shares == nil {
		shares = []fileshare.Share{}
	}
	return shares, err
}

func shareView(shares []fileshare.Share) []fileshare.Share {
	out := make([]fileshare.Share, 0, len(shares))
	for _, share := range shares {
		share.CodeHash = ""
		out = append(out, share)
	}
	return out
}

func registerFileShareRoutes(group *gin.RouterGroup, settings shareSettings, exec func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error), auditing *audit.Service) {
	group.POST(generated.GinPath("files.shares"), func(c *gin.Context) {
		var input struct {
			Action       string `json:"action"`
			HostID       string `json:"hostId"`
			Path         string `json:"path"`
			Hours        int    `json:"hours"`
			MaxDownloads int    `json:"maxDownloads"`
			Code         string `json:"code"`
			Token        string `json:"token"`
		}
		principal, ok := adminInput(c, settings != nil && exec != nil, &input)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		out := gin.H{}
		var err error
		shareGuard.Lock()
		defer shareGuard.Unlock()
		shares, err := loadShares(ctx, settings)
		if err != nil {
			answer(c, nil, err)
			return
		}
		shares = fileshare.Prune(shares, time.Now())
		switch input.Action {
		case "list":
		case "create":
			var result hostexec.Result
			result, err = exec(ctx, hosts.User{ID: principal.ID, Role: principal.Role}, input.HostID, fileshare.StatScript(input.Path), 30*time.Second)
			var size int64
			if err == nil {
				size, err = fileshare.ParseStat(result.Output)
			}
			var share fileshare.Share
			if err == nil {
				share, err = fileshare.New(input.HostID, input.Path, size, input.Hours, input.MaxDownloads, strings.TrimSpace(input.Code), principal.ID, time.Now())
			}
			if err == nil && len(shares) >= fileshare.MaxShares {
				err = userProblem("分享链接太多了，请先撤销一些")
			}
			if err == nil {
				shares = append(shares, share)
				err = settings.SetJSON(ctx, fileSharesKey, shares)
				out["share"] = shareView([]fileshare.Share{share})[0]
			}
			recordAdmin(c, auditing, principal, "file.share.create", input.HostID, input.Path, shareError(err))
		case "revoke":
			kept := []fileshare.Share{}
			var removed fileshare.Share
			for _, share := range shares {
				if share.Token == input.Token {
					removed = share
					continue
				}
				kept = append(kept, share)
			}
			if removed.Token == "" {
				err = userProblem("分享链接不存在")
			} else {
				shares = kept
				err = settings.SetJSON(ctx, fileSharesKey, shares)
			}
			recordAdmin(c, auditing, principal, "file.share.revoke", removed.HostID, removed.Path, shareError(err))
		default:
			err = userProblem("invalid action")
		}
		if err == nil {
			out["shares"] = shareView(shares)
		}
		answer(c, out, shareError(err))
	})
}

func shareError(err error) error {
	var problem fileshare.Problem
	if errors.As(err, &problem) {
		return userProblem(string(problem))
	}
	return err
}

// fileShareDownload answers /share/<token>: a small page first (so a chat
// app's link preview does not use up a download), then the file itself.
func (s *Server) fileShareDownload(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Robots-Tag", "noindex")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.Trim(strings.TrimPrefix(request.URL.Path, "/share/"), "/")
	if !fileshare.ValidToken(token) || s.services.Settings == nil || s.services.HostExec == nil {
		sharePage(writer, http.StatusNotFound, "链接不存在或已失效", "This link does not exist or has ended.", "")
		return
	}
	ctx := request.Context()
	shareGuard.Lock()
	shares, err := loadShares(ctx, s.services.Settings)
	var share fileshare.Share
	for _, item := range shares {
		if item.Token == token {
			share = item
		}
	}
	shareGuard.Unlock()
	if err != nil || share.Token == "" || share.Usable(time.Now()) != "" {
		sharePage(writer, http.StatusNotFound, "链接不存在或已失效", "This link does not exist or has ended.", "")
		return
	}
	code := request.URL.Query().Get("code")
	if share.HasCode && !share.CodeMatches(code) {
		if code != "" && !noteWrongCode(token) {
			s.noteShareVisit(ctx, request, token, "locked")
			sharePage(writer, http.StatusTooManyRequests, "提取码错误次数太多，请 15 分钟后再试", "Too many wrong codes; try again in 15 minutes.", "")
			return
		}
		message := ""
		if code != "" {
			message = "提取码不对 · Wrong code"
			s.noteShareVisit(ctx, request, token, "wrong_code")
		}
		sharePage(writer, http.StatusOK, "请输入提取码", "Enter the access code", `<form method="get"><input name="code" autocomplete="off" autofocus maxlength="16" placeholder="提取码 / code"> <button>确定 / OK</button></form><p class="bad">`+html.EscapeString(message)+`</p>`)
		return
	}
	if request.URL.Query().Get("dl") != "1" {
		link := "?dl=1"
		if code != "" {
			link += "&code=" + url.QueryEscape(code)
		}
		expires, _ := time.Parse(time.RFC3339, share.ExpiresAt)
		sharePage(writer, http.StatusOK, share.Name, share.Name, fmt.Sprintf(`<p>%s · 有效期至 %s</p><p><a class="button" href="%s">下载 / Download</a></p>`, sizeText(share.Size), expires.Local().Format("2006-01-02 15:04"), html.EscapeString(link)))
		return
	}
	s.streamShare(writer, request, share)
}

// noteShareVisit adds a refused attempt to the link's visits.
func (s *Server) noteShareVisit(ctx context.Context, request *http.Request, token, result string) {
	shareGuard.Lock()
	defer shareGuard.Unlock()
	shares, err := loadShares(ctx, s.services.Settings)
	if err != nil {
		return
	}
	for index := range shares {
		if shares[index].Token == token {
			shares[index].AddVisit(s.services.ProxyPolicy.ClientAddress(request), request.UserAgent(), result, time.Now())
			_ = s.services.Settings.SetJSON(ctx, fileSharesKey, shares)
			return
		}
	}
}

func noteWrongCode(token string) bool {
	shareGuard.Lock()
	defer shareGuard.Unlock()
	now := time.Now()
	recent := []time.Time{}
	for _, at := range shareGuard.wrong[token] {
		if now.Sub(at) < 15*time.Minute {
			recent = append(recent, at)
		}
	}
	recent = append(recent, now)
	shareGuard.wrong[token] = recent
	return len(recent) <= 10
}

func sizeText(size int64) string {
	switch {
	case size >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	}
	return fmt.Sprintf("%d B", size)
}

func sharePage(writer http.ResponseWriter, status int, title, subtitle, body string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'")
	writer.WriteHeader(status)
	_, _ = fmt.Fprintf(writer, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>%s</title><style>body{font-family:system-ui,sans-serif;background:#f6f7f9;color:#1f2933;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}main{background:#fff;border:1px solid #e3e6ea;border-radius:12px;padding:28px 32px;max-width:420px;width:calc(100%% - 48px);text-align:center}h1{font-size:18px;word-break:break-all}p{color:#52606d}.bad{color:#c0392b}.button,button{display:inline-block;background:#2563eb;color:#fff;border:0;border-radius:8px;padding:9px 18px;text-decoration:none;font-size:15px;cursor:pointer}input{border:1px solid #cbd2d9;border-radius:8px;padding:8px 10px;font-size:15px}@media(prefers-color-scheme:dark){body{background:#111418;color:#e4e7eb}main{background:#1b1f24;border-color:#2d333b}p{color:#9aa5b1}}</style></head><body><main><h1>%s</h1><p>%s</p>%s</main></body></html>`, html.EscapeString(title), html.EscapeString(title), html.EscapeString(subtitle), body)
}

func (s *Server) streamShare(writer http.ResponseWriter, request *http.Request, share fileshare.Share) {
	ctx := request.Context()
	user := hosts.User{ID: share.CreatedBy, Role: hosts.RoleAdmin}
	exec := s.services.HostExec.RunRoot
	result, err := exec(ctx, user, share.HostID, fileshare.StatScript(share.Path), 30*time.Second)
	var size int64
	if err == nil {
		size, err = fileshare.ParseStat(result.Output)
	}
	if err != nil {
		sharePage(writer, http.StatusBadGateway, "暂时无法读取这个文件", "The file cannot be read right now.", "")
		return
	}
	// Count the download before sending, so a limit holds even when the
	// visitor stops halfway.
	shareGuard.Lock()
	shares, err := loadShares(ctx, s.services.Settings)
	allowed := false
	if err == nil {
		for index := range shares {
			if shares[index].Token == share.Token && shares[index].Usable(time.Now()) == "" {
				shares[index].Downloads++
				shares[index].AddVisit(s.services.ProxyPolicy.ClientAddress(request), request.UserAgent(), "downloaded", time.Now())
				allowed = true
			}
		}
		if allowed {
			err = s.services.Settings.SetJSON(ctx, fileSharesKey, shares)
		}
	}
	shareGuard.Unlock()
	if err != nil || !allowed {
		sharePage(writer, http.StatusNotFound, "链接不存在或已失效", "This link does not exist or has ended.", "")
		return
	}
	audit.RecordBestEffort(ctx, s.services.Audit, audit.Event{UserID: share.CreatedBy, Username: "share", Role: "visitor", Action: "file.share.download", HostID: share.HostID, Target: share.Path, Outcome: "success", Message: s.services.ProxyPolicy.ClientAddress(request)})
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(share.Name))
	writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	writer.WriteHeader(http.StatusOK)
	if request.Method == http.MethodHead {
		return
	}
	chunks := (size + fileshare.ChunkBytes - 1) / fileshare.ChunkBytes
	// Read up to three chunks ahead while the visitor receives one.
	type piece struct {
		data []byte
		err  error
	}
	pending := make([]chan piece, chunks)
	next := int64(0)
	start := func() {
		if next >= chunks {
			return
		}
		index, done := next, make(chan piece, 1)
		pending[index] = done
		next++
		go func() {
			result, err := exec(ctx, user, share.HostID, fileshare.ChunkScript(share.Path, index), time.Minute)
			if err != nil {
				done <- piece{err: err}
				return
			}
			data, err := fileshare.ParseChunk(result.Output)
			done <- piece{data, err}
		}()
	}
	for range 3 {
		start()
	}
	written := int64(0)
	for index := int64(0); index < chunks; index++ {
		got := <-pending[index]
		pending[index] = nil
		if got.err != nil || len(got.data) == 0 {
			return
		}
		// A file that grew since the size was read is cut at that size.
		if left := size - written; int64(len(got.data)) > left {
			got.data = got.data[:left]
		}
		written += int64(len(got.data))
		if _, err := writer.Write(got.data); err != nil {
			return
		}
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		start()
	}
}
