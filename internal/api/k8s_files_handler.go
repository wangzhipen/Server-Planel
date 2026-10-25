package api

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

func fileTargetFromQuery(c *gin.Context) k8s.FileTarget {
	return k8s.FileTarget{Namespace: c.Query("namespace"), Pod: c.Query("pod"), Container: c.Query("container"), Path: c.DefaultQuery("path", "/")}
}

// Files lists a directory in a container.
func (h *K8sHandler) Files(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	target := fileTargetFromQuery(c)
	entries, err := h.service.ListFiles(c.Request.Context(), actor, c.Param("clusterId"), target)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "path": path.Clean(target.Path), "entries": entries})
}

// FileDownload streams a file, or a directory as .tar. The headers go out
// with the first bytes, so an error found before that is still a JSON reply.
func (h *K8sHandler) FileDownload(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	target := fileTargetFromQuery(c)
	name := path.Base(path.Clean(target.Path))
	if c.Query("dir") == "1" {
		name += ".tar"
	}
	out := &lazyAttachment{c: c, name: name}
	err := h.service.DownloadFile(c.Request.Context(), actor, c.Param("clusterId"), target, out)
	if err != nil && !out.started {
		writeK8sError(c, err)
		return
	}
	if !out.started {
		out.start()
	}
}

type lazyAttachment struct {
	c       *gin.Context
	name    string
	started bool
}

func (w *lazyAttachment) start() {
	w.started = true
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || strings.ContainsRune(`"\/`, r) {
			return '_'
		}
		return r
	}, w.name)
	w.c.Header("Content-Type", "application/octet-stream")
	w.c.Header("Content-Disposition", `attachment; filename="`+ascii+`"; filename*=UTF-8''`+url.PathEscape(w.name))
	w.c.Status(http.StatusOK)
}

func (w *lazyAttachment) Write(data []byte) (int, error) {
	// The exec stream opens with an empty frame on each channel: only real
	// bytes commit the response, so a missing file still gets its error.
	if len(data) == 0 {
		return 0, nil
	}
	if !w.started {
		w.start()
	}
	return w.c.Writer.Write(data)
}

// FileUpload writes the request body to a path in a container.
func (h *K8sHandler) FileUpload(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	size := c.Request.ContentLength
	if size < 0 {
		c.JSON(http.StatusLengthRequired, gin.H{"success": false, "message": "the upload needs a Content-Length"})
		return
	}
	if size > k8s.MaxUpload {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false, "message": "the file is too large"})
		return
	}
	if err := h.service.UploadFile(c.Request.Context(), actor, c.Param("clusterId"), fileTargetFromQuery(c), size, c.Request.Body); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// FileDelete removes a file or directory in a container.
func (h *K8sHandler) FileDelete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sFileTarget
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	target := k8s.FileTarget{Namespace: input.Namespace, Pod: input.Pod, Container: input.Container, Path: input.Path}
	if err := h.service.DeleteFile(c.Request.Context(), actor, c.Param("clusterId"), target); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
