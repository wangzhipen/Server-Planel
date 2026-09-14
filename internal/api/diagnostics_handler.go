package api

import (
	"database/sql"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/diagnostics"
	"github.com/gin-gonic/gin"
)

// DiagnosticsHandler exposes bounded, secret-free SQLite health metrics to
// administrators. The V8 Gateway performs authentication and admin
// authorization before this handler is reached.
type DiagnosticsHandler struct {
	DBPath string
	DB     *sql.DB
}

// NewDiagnosticsHandler is intentionally typed in web wiring through the
// concrete *sql.DB to keep the transport contract small and testable.
func NewDiagnosticsHandler(db *sql.DB, path string) *DiagnosticsHandler {
	return &DiagnosticsHandler{DBPath: path, DB: db}
}

func RegisterDiagnosticsRoutes(group *gin.RouterGroup, handler *DiagnosticsHandler) {
	group.GET(generated.GinPath("diagnostics.sqlite"), handler.SQLite)
}

func (h *DiagnosticsHandler) SQLite(c *gin.Context) {
	if h == nil || h.DB == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics unavailable"})
		return
	}
	snapshot, err := diagnostics.SQLite(c.Request.Context(), h.DB, h.DBPath)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics unavailable"})
		return
	}
	c.JSON(http.StatusOK, generated.V8SQLiteDiagnostics{
		Success:                true,
		PageCount:              int(snapshot.PageCount),
		FreelistCount:          int(snapshot.Freelist),
		PageSize:               int(snapshot.PageSize),
		DatabaseBytes:          int(snapshot.DatabaseBytes),
		WalBytes:               int(snapshot.WALBytes),
		ShmBytes:               int(snapshot.SHMBytes),
		WalAutoCheckpointPages: int(snapshot.WALAutoCheckpointPages),
		WalCheckpointBusy:      int(snapshot.WALCheckpointBusy),
		WalCheckpointLogFrames: int(snapshot.WALCheckpointLogFrames),
		WalCheckpointedFrames:  int(snapshot.WALCheckpointedFrames),
		AuditRows:              int(snapshot.Rows["audit_events"]),
		MonitorRows:            int(snapshot.Rows["monitoring_samples"]),
		TaskRows:               int(snapshot.Rows["tasks"]),
		AiConversationRows:     int(snapshot.Rows["ai_conversations"]),
		AiMessageRows:          int(snapshot.Rows["ai_messages"]),
	})
}
