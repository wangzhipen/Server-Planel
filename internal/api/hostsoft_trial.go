package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// TrialOption is the optional "watch it and revert when it gets worse" part
// of a write request (design O1); absent or 0 minutes means no trial.
type TrialOption struct {
	Minutes int `json:"minutes"`
}

// SetTrials lets the config, unit and Compose saves run on trial.
func (h *HostSoftHandler) SetTrials(service *trial.Service) {
	if h != nil {
		h.trials = service
	}
}

// changeGuard runs before a save: an object on trial cannot be changed
// again until the trial is kept or reverted (a revert would wipe the second
// change), and with a trial option it captures the object and opens one.
// It returns the open trial, or false after answering the request.
func (h *HostSoftHandler) changeGuard(c *gin.Context, principal server.Principal, kind string, target trial.Target, option *TrialOption, takesEffect bool) (*trial.Trial, bool) {
	if h.trials == nil {
		if option != nil && option.Minutes > 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "试用期暂不可用"})
			return nil, false
		}
		return nil, true
	}
	ctx := c.Request.Context()
	if _, busy := h.trials.ActiveFor(ctx, kind, target); busy {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个对象正在试用期中，请先转正或退回再改"})
		return nil, false
	}
	if option == nil || option.Minutes <= 0 {
		return nil, true
	}
	if !takesEffect {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "试用期需要让改动立即生效"})
		return nil, false
	}
	started, err := h.trials.Start(ctx, trial.Begin{Kind: kind, Target: target, ActorKind: trial.ActorUser, ActorID: principal.ID, Minutes: option.Minutes})
	switch {
	case errors.Is(err, trial.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个对象正在试用期中，请先转正或退回再改"})
		return nil, false
	case err != nil:
		writeHostSoftError(c, err)
		return nil, false
	}
	return &started, true
}

// settle drops the trial when the save failed: nothing changed, so there
// is nothing to watch.
func (h *HostSoftHandler) settle(ctx context.Context, opened *trial.Trial, err error) *trial.Trial {
	if opened == nil {
		return nil
	}
	if err != nil {
		_ = h.trials.Discard(context.WithoutCancel(ctx), opened.ID)
		return nil
	}
	return opened
}
