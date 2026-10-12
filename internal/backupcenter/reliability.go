package backupcenter

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

// Failure describes the backend-owned failure vocabulary exposed to the
// React client. Classification deliberately lives here so the client never
// has to infer business meaning from raw error text.
type Failure struct {
	Code           string          `json:"code"`
	Category       FailureCategory `json:"category"`
	Retryable      bool            `json:"retryable"`
	SafeMessage    string          `json:"safeMessage"`
	RecoveryAction RecoveryAction  `json:"recoveryAction"`
}

func classifyFailure(err error) Failure {
	if err == nil {
		return Failure{}
	}
	if errors.Is(err, context.Canceled) {
		return Failure{Code: "CANCELLED", Category: FailureTransient, SafeMessage: "任务已取消", RecoveryAction: RecoveryRetry, Retryable: true}
	}
	if errors.Is(err, ErrNotCancellable) {
		return Failure{Code: "NOT_CANCELLABLE", Category: FailureResource, SafeMessage: "当前阶段不能安全取消", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrRetryNotAllowed) {
		return Failure{Code: "RETRY_NOT_ALLOWED", Category: FailureConfiguration, SafeMessage: "当前任务状态不允许重试", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrNotFound) {
		return Failure{Code: "NOT_FOUND", Category: FailureConfiguration, SafeMessage: "备份资源不存在", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrPreflightBlocked) {
		return Failure{Code: "PREFLIGHT_BLOCKED", Category: FailureConfiguration, SafeMessage: "备份前置检查未通过，请先处理阻断项", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrUnavailable) {
		return Failure{Code: "SERVICE_UNAVAILABLE", Category: FailureResource, SafeMessage: "当前备份能力暂不可用，修复环境后可以重试", RecoveryAction: RecoveryRetry, Retryable: true}
	}
	if errors.Is(err, ErrManualIntervention) {
		return Failure{Code: "MANUAL_INTERVENTION_REQUIRED", Category: FailureResource, SafeMessage: "当前任务需要人工介入后才能继续", RecoveryAction: RecoveryManualIntervention}
	}
	if errors.Is(err, ErrInvalidTransition) {
		return Failure{Code: "INVALID_STATE_TRANSITION", Category: FailureConfiguration, SafeMessage: "当前任务状态不允许该状态变更", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
		return Failure{Code: "CHECKSUM_MISMATCH", Category: FailureCorruption, SafeMessage: "备份完整性校验失败，不能直接继续恢复", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrUnsupported) {
		return Failure{Code: "UNSUPPORTED", Category: FailureUnsupported, SafeMessage: "当前环境不支持该备份操作", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrUnsafePath) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrConfirmation) {
		return Failure{Code: "INVALID_CONFIGURATION", Category: FailureConfiguration, SafeMessage: "备份参数或安全配置无效", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrRestoreNotAllowed) || errors.Is(err, os.ErrPermission) {
		return Failure{Code: "PERMISSION_DENIED", Category: FailurePermission, SafeMessage: "当前用户或运行环境没有执行权限", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrTargetExists) {
		return Failure{Code: "TARGET_EXISTS", Category: FailureResource, SafeMessage: "恢复目标已存在：确认覆盖后重试，或更换恢复目录", RecoveryAction: RecoveryNone}
	}
	if errors.Is(err, ErrArtifactLocked) || errors.Is(err, ErrConflict) {
		return Failure{Code: "RESOURCE_BLOCKED", Category: FailureResource, SafeMessage: "目标资源正被其他任务占用，请处理后重试", RecoveryAction: RecoveryRetry, Retryable: true}
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "no space") || strings.Contains(lower, "disk full") || strings.Contains(lower, "resource temporarily") {
		return Failure{Code: "RESOURCE_UNAVAILABLE", Category: FailureResource, SafeMessage: "存储或运行资源暂不可用，修复资源后可重试", RecoveryAction: RecoveryRetry, Retryable: true}
	}
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "temporarily") || strings.Contains(lower, "eof") {
		return Failure{Code: "TRANSIENT_FAILURE", Category: FailureTransient, SafeMessage: "外部连接或传输暂时失败，可以重试", RecoveryAction: RecoveryRetry, Retryable: true}
	}
	return Failure{Code: "UNKNOWN_FAILURE", Category: FailureUnknown, SafeMessage: "备份任务执行失败，请查看处理建议", RecoveryAction: RecoveryNone}
}

// ClassifyFailure exposes the backend-owned failure vocabulary to HTTP
// handlers without making raw executor errors part of the API contract.
func ClassifyFailure(err error) Failure {
	return classifyFailure(err)
}

func restoreFailure(err error, state RestoreState, safetyArtifactID string) Failure {
	failure := classifyFailure(err)
	if errors.Is(err, context.Canceled) {
		failure.Code = "RESTORE_CANCELLED"
		failure.SafeMessage = "恢复已在安全边界停止"
	}
	mutated := state == RestoreRestoring || state == RestoreVerifying || state == RestorePartialFailed || state == RestoreRollingBack
	if failure.Category == FailureCorruption || failure.Category == FailureUnsupported {
		if mutated && safetyArtifactID != "" && state != RestoreRollingBack {
			failure.RecoveryAction = RecoveryRollback
			failure.Retryable = false
			failure.SafeMessage = "目标可能已部分修改，应先执行安全回滚"
		} else {
			failure.RecoveryAction = RecoveryNone
			failure.Retryable = false
		}
		return failure
	}
	if !mutated {
		failure.RecoveryAction = RecoveryRetry
		failure.Retryable = true
		return failure
	}
	if safetyArtifactID != "" && state != RestoreRollingBack {
		failure.RecoveryAction = RecoveryRollback
		failure.Retryable = false
		failure.SafeMessage = "目标可能已部分修改，应先执行安全回滚"
		return failure
	}
	failure.RecoveryAction = RecoveryManualIntervention
	failure.Retryable = false
	failure.SafeMessage = "目标状态无法自动确认，需要人工确认后处理"
	return failure
}

func restoreRecoveryDecision(job RestoreJob) Failure {
	failure := restoreFailure(errors.New("panel restart interrupted restore"), job.State, job.SafetyArtifactID)
	switch {
	case job.State == RestoreRollingBack || job.Checkpoint == CheckpointRollbackStarted:
		failure.Code, failure.SafeMessage, failure.RecoveryAction, failure.Retryable = "ROLLBACK_INTERRUPTED", "回滚在系统重启期间中断，需要人工确认目标状态", RecoveryManualIntervention, false
	case job.Checkpoint == CheckpointRestoreStarted || job.Checkpoint == CheckpointTargetStopped || job.Checkpoint == CheckpointFilesRestored || job.Checkpoint == CheckpointDatabaseRestored || job.Checkpoint == CheckpointConfigRestored:
		if job.SafetyArtifactID != "" {
			failure.Code, failure.SafeMessage, failure.RecoveryAction, failure.Retryable = "RESTORE_ROLLBACK_REQUIRED", "目标可能已部分修改，应先执行安全回滚", RecoveryRollback, false
		} else {
			failure.Code, failure.SafeMessage, failure.RecoveryAction, failure.Retryable = "RESTORE_MANUAL_REQUIRED", "目标状态无法自动确认，需要人工确认后处理", RecoveryManualIntervention, false
		}
	case job.Checkpoint == CheckpointValidated || job.State == RestorePreparing || job.State == RestoreBackingUpCurrent:
		failure.Code, failure.SafeMessage, failure.RecoveryAction, failure.Retryable = "RESTORE_RETRY_ALLOWED", "恢复尚未写入目标，修复环境后可以重试", RecoveryRetry, true
	default:
		failure.Code, failure.SafeMessage, failure.RecoveryAction, failure.Retryable = "RESTORE_MANUAL_REQUIRED", "目标状态无法自动确认，需要人工确认后处理", RecoveryManualIntervention, false
	}
	return failure
}

func canCancelBackup(state ArtifactState) bool {
	return state == ArtifactPending || state == ArtifactPreparing || state == ArtifactRunning || state == ArtifactUploading || state == ArtifactVerifying
}

func canCancelRestore(state RestoreState) bool {
	return state == RestorePending || state == RestorePreparing || state == RestoreBackingUpCurrent
}

func activeBackupState(state ArtifactState) bool {
	return state == ArtifactPending || state == ArtifactPreparing || state == ArtifactRunning || state == ArtifactUploading || state == ArtifactVerifying || state == ArtifactCancelling
}

func activeRestoreState(state RestoreState) bool {
	return state == RestorePending || state == RestorePreparing || state == RestoreBackingUpCurrent || state == RestoreRestoring || state == RestoreVerifying || state == RestoreCancelling || state == RestoreRollingBack
}
