package backupcenter

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	ErrUnavailable = errors.New("backup center is unavailable")
	ErrInvalid     = errors.New("backup request is invalid")
	ErrNotFound    = errors.New("backup resource does not exist")
	ErrConflict    = errors.New("backup resource has a conflict")
	// ErrTargetExists is a restore conflict the operator can resolve by
	// confirming an overwrite; it still matches ErrConflict.
	ErrTargetExists       = fmt.Errorf("%w: restore target exists; confirm overwrite", ErrConflict)
	ErrChecksum           = errors.New("backup checksum mismatch")
	ErrUnsafePath         = errors.New("backup path is outside the allowed root")
	ErrUnsupported        = errors.New("backup operation is unsupported")
	ErrConfirmation       = errors.New("explicit confirmation is required")
	ErrPreflightBlocked   = errors.New("backup preflight is blocked")
	ErrArtifactLocked     = errors.New("backup artifact is locked")
	ErrRestoreNotAllowed  = errors.New("restore is not allowed")
	ErrNotCancellable     = errors.New("backup operation is not safely cancellable")
	ErrRetryNotAllowed    = errors.New("backup operation is not retryable")
	ErrManualIntervention = errors.New("manual intervention is required")
	ErrInvalidTransition  = errors.New("backup state transition is invalid")
)

type SourceKind string

const (
	SourcePanel       SourceKind = "panel"
	SourceFiles       SourceKind = "files"
	SourceDatabase    SourceKind = "database"
	SourceApplication SourceKind = "application"
)

type StorageKind string

const StorageLocal StorageKind = "local"

type ArtifactState string

const (
	ArtifactPending     ArtifactState = "pending"
	ArtifactPreparing   ArtifactState = "preparing"
	ArtifactRunning     ArtifactState = "running"
	ArtifactUploading   ArtifactState = "uploading"
	ArtifactVerifying   ArtifactState = "verifying"
	ArtifactSucceeded   ArtifactState = "succeeded"
	ArtifactFailed      ArtifactState = "failed"
	ArtifactCancelling  ArtifactState = "cancelling"
	ArtifactCancelled   ArtifactState = "cancelled"
	ArtifactInterrupted ArtifactState = "interrupted"
	ArtifactExpired     ArtifactState = "expired"
	ArtifactDeleting    ArtifactState = "deleting"
)

type VerificationState string

const (
	VerificationNotVerified VerificationState = "not_verified"
	VerificationVerifying   VerificationState = "verifying"
	VerificationVerified    VerificationState = "verified"
	VerificationFailed      VerificationState = "verification_failed"
)

type RestoreState string

const (
	RestorePending            RestoreState = "pending"
	RestorePreparing          RestoreState = "preparing"
	RestoreBackingUpCurrent   RestoreState = "backing_up_current"
	RestoreRestoring          RestoreState = "restoring"
	RestoreVerifying          RestoreState = "verifying"
	RestoreSucceeded          RestoreState = "succeeded"
	RestorePartialFailed      RestoreState = "partial_failed"
	RestoreFailed             RestoreState = "failed"
	RestoreCancelling         RestoreState = "cancelling"
	RestoreRollingBack        RestoreState = "rolling_back"
	RestoreRolledBack         RestoreState = "rolled_back"
	RestoreCancelled          RestoreState = "cancelled"
	RestoreInterrupted        RestoreState = "interrupted"
	RestoreManualIntervention RestoreState = "manual_intervention_required"
)

type FailureCategory string

const (
	FailureTransient     FailureCategory = "TRANSIENT"
	FailureConfiguration FailureCategory = "CONFIGURATION"
	FailureResource      FailureCategory = "RESOURCE"
	FailureCorruption    FailureCategory = "CORRUPTION"
	FailurePermission    FailureCategory = "PERMISSION"
	FailureUnsupported   FailureCategory = "UNSUPPORTED"
	FailureUnknown       FailureCategory = "UNKNOWN"
)

type RecoveryAction string

const (
	RecoveryRetry              RecoveryAction = "RETRY"
	RecoveryRollback           RecoveryAction = "ROLLBACK"
	RecoveryManualIntervention RecoveryAction = "MANUAL_INTERVENTION"
	RecoveryNone               RecoveryAction = "NONE"
)

type Checkpoint string

const (
	CheckpointValidated           Checkpoint = "VALIDATED"
	CheckpointBackupArchiveReady  Checkpoint = "BACKUP_ARCHIVE_READY"
	CheckpointBackupVerifying     Checkpoint = "BACKUP_VERIFYING"
	CheckpointSafetyBackupCreated Checkpoint = "SAFETY_BACKUP_CREATED"
	CheckpointRestoreStarted      Checkpoint = "RESTORE_STARTED"
	CheckpointTargetStopped       Checkpoint = "TARGET_STOPPED"
	CheckpointFilesRestored       Checkpoint = "FILES_RESTORED"
	CheckpointDatabaseRestored    Checkpoint = "DATABASE_RESTORED"
	CheckpointConfigRestored      Checkpoint = "CONFIG_RESTORED"
	CheckpointTargetStarted       Checkpoint = "TARGET_STARTED"
	CheckpointHealthVerified      Checkpoint = "HEALTH_VERIFIED"
	CheckpointCompleted           Checkpoint = "COMPLETED"
	CheckpointRollbackStarted     Checkpoint = "ROLLBACK_STARTED"
	CheckpointRollbackCompleted   Checkpoint = "ROLLBACK_COMPLETED"
)

type PreflightStatus string

const (
	PreflightPass    PreflightStatus = "PASS"
	PreflightWarning PreflightStatus = "WARNING"
	PreflightBlocked PreflightStatus = "BLOCKED"
)

type Source struct {
	ID                    string     `json:"id"`
	Kind                  SourceKind `json:"kind"`
	HostID                string     `json:"hostId,omitempty"`
	Name                  string     `json:"name"`
	Path                  string     `json:"path,omitempty"`
	Engine                string     `json:"engine,omitempty"`
	Port                  int        `json:"port,omitempty"`
	Database              string     `json:"database,omitempty"`
	CredentialID          string     `json:"credentialId,omitempty"`
	ApplicationInstanceID string     `json:"applicationInstanceId,omitempty"`
	Includes              []string   `json:"includes,omitempty"`
	Excludes              []string   `json:"excludes,omitempty"`
	// Dedup keeps host-directory backups as chunks shared between runs.
	Dedup bool `json:"dedup,omitempty"`
}

type Storage struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Kind          StorageKind `json:"kind"`
	Root          string      `json:"root,omitempty"`
	UsedBytes     int64       `json:"usedBytes"`
	FreeBytes     int64       `json:"freeBytes"`
	ArtifactCount int         `json:"artifactCount"`
	// DedupBytes is the chunk store on disk; DedupLogicalBytes is what the
	// deduplicated backups in it would take as separate archives.
	DedupBytes        int64 `json:"dedupBytes"`
	DedupLogicalBytes int64 `json:"dedupLogicalBytes"`
	Writable          bool  `json:"writable"`
	Enabled           bool  `json:"enabled"`
}

type Artifact struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Source          Source            `json:"source"`
	HostID          string            `json:"hostId,omitempty"`
	PolicyID        string            `json:"policyId,omitempty"`
	StorageID       string            `json:"storageId"`
	Path            string            `json:"path,omitempty"`
	Format          string            `json:"format"`
	Size            int64             `json:"size"`
	Checksum        string            `json:"checksum"`
	CreatedAt       time.Time         `json:"createdAt"`
	ExpiresAt       *time.Time        `json:"expiresAt,omitempty"`
	State           ArtifactState     `json:"state"`
	Verification    VerificationState `json:"verification"`
	ManifestVersion string            `json:"manifestVersion"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	Locked          bool              `json:"locked"`
	LockOwner       string            `json:"-"`
	LockAcquiredAt  *time.Time        `json:"-"`
}

type Policy struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Source         Source    `json:"source"`
	StorageID      string    `json:"storageId"`
	Schedule       string    `json:"schedule"`
	Cron           string    `json:"cron,omitempty"`
	RetentionCount int       `json:"retentionCount"`
	MaxAgeDays     int       `json:"maxAgeDays"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type Verification struct {
	ID         string            `json:"id"`
	ArtifactID string            `json:"artifactId"`
	State      VerificationState `json:"state"`
	Checksum   string            `json:"checksum"`
	VerifiedAt *time.Time        `json:"verifiedAt,omitempty"`
	Error      string            `json:"error,omitempty"`
}

type RestorePlan struct {
	ID                   string     `json:"id"`
	ArtifactID           string     `json:"artifactId"`
	TargetPath           string     `json:"targetPath"`
	TargetDatabase       string     `json:"targetDatabase,omitempty"`
	SourceKind           SourceKind `json:"sourceKind"`
	Steps                []string   `json:"steps"`
	Conflicts            []string   `json:"conflicts"`
	Warnings             []string   `json:"warnings"`
	RequiresConfirm      bool       `json:"requiresConfirm"`
	RequiresSafetyBackup bool       `json:"requiresSafetyBackup"`
	CanExecute           bool       `json:"canExecute"`
	Cancellable          bool       `json:"cancellable"`
}

type RestoreJob struct {
	ID                         string            `json:"id"`
	UserID                     string            `json:"-"`
	ArtifactID                 string            `json:"artifactId"`
	SafetyArtifactID           string            `json:"safetyArtifactId,omitempty"`
	TaskID                     string            `json:"taskId,omitempty"`
	RollbackTaskID             string            `json:"rollbackTaskId,omitempty"`
	PlanID                     string            `json:"planId"`
	TargetPath                 string            `json:"targetPath"`
	TargetDatabase             string            `json:"targetDatabase,omitempty"`
	PreState                   map[string]string `json:"preState,omitempty"`
	State                      RestoreState      `json:"state"`
	Phase                      string            `json:"phase,omitempty"`
	Checkpoint                 Checkpoint        `json:"checkpoint,omitempty"`
	CompletedSteps             []string          `json:"completedSteps,omitempty"`
	CurrentStep                string            `json:"currentStep,omitempty"`
	LastSuccessfulCheckpoint   Checkpoint        `json:"lastSuccessfulCheckpoint,omitempty"`
	Progress                   int               `json:"progress"`
	Cancellable                bool              `json:"cancellable"`
	Error                      string            `json:"error,omitempty"`
	SafeMessage                string            `json:"safeMessage,omitempty"`
	FailureCode                string            `json:"failureCode,omitempty"`
	FailureStage               string            `json:"failureStage,omitempty"`
	FailureCategory            FailureCategory   `json:"failureCategory,omitempty"`
	Retryable                  bool              `json:"retryable"`
	RollbackAvailable          bool              `json:"rollbackAvailable"`
	ManualInterventionRequired bool              `json:"manualInterventionRequired"`
	RecoveryAction             RecoveryAction    `json:"recoveryAction,omitempty"`
	Attempt                    int               `json:"attempt"`
	RetryOf                    string            `json:"retryOf,omitempty"`
	Force                      bool              `json:"-"`
	IdempotencyKey             string            `json:"-"`
	CreatedAt                  time.Time         `json:"createdAt"`
	UpdatedAt                  time.Time         `json:"updatedAt"`
}

type RestoreVerification struct {
	RestoreJobID string            `json:"restoreJobId"`
	State        VerificationState `json:"state"`
	Detail       string            `json:"detail,omitempty"`
	VerifiedAt   *time.Time        `json:"verifiedAt,omitempty"`
}

type ArtifactFilter struct {
	HostID string
	Kind   SourceKind
	State  ArtifactState
	Limit  int
	Offset int
}

// BackupPlan is the backend-owned execution plan shown before a destructive
// or resource-intensive backup operation.  It is intentionally a value object
// rather than a client-supplied approval token; CreateBackup recomputes the
// checks before it writes an artifact.
type BackupPlan struct {
	ID              string              `json:"id"`
	Source          Source              `json:"source"`
	StorageID       string              `json:"storageId"`
	Status          PreflightStatus     `json:"status"`
	Checks          []map[string]string `json:"checks"`
	Steps           []string            `json:"steps"`
	Warnings        []string            `json:"warnings"`
	RequiresConfirm bool                `json:"requiresConfirm"`
	CanExecute      bool                `json:"canExecute"`
	Cancellable     bool                `json:"cancellable"`
	CreatedAt       time.Time           `json:"createdAt"`
}

// BackupJob keeps the domain vocabulary explicit while Task Center remains
// the persisted lifecycle and polling source for actual execution.
type BackupJob struct {
	ID                       string          `json:"id"`
	UserID                   string          `json:"-"`
	PlanID                   string          `json:"planId"`
	ArtifactID               string          `json:"artifactId,omitempty"`
	TaskID                   string          `json:"taskId,omitempty"`
	StorageID                string          `json:"storageId"`
	PolicyID                 string          `json:"policyId,omitempty"`
	Source                   Source          `json:"source"`
	State                    ArtifactState   `json:"state"`
	Phase                    string          `json:"phase,omitempty"`
	Checkpoint               Checkpoint      `json:"checkpoint,omitempty"`
	LastSuccessfulCheckpoint Checkpoint      `json:"lastSuccessfulCheckpoint,omitempty"`
	Progress                 int             `json:"progress"`
	Error                    string          `json:"error,omitempty"`
	SafeMessage              string          `json:"safeMessage,omitempty"`
	FailureCode              string          `json:"failureCode,omitempty"`
	FailureStage             string          `json:"failureStage,omitempty"`
	FailureCategory          FailureCategory `json:"failureCategory,omitempty"`
	Retryable                bool            `json:"retryable"`
	Attempt                  int             `json:"attempt"`
	RetryOf                  string          `json:"retryOf,omitempty"`
	Cancellable              bool            `json:"cancellable"`
	CleanupWarning           string          `json:"cleanupWarning,omitempty"`
	IdempotencyKey           string          `json:"-"`
	CreatedAt                time.Time       `json:"createdAt"`
	UpdatedAt                time.Time       `json:"updatedAt"`
}

// CanTransition guards the artifact lifecycle. Retry always creates a new
// BackupJob/Artifact attempt; it never moves a failed artifact back to running.
func CanTransition(from, to ArtifactState) bool {
	if from == to {
		return true
	}
	switch from {
	case ArtifactPending:
		return to == ArtifactPreparing || to == ArtifactFailed || to == ArtifactCancelling || to == ArtifactCancelled || to == ArtifactInterrupted
	case ArtifactPreparing:
		return to == ArtifactRunning || to == ArtifactCancelling || to == ArtifactFailed || to == ArtifactCancelled || to == ArtifactInterrupted
	case ArtifactRunning:
		return to == ArtifactUploading || to == ArtifactVerifying || to == ArtifactCancelling || to == ArtifactFailed || to == ArtifactCancelled || to == ArtifactInterrupted
	case ArtifactUploading:
		return to == ArtifactVerifying || to == ArtifactCancelling || to == ArtifactFailed || to == ArtifactCancelled || to == ArtifactInterrupted
	case ArtifactVerifying:
		return to == ArtifactSucceeded || to == ArtifactFailed || to == ArtifactCancelling || to == ArtifactCancelled || to == ArtifactInterrupted
	case ArtifactCancelling:
		return to == ArtifactCancelled || to == ArtifactFailed || to == ArtifactInterrupted
	case ArtifactSucceeded:
		return to == ArtifactExpired || to == ArtifactDeleting
	case ArtifactExpired:
		return to == ArtifactDeleting
	default:
		return false
	}
}

// CanRestoreTransition is the explicit restore state machine guard. In
// particular, a failed restore cannot be presented as succeeded, and a
// rollback failure must end in manual intervention.
func CanRestoreTransition(from, to RestoreState) bool {
	if from == to {
		return true
	}
	switch from {
	case RestorePending:
		return to == RestorePreparing || to == RestoreCancelling || to == RestoreCancelled || to == RestoreInterrupted || to == RestoreFailed
	case RestorePreparing:
		return to == RestoreBackingUpCurrent || to == RestoreRestoring || to == RestoreCancelling || to == RestoreCancelled || to == RestoreInterrupted || to == RestoreFailed
	case RestoreBackingUpCurrent:
		return to == RestoreRestoring || to == RestoreCancelling || to == RestoreCancelled || to == RestoreInterrupted || to == RestoreFailed
	case RestoreRestoring:
		return to == RestoreVerifying || to == RestoreRollingBack || to == RestoreCancelling || to == RestoreCancelled || to == RestoreInterrupted || to == RestorePartialFailed || to == RestoreFailed || to == RestoreManualIntervention
	case RestoreVerifying:
		return to == RestoreSucceeded || to == RestoreRollingBack || to == RestorePartialFailed || to == RestoreFailed || to == RestoreManualIntervention || to == RestoreInterrupted
	case RestoreCancelling:
		return to == RestoreCancelled || to == RestoreInterrupted || to == RestoreFailed
	case RestoreRollingBack:
		return to == RestoreRolledBack || to == RestoreManualIntervention || to == RestoreInterrupted || to == RestoreFailed
	case RestorePartialFailed:
		return to == RestoreRollingBack || to == RestoreManualIntervention || to == RestoreFailed
	default:
		return false
	}
}

type CreateRequest struct {
	Source         Source `json:"source"`
	PlanID         string `json:"planId,omitempty"`
	PolicyID       string `json:"policyId,omitempty"`
	StorageID      string `json:"storageId,omitempty"`
	Confirm        bool   `json:"confirm"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Attempt        int    `json:"-"`
	RetryOf        string `json:"-"`
	ParentTaskID   string `json:"-"`
	// ExpiresAt comes from the policy that started this backup.
	ExpiresAt *time.Time `json:"-"`
	// Metadata is added to the artifact's own (a restore's safety backup
	// names its restore, BK-01).
	Metadata map[string]string `json:"-"`
}

type PreflightRequest struct {
	Source    Source `json:"source"`
	StorageID string `json:"storageId,omitempty"`
}

type RestoreRequest struct {
	TargetPath        string `json:"targetPath"`
	TargetDatabase    string `json:"targetDatabase,omitempty"`
	Confirm           bool   `json:"confirm"`
	Force             bool   `json:"force"`
	SafetyBackupReady bool   `json:"safetyBackupReady"`
	IdempotencyKey    string `json:"idempotencyKey,omitempty"`
	Attempt           int    `json:"-"`
	RetryOf           string `json:"-"`
	ParentTaskID      string `json:"-"`
}

func (s Source) Validate() error {
	if strings.TrimSpace(s.Name) == "" || len(s.Name) > 160 {
		return ErrInvalid
	}
	switch s.Kind {
	case SourcePanel, SourceFiles:
		if strings.TrimSpace(s.Path) == "" {
			return ErrInvalid
		}
	case SourceDatabase:
		if strings.TrimSpace(s.Engine) == "" || strings.TrimSpace(s.Database) == "" {
			return ErrInvalid
		}
		engine := strings.ToLower(strings.TrimSpace(s.Engine))
		if engine != "mysql" && engine != "mariadb" && engine != "postgres" && engine != "postgresql" {
			return ErrInvalid
		}
		if s.Port < 0 || s.Port > 65535 {
			return ErrInvalid
		}
	case SourceApplication:
		if strings.TrimSpace(s.ApplicationInstanceID) == "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if len(s.Includes) > 100 || len(s.Excludes) > 100 {
		return ErrInvalid
	}
	for _, pattern := range append(append([]string{}, s.Includes...), s.Excludes...) {
		pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
		if pattern == "" || strings.ContainsRune(pattern, '\x00') || strings.HasPrefix(pattern, "/") || filepath.VolumeName(filepath.FromSlash(pattern)) != "" {
			return ErrInvalid
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(pattern)))
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return ErrInvalid
		}
	}
	return nil
}

func (p Policy) Validate() error {
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || p.StorageID == "" || p.RetentionCount < 1 || p.RetentionCount > 365 || p.MaxAgeDays < 0 || p.MaxAgeDays > 3650 {
		return ErrInvalid
	}
	if p.Schedule != "manual" && p.Schedule != "daily" && p.Schedule != "weekly" && p.Schedule != "cron" {
		return ErrInvalid
	}
	if p.Schedule == "cron" && strings.TrimSpace(p.Cron) == "" {
		return ErrInvalid
	}
	if p.Schedule == "cron" && !validCron(p.Cron) {
		return ErrInvalid
	}
	return p.Source.Validate()
}

// PolicyDue evaluates the deliberately small scheduler contract used by the
// in-process scheduler. All schedule evaluation is in UTC and cron accepts
// five fields with *, lists, ranges and step expressions.
func PolicyDue(p Policy, now time.Time) bool {
	if !p.Enabled {
		return false
	}
	now = now.In(policyZone)
	switch p.Schedule {
	case "daily":
		return now.Hour() == policyHour
	case "weekly":
		return now.Hour() == policyHour && now.Weekday() == time.Monday
	case "cron":
		fields := strings.Fields(p.Cron)
		if len(fields) != 5 {
			return false
		}
		return cronFieldMatches(fields[0], now.Minute(), 0, 59) &&
			cronFieldMatches(fields[1], now.Hour(), 0, 23) &&
			cronFieldMatches(fields[2], now.Day(), 1, 31) &&
			cronFieldMatches(fields[3], int(now.Month()), 1, 12) &&
			cronFieldMatches(fields[4], int(now.Weekday()), 0, 7)
	default:
		return false
	}
}

// NextPolicyRun returns the next minute at which the shared scheduler should
// consider the policy. Manual policies deliberately have no next run.
func NextPolicyRun(p Policy, now time.Time) *time.Time {
	if !p.Enabled || p.Schedule == "manual" {
		return nil
	}
	candidate := now.In(policyZone).Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 366*24*60; i++ {
		if PolicyDue(p, candidate) {
			return &candidate
		}
		candidate = candidate.Add(time.Minute)
	}
	return nil
}

func validCron(value string) bool {
	fields := strings.Fields(value)
	if len(fields) != 5 {
		return false
	}
	limits := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for index, field := range fields {
		if !cronFieldValid(field, limits[index][0], limits[index][1]) {
			return false
		}
	}
	return true
}

func cronFieldValid(value string, minimum, maximum int) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	for _, part := range strings.Split(value, ",") {
		if strings.TrimSpace(part) == "" {
			return false
		}
		base := part
		step := 1
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 {
				return false
			}
			base = pieces[0]
			parsed, err := strconv.Atoi(pieces[1])
			if err != nil || parsed < 1 || parsed > maximum-minimum+1 {
				return false
			}
			step = parsed
		}
		if base == "*" {
			_ = step
			continue
		}
		bounds := strings.Split(base, "-")
		if len(bounds) > 2 {
			return false
		}
		start, err := strconv.Atoi(bounds[0])
		if err != nil || start < minimum || start > maximum {
			return false
		}
		end := start
		if len(bounds) == 2 {
			end, err = strconv.Atoi(bounds[1])
			if err != nil || end < start || end > maximum {
				return false
			}
		} else if strings.Contains(part, "/") {
			end = maximum
		}
		if (end-start)/step < 0 {
			return false
		}
	}
	return true
}

func cronFieldMatches(value string, target, minimum, maximum int) bool {
	for _, part := range strings.Split(value, ",") {
		base := part
		step := 1
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 {
				continue
			}
			base = pieces[0]
			step, _ = strconv.Atoi(pieces[1])
		}
		start, end := minimum, maximum
		if base != "*" {
			bounds := strings.Split(base, "-")
			start, _ = strconv.Atoi(bounds[0])
			end = start
			if len(bounds) == 2 {
				end, _ = strconv.Atoi(bounds[1])
			} else if strings.Contains(part, "/") {
				end = maximum
			}
		}
		if target >= start && target <= end && (target-start)%step == 0 {
			return true
		}
	}
	return false
}

func validTargetPath(value string) bool {
	clean := filepath.Clean(strings.TrimSpace(value))
	return clean != "." && filepath.IsAbs(clean) && !strings.Contains(clean, "..")
}

func validDatabaseIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char == '_' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func normalizeName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.NewReplacer("/", "-", "\\", "-", "\x00", "").Replace(value)
	return fmt.Sprintf("%.160s", value)
}
