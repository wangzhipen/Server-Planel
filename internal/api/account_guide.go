package api

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/gin-gonic/gin"
)

// The getting-started guide (per person, unlike the administrator's
// first-run wizard): a short tour of the panel on the first sign-in, then
// a checklist on the overview until the person has tried the basics or
// hides it. Progress is kept with the account, so it follows them to other
// browsers and the desktop client.

const guidePrefix = "guide:"

// guideNewcomerAge: accounts younger than this get the tour on their
// first sign-in; older ones (from before the guide) are left in peace and
// can open it from the user menu.
const guideNewcomerAge = 14 * 24 * time.Hour

// guideSteps are the checklist items the browser may mark done.
var guideSteps = map[string]bool{
	"tour": true, "email": true, "mfa": true, "host": true, "palette": true,
	"ai": true, "alerts": true, "help": true, "setup": true, "addHost": true, "members": true,
}

type guideRecord struct {
	// Newcomer is decided when the record is made: a young account. It
	// stays, so marking a step never makes a new person look old.
	Newcomer  bool     `json:"newcomer"`
	TourDone  bool     `json:"tourDone"`
	Dismissed bool     `json:"dismissed"`
	Done      []string `json:"done"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

type guideInput struct {
	TourDone  *bool    `json:"tourDone"`
	Dismissed *bool    `json:"dismissed"`
	Done      []string `json:"done"`
}

// guideLock serialises read-modify-write of guide progress.
var guideLock sync.Mutex

func registerGuideRoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.GET(generated.GinPath("account.guide"), h.Guide)
	group.PUT(generated.GinPath("account.guide.save"), h.SaveGuide)
}

func guideResponse(c *gin.Context, record guideRecord) {
	done := record.Done
	if done == nil {
		done = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "newcomer": record.Newcomer, "tourDone": record.TourDone, "dismissed": record.Dismissed, "done": done})
}

// loadGuide reads the caller's record; the first time, it makes one and
// decides whether the account is new (younger than guideNewcomerAge, or of
// unknown age).
func (h *AccountHandler) loadGuide(ctx context.Context, userID string) (guideRecord, error) {
	var record guideRecord
	found, err := h.settings.GetJSON(ctx, guidePrefix+userID, &record)
	if err != nil || found {
		return record, err
	}
	record.Newcomer = true
	if profile, err := h.auth.Profile(ctx, userID); err == nil && profile.CreatedAt != "" {
		if created, err := time.Parse(time.RFC3339, profile.CreatedAt); err == nil && time.Since(created) > guideNewcomerAge {
			record.Newcomer = false
		}
	}
	record.Done = []string{}
	record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return record, h.settings.SetJSON(ctx, guidePrefix+userID, record)
}

func (h *AccountHandler) guideReady(c *gin.Context) bool {
	if h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return false
	}
	return true
}

// Guide returns the caller's progress. newcomer marks a young account: the
// browser starts the tour until it is seen and shows the checklist.
func (h *AccountHandler) Guide(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.guideReady(c) {
		return
	}
	guideLock.Lock()
	defer guideLock.Unlock()
	record, err := h.loadGuide(c.Request.Context(), p.ID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	guideResponse(c, record)
}

// SaveGuide merges progress: steps are only ever added (unknown ones are
// ignored), and the tour and hide flags change when sent.
func (h *AccountHandler) SaveGuide(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.guideReady(c) {
		return
	}
	var input guideInput
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Done) > 32 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid guide progress"})
		return
	}
	guideLock.Lock()
	defer guideLock.Unlock()
	ctx := c.Request.Context()
	record, err := h.loadGuide(ctx, p.ID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	if input.TourDone != nil {
		record.TourDone = *input.TourDone
	}
	if input.Dismissed != nil {
		record.Dismissed = *input.Dismissed
	}
	seen := map[string]bool{}
	merged := []string{}
	for _, step := range append(record.Done, input.Done...) {
		if guideSteps[step] && !seen[step] {
			seen[step] = true
			merged = append(merged, step)
		}
	}
	sort.Strings(merged)
	record.Done = merged
	record.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := h.settings.SetJSON(ctx, guidePrefix+p.ID, record); err != nil {
		writeAccountError(c, err)
		return
	}
	guideResponse(c, record)
}
