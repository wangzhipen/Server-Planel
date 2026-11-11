package web

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// startAuditChainCheck verifies the audit hash chain once a day (first a few
// minutes after start) and raises a critical alert when it is broken; the
// alert resolves once a check passes again.
func (s *Server) startAuditChainCheck(ctx context.Context) {
	if s == nil || s.services.Audit == nil {
		return
	}
	go func() {
		timer := time.NewTimer(3 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			s.checkAuditChain(ctx)
			timer.Reset(24 * time.Hour)
		}
	}()
}

func (s *Server) checkAuditChain(ctx context.Context) {
	result, err := s.services.Audit.Verify(ctx)
	if err != nil {
		log.Printf("audit chain check failed: %v", err)
		return
	}
	hub := s.services.AlertHub
	if result.Intact {
		if hub != nil {
			hub.Fire(ctx, alerthub.Signal{Source: "panel", Key: "audit.chain", Level: "critical", Resolved: true, NoAI: true})
		}
		return
	}
	text := fmt.Sprintf("审计日志的哈希链在第 %d 条断开：%s。记录可能在写入后被修改或删除。\nThe audit hash chain breaks at record %d: %s. Records may have been changed or deleted after they were written.", result.BrokenAt, result.Reason, result.BrokenAt, result.Reason)
	log.Printf("audit chain broken at %d: %s", result.BrokenAt, result.Reason)
	if hub != nil {
		hub.Fire(ctx, alerthub.Signal{Source: "panel", Key: "audit.chain", Level: "critical", Title: "审计日志完整性校验失败 / Audit log integrity check failed", Text: stamped(text), NoAI: true})
	}
}
