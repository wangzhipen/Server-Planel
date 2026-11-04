package backupcenter

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

const offsiteVerificationMaxAge = 30 * time.Minute

type offsiteVerificationBudget struct {
	ctx       context.Context
	remaining int
}

// Runs only in the background pass, never in a summary HTTP request. Metadata
// checks detect missing/truncated objects; full SHA/authentication stays in Fetch.
// UpdatedAt records the last completed check for uploaded copies. NextAttemptAt
// is a short persisted claim so another worker cannot verify the same snapshot.
func (o *Offsite) verifyRemoteCopies(copies []OffsiteCopy, openStore func() objstore.Store, budget *offsiteVerificationBudget) {
	if budget == nil {
		return
	}
	ordered := append([]OffsiteCopy(nil), copies...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].UpdatedAt.Before(ordered[j].UpdatedAt) })
	checked := 0
	for _, item := range ordered {
		if checked >= 4 || budget.remaining <= 0 || budget.ctx.Err() != nil {
			return
		}
		if item.State != CopyUploaded {
			continue
		}
		now := o.now().Truncate(time.Microsecond)
		interval := 10 * time.Minute
		if item.Error != "" {
			interval = 2 * time.Minute
		}
		if item.NextAttemptAt != nil {
			if item.NextAttemptAt.After(now) {
				continue
			}
		} else if now.Sub(item.UpdatedAt) < interval {
			continue
		}
		checkCtx, cancel := context.WithTimeout(budget.ctx, 10*time.Second)
		claimed := item
		expires := now.Add(30 * time.Second)
		claimed.UpdatedAt, claimed.NextAttemptAt = now, &expires
		owned, err := o.Store.SwapCopy(checkCtx, item, claimed)
		if err != nil || !owned {
			cancel()
			continue
		}
		budget.remaining--
		checked++
		var size int64
		inspector, supported := openStore().(objstore.Inspector)
		if !supported {
			err = fmt.Errorf("remote object metadata inspection unavailable")
		} else {
			size, err = inspector.ObjectSize(checkCtx, item.RemoteKey)
		}
		if err == nil && size != item.Size {
			err = fmt.Errorf("remote object size changed: expected %d bytes, got %d", item.Size, size)
		}
		cancel()
		result := claimed
		result.UpdatedAt, result.NextAttemptAt, result.Error = o.now(), nil, ""
		if err != nil {
			result.Error = "remote object verification failed: " + err.Error()
		}
		finishCtx, finish := context.WithTimeout(context.WithoutCancel(budget.ctx), 2*time.Second)
		_, _ = o.Store.SwapCopy(finishCtx, claimed, result)
		finish()
	}
}
