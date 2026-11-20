package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type FileDownloadFunc func(context.Context, hosts.User, string, string, string) (int64, string, error)

// FileDownloadHandler stages a verified remote file on disk, then lets the
// browser's native download manager stream the HTTP body. No JS Blob, Base64
// accumulation or secure-context-only filesystem API is required. Two slots
// bound staging disk demand to 512 MiB with the existing 256 MiB protocol cap.
// Completion of a browser save is intentionally not reported as a UI success.
type FileDownloadHandler struct {
	Download FileDownloadFunc
	TempDir  string
	slots    chan struct{}
	tickets  downloadTickets
}

func NewFileDownloadHandler(download FileDownloadFunc) *FileDownloadHandler {
	return &FileDownloadHandler{Download: download, slots: make(chan struct{}, 2)}
}

func (h *FileDownloadHandler) Serve(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Download == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "download capacity is busy; retry after existing downloads finish"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Hour)
	defer cancel()
	root := h.TempDir
	if root == "" {
		root = os.TempDir()
	}
	if !downloadSpaceAvailable(root) {
		c.JSON(http.StatusInsufficientStorage, gin.H{"error": "download needs 640 MiB of staging capacity including concurrency and safety reserve"})
		return
	}
	file, err := os.CreateTemp(h.TempDir, "panel-file-download-*")
	if err != nil {
		c.JSON(http.StatusInsufficientStorage, gin.H{"error": "download staging space is unavailable"})
		return
	}
	defer os.Remove(file.Name())
	if err = file.Close(); err != nil {
		attachCause(c, err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	size, checksum, err := h.Download(ctx, actor, c.Param("hostId"), c.Query("path"), file.Name())
	if errors.Is(err, fileaccess.ErrSensitive) || errors.Is(err, fileaccess.ErrForbidden) {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, hosts.ErrDenied) {
			status = http.StatusForbidden
		}
		c.JSON(status, gin.H{"error": "download preparation failed; check access, path, connection and available staging space"})
		return
	}
	if size < 0 || size > 256<<20 || len(checksum) != 64 {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	h.serveStaged(c, file.Name(), c.Query("path"), size, checksum)
}

// serveStaged checks a staged file once more and sends it.
func (h *FileDownloadHandler) serveStaged(c *gin.Context, name, remote string, size int64, checksum string) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Hour)
	defer cancel()
	reader, err := os.Open(name)
	if err != nil {
		attachCause(c, err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	defer reader.Close()
	info, err := reader.Stat()
	if err != nil || info.Size() != size {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	digest := sha256.New()
	if _, err = io.CopyBuffer(digest, reader, make([]byte, 64<<10)); err != nil || hex.EncodeToString(digest.Sum(nil)) != checksum {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	if _, err = reader.Seek(0, io.SeekStart); err != nil {
		attachCause(c, err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(strings.ReplaceAll(remote, "\\", "/"))}))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-SHA256", checksum)
	c.Header("ETag", `"`+checksum+`"`)
	c.Header("X-Content-Type-Options", "nosniff")
	// Panel deliberately has no global WriteTimeout for WebSockets. Bound this
	// native download separately so a stalled consumer cannot retain a slot
	// and staging file forever. The transport closes on client disconnect.
	if err = server.SetResponseWriteDeadline(c.Request, time.Now().Add(5*time.Minute)); err != nil {
		c.Header("Content-Disposition", "")
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	defer server.SetResponseWriteDeadline(c.Request, time.Time{})
	hardDeadline, _ := ctx.Deadline()
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, &downloadDeadlineReader{
		ReadSeeker: reader, now: time.Now, until: hardDeadline,
		set: func(deadline time.Time) error { return server.SetResponseWriteDeadline(c.Request, deadline) },
	})
}

// An active slow download renews its idle-write budget instead of being cut
// off at a fixed five-minute wall time. Two-hour lifetime and slot/disk caps
// remain bounded; a stalled write still expires without another Read call.
type downloadDeadlineReader struct {
	io.ReadSeeker
	now   func() time.Time
	until time.Time
	set   func(time.Time) error
}

func (r *downloadDeadlineReader) Read(p []byte) (int, error) {
	now := r.now()
	if !now.Before(r.until) {
		return 0, context.DeadlineExceeded
	}
	deadline := now.Add(5 * time.Minute)
	if deadline.After(r.until) {
		deadline = r.until
	}
	if err := r.set(deadline); err != nil {
		return 0, err
	}
	return r.ReadSeeker.Read(p)
}
