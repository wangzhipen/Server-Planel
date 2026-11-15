package api

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// A slow host can take many minutes to deliver a file. Holding one silent HTTP
// response open that long is cut by proxies and NAT along the way, so a client
// that can poll asks the panel to prepare the file, watches it arrive, and only
// then fetches it. The staged file and its slot are bounded by these limits.
const (
	downloadTicketPrepareLimit = 2 * time.Hour
	downloadTicketKeepReady    = 10 * time.Minute
	downloadTicketKeepFailed   = 2 * time.Minute
)

// A client that stops asking is gone, and the file it wanted would keep taking
// the host's connection for nothing. Variables so tests need not wait.
var (
	downloadTicketLease      = 5 * time.Minute
	downloadTicketLeaseCheck = 30 * time.Second
)

type downloadTicket struct {
	id     string
	owner  string
	hostID string
	remote string
	file   string
	cancel context.CancelFunc
	expiry *time.Timer

	lastAsked time.Time
	state     string // preparing, ready or failed
	size      int64
	checksum  string
	status    int
	message   string
}

type downloadTickets struct {
	mu    sync.Mutex
	items map[string]*downloadTicket
	swept sync.Once
}

// sweepOldStaging removes what a restart left behind: no ticket can name it now.
func (h *FileDownloadHandler) sweepOldStaging(root string) {
	matches, err := filepath.Glob(filepath.Join(root, "panel-file-download-*"))
	if err != nil {
		return
	}
	for _, match := range matches {
		if info, statErr := os.Stat(match); statErr == nil && time.Since(info.ModTime()) > downloadTicketPrepareLimit+downloadTicketKeepReady {
			_ = os.Remove(match)
		}
	}
}

func (h *FileDownloadHandler) ticketFor(c *gin.Context) (*downloadTicket, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return nil, false
	}
	h.tickets.mu.Lock()
	ticket := h.tickets.items[c.Param("ticket")]
	h.tickets.mu.Unlock()
	if ticket == nil || ticket.owner != actor.ID || ticket.hostID != c.Param("hostId") {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "download ticket not found; it expired or the panel restarted"})
		return nil, false
	}
	return ticket, true
}

// dropTicket ends a ticket whatever its state, once.
func (h *FileDownloadHandler) dropTicket(ticket *downloadTicket) {
	h.tickets.mu.Lock()
	_, present := h.tickets.items[ticket.id]
	delete(h.tickets.items, ticket.id)
	if present && ticket.expiry != nil {
		ticket.expiry.Stop()
	}
	// While preparing, the goroutine still owns the file and the slot.
	settled := ticket.state != "preparing"
	h.tickets.mu.Unlock()
	if !present {
		return
	}
	ticket.cancel()
	if settled {
		h.releaseTicket(ticket)
	}
}

// watchTicketLease drops a ticket nobody has asked about for too long.
func (h *FileDownloadHandler) watchTicketLease(ctx context.Context, ticket *downloadTicket) {
	check := time.NewTicker(downloadTicketLeaseCheck)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-check.C:
		}
		h.tickets.mu.Lock()
		preparing, abandoned := ticket.state == "preparing", time.Since(ticket.lastAsked) > downloadTicketLease
		h.tickets.mu.Unlock()
		if !preparing {
			return
		}
		if abandoned {
			log.Printf("file download on %s abandoned by its client, cancelling", ticket.hostID)
			h.dropTicket(ticket)
			return
		}
	}
}

func (h *FileDownloadHandler) releaseTicket(ticket *downloadTicket) {
	_ = os.Remove(ticket.file)
	<-h.slots
}

// CreateTicket starts staging a file and answers at once.
func (h *FileDownloadHandler) CreateTicket(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "a file path is required"})
		return
	}
	if h.Download == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	root := h.TempDir
	if root == "" {
		root = os.TempDir()
	}
	h.tickets.swept.Do(func() { h.sweepOldStaging(root) })
	select {
	case h.slots <- struct{}{}:
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "download capacity is busy; retry after existing downloads finish"})
		return
	}
	if !downloadSpaceAvailable(root) {
		<-h.slots
		c.JSON(http.StatusInsufficientStorage, gin.H{"success": false, "message": "download needs 640 MiB of staging capacity including concurrency and safety reserve"})
		return
	}
	file, err := os.CreateTemp(root, "panel-file-download-*")
	if err != nil {
		<-h.slots
		c.JSON(http.StatusInsufficientStorage, gin.H{"success": false, "message": "download staging space is unavailable"})
		return
	}
	_ = file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), downloadTicketPrepareLimit)
	ticket := &downloadTicket{id: uuid.NewString(), owner: actor.ID, hostID: c.Param("hostId"), remote: input.Path, file: file.Name(), cancel: cancel, state: "preparing", lastAsked: time.Now()}
	h.tickets.mu.Lock()
	if h.tickets.items == nil {
		h.tickets.items = map[string]*downloadTicket{}
	}
	h.tickets.items[ticket.id] = ticket
	h.tickets.mu.Unlock()
	go h.prepareTicket(ctx, actor, ticket)
	go h.watchTicketLease(ctx, ticket)
	c.JSON(http.StatusOK, gin.H{"success": true, "ticket": ticket.id})
}

func (h *FileDownloadHandler) prepareTicket(ctx context.Context, actor hosts.User, ticket *downloadTicket) {
	size, checksum, err := h.Download(ctx, actor, ticket.hostID, ticket.remote, ticket.file)
	if err == nil && (size < 0 || size > 256<<20 || len(checksum) != 64) {
		err = errors.New("file download result is invalid")
	}
	if err != nil && ctx.Err() == nil {
		logctx.Error(logctx.With(ctx, logctx.Fields{Host: ticket.hostID}), "file download failed", "error", err)
	}
	h.tickets.mu.Lock()
	defer h.tickets.mu.Unlock()
	if err == nil {
		ticket.state, ticket.size, ticket.checksum = "ready", size, checksum
	} else {
		ticket.state, ticket.status, ticket.message = "failed", http.StatusBadGateway, "download preparation failed; check access, path, connection and available staging space"
		if errors.Is(err, hosts.ErrDenied) {
			ticket.status = http.StatusForbidden
		}
		if errors.Is(err, fileaccess.ErrSensitive) || errors.Is(err, fileaccess.ErrForbidden) {
			ticket.status, ticket.message = http.StatusForbidden, err.Error()
		}
	}
	if h.tickets.items[ticket.id] == nil {
		// Cancelled while it was preparing: nobody will ask for it now.
		h.releaseTicket(ticket)
		return
	}
	keep := downloadTicketKeepReady
	if err != nil {
		keep = downloadTicketKeepFailed
		_ = os.Truncate(ticket.file, 0)
	}
	ticket.expiry = time.AfterFunc(keep, func() { h.dropTicket(ticket) })
}

// TicketStatus reports how much of the file has reached the panel.
func (h *FileDownloadHandler) TicketStatus(c *gin.Context) {
	ticket, ok := h.ticketFor(c)
	if !ok {
		return
	}
	h.tickets.mu.Lock()
	ticket.lastAsked = time.Now()
	state, size, status, message := ticket.state, ticket.size, ticket.status, ticket.message
	h.tickets.mu.Unlock()
	received := size
	if state == "preparing" {
		if info, err := os.Stat(ticket.file); err == nil {
			received = info.Size()
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "state": state, "received": received, "size": size, "status": status, "message": message})
}

// TicketContent sends a prepared file. It can be asked for again until the
// ticket is cancelled or expires, so a broken transfer does not cost the wait.
func (h *FileDownloadHandler) TicketContent(c *gin.Context) {
	ticket, ok := h.ticketFor(c)
	if !ok {
		return
	}
	h.tickets.mu.Lock()
	state, size, checksum := ticket.state, ticket.size, ticket.checksum
	if state == "ready" && ticket.expiry != nil {
		ticket.expiry.Reset(downloadTicketKeepReady)
	}
	h.tickets.mu.Unlock()
	if state != "ready" {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the file is not ready"})
		return
	}
	h.serveStaged(c, ticket.file, ticket.remote, size, checksum)
}

// DeleteTicket cancels a download, or frees the panel's copy after one finished.
func (h *FileDownloadHandler) DeleteTicket(c *gin.Context) {
	ticket, ok := h.ticketFor(c)
	if !ok {
		return
	}
	h.dropTicket(ticket)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RegisterRoutes puts the download routes on the host API.
func (h *FileDownloadHandler) RegisterRoutes(group gin.IRoutes) {
	group.GET("/hosts/:hostId/files/download", h.Serve)
	group.POST("/hosts/:hostId/files/download/tickets", h.CreateTicket)
	group.GET("/hosts/:hostId/files/download/tickets/:ticket", h.TicketStatus)
	group.DELETE("/hosts/:hostId/files/download/tickets/:ticket", h.DeleteTicket)
	group.GET("/hosts/:hostId/files/download/tickets/:ticket/content", h.TicketContent)
}
