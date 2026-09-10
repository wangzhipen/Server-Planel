package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gin-gonic/gin"
)

// MonitoringHandler is the typed V8 transport for live and historical host
// metrics. It deliberately owns no collection logic: authorization and
// normalized samples stay in the host access and monitoring services.
type MonitoringHandler struct {
	access interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	monitor interface {
		Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
	}
	history interface {
		History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
	}
}

func NewMonitoringHandler(access interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}, monitor interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}) *MonitoringHandler {
	handler := &MonitoringHandler{access: access, monitor: monitor}
	if reader, ok := monitor.(interface {
		History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
	}); ok {
		handler.history = reader
	}
	return handler
}

func RegisterMonitoringRoutes(group *gin.RouterGroup, handler *MonitoringHandler) {
	group.GET("/hosts/:hostId/monitor/current", handler.Current)
	group.GET("/hosts/:hostId/monitor/history", handler.History)
}

func (h *MonitoringHandler) Current(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	if h == nil || h.monitor == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring unavailable"})
		return
	}
	sample, err := h.monitor.Collect(c.Request.Context(), actor, hostID)
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sample": sample})
}

func (h *MonitoringHandler) History(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	if h == nil || h.history == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring history unavailable"})
		return
	}
	rawRange := strings.TrimSpace(c.Query("range"))
	if rawRange == "" {
		rawRange = "1h"
	}
	points, err := h.history.History(c.Request.Context(), hostID, rawRange)
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "range": monitoring.ParseHistoryRange(rawRange).Name, "points": points})
}

func (h *MonitoringHandler) authorize(actor hosts.User, hostID string) error {
	if h == nil || h.access == nil || hostID == "" {
		return hosts.ErrDenied
	}
	_, err := h.access.AuthorizeHost(actor, hostID)
	return err
}

func writeMonitoringError(c *gin.Context, err error) {
	status, message := http.StatusBadGateway, "monitoring unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, remote.ErrAgentChannelRequired):
		status, message = http.StatusConflict, "host requires agent channel"
	case errors.Is(err, remote.ErrTimeout):
		status, message = http.StatusGatewayTimeout, "monitoring timed out"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
