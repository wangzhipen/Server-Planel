package api

import (
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// searchParams make a listing a search rather than a plain view.
var searchParams = []string{"q", "userId", "kind", "action", "outcome", "category", "hosts", "sources", "level", "from", "to", "since", "sensitive", "rule"}

// recordView records that someone read audit records or logs (log audit
// design LA5: the audit of the audit). Paging and live follow of the same
// listing count once per audit.ViewWindow.
func recordView(c *gin.Context, recorder *audit.Service, target string) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok || recorder == nil {
		return
	}
	query := c.Request.URL.Query()
	for _, name := range []string{"offset", "before", "limit", "follow", "summary"} {
		query.Del(name)
	}
	action := audit.ActionView
	for _, name := range searchParams {
		if query.Get(name) != "" {
			action = audit.ActionSearch
			break
		}
	}
	message := query.Encode()
	if len(message) > 300 {
		message = message[:300]
	}
	audit.RecordView(c.Request.Context(), recorder, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: query.Get("hostId"), Target: target, Message: message}, c.FullPath()+"?"+query.Encode())
}
