package web

import (
	"encoding/json"

	"github.com/dapenginfo/server-panel-v4/internal/changelog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// desktopClientFiles are what the Windows client's download link and updater
// fetch. They are public like the Agent artifacts: the client checks an update
// against a signature only the release machine can make, not against where it
// came from.
var desktopClientFiles = map[string]struct {
	contentType string
	attachment  bool
}{
	"ServerPanel.exe":      {"application/vnd.microsoft.portable-executable", true},
	"update.json":          {"application/json; charset=utf-8", false},
	"ServerPanel-beta.exe": {"application/vnd.microsoft.portable-executable", true},
	"update-beta.json":     {"application/json; charset=utf-8", false},
	// The QEMU pack the lab installs (its checksum is fixed in the client) and
	// the offline package: the client with that pack beside it.
	"qemu-win64.zip":          {"application/zip", true},
	"ServerPanel-offline.zip": {"application/zip", true},
}

// MinDesktopClient is the oldest Windows client this panel works with
// (/desktop/compat.json). A client older than this updates without asking
// first. Raise it when the panel changes in a way older clients break on.
const MinDesktopClient = "2.0.380"

func (s *Server) desktopClientArtifact(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(request.URL.Path, "/desktop/")
	if name == "compat.json" {
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-cache")
		_ = json.NewEncoder(writer).Encode(map[string]string{"minClient": MinDesktopClient})
		return
	}
	if name == "changelog.json" {
		// Built in, so it always matches the panel that serves it.
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-cache")
		_, _ = writer.Write(changelog.JSON())
		return
	}
	file, ok := desktopClientFiles[name]
	if !ok {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	path := filepath.Join(releaseRoot(), "desktop", name)
	if _, err := os.Stat(path); err != nil {
		writeAPIError(writer, http.StatusNotFound, "the desktop client is not part of this release")
		return
	}
	writer.Header().Set("Content-Type", file.contentType)
	writer.Header().Set("Cache-Control", "no-store")
	if file.attachment {
		writer.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		if digest := artifactSHA256(path); digest != "" {
			writer.Header().Set("X-Checksum-Sha256", digest)
		}
	}
	http.ServeFile(writer, request, path)
}
