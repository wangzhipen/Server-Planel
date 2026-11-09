package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Backdrop photos a person uploads for a theme set (Settings → Panel theme).
// The choice of photo lives in the browser's preferences like the rest of the
// look; the picture itself lives here so the sign-in page and the client can
// show it too. The sign-in page has no session, so reading one is public: an
// ID is 128 random bits and lists nothing.

const (
	backdropPhotoPath    = "/backdrop-photos/"
	backdropPhotoMax     = 6 << 20
	backdropPhotosKept   = 12
	backdropPhotosSchema = `CREATE TABLE IF NOT EXISTS backdrop_photos (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, content_type TEXT NOT NULL, data TEXT NOT NULL, created_at TEXT NOT NULL)`
)

var backdropPhotoID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type backdropPhoto struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
}

func backdropPhotoTable(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, backdropPhotosSchema)
	return err
}

// backdropPhotoType names the picture by its first bytes; only the formats a
// browser draws as a background are taken.
func backdropPhotoType(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) > 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return "image/avif"
	}
	return ""
}

// backdropPhotos serves /backdrop-photos/: GET <id> reads one picture, GET
// lists the signed-in person's own, POST adds one (the body is the image) and
// DELETE <id> removes one of theirs.
func (s *Server) backdropPhotos(writer http.ResponseWriter, request *http.Request) {
	db := s.services.Database
	if db == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	ctx := request.Context()
	if err := backdropPhotoTable(ctx, db); err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "backdrop photos are unavailable")
		return
	}
	id := strings.TrimPrefix(request.URL.Path, backdropPhotoPath)
	if request.Method == http.MethodGet && id != "" {
		s.backdropPhotoRead(writer, request, db, id)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodPost && request.Method != http.MethodDelete {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(ctx, cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if request.Method != http.MethodGet {
		// Same-origin requests only: the session cookie alone is not enough.
		origin := request.Header.Get("Origin")
		if origin == "" {
			origin = request.Header.Get("Referer")
		}
		if parsed, err := url.Parse(origin); origin == "" || err != nil || parsed.Host != request.Host {
			writeAPIError(writer, http.StatusForbidden, "cross-origin request refused")
			return
		}
	}
	writer.Header().Set("Cache-Control", "no-store")
	switch request.Method {
	case http.MethodGet:
		photos, err := listBackdropPhotos(ctx, db, user.ID)
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "could not list backdrop photos")
			return
		}
		writeBackdropJSON(writer, map[string]any{"success": true, "photos": photos})
	case http.MethodPost:
		data, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, backdropPhotoMax+1))
		if err != nil || len(data) > backdropPhotoMax {
			writeAPIError(writer, http.StatusRequestEntityTooLarge, "the photo is larger than 6 MB")
			return
		}
		kind := backdropPhotoType(data)
		if kind == "" {
			writeAPIError(writer, http.StatusUnsupportedMediaType, "only JPEG, PNG, WebP or AVIF photos can be used")
			return
		}
		photo, err := addBackdropPhoto(ctx, db, user.ID, kind, data)
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "could not save the photo")
			return
		}
		writeBackdropJSON(writer, map[string]any{"success": true, "photo": photo})
	case http.MethodDelete:
		if !backdropPhotoID.MatchString(id) {
			writeAPIError(writer, http.StatusNotFound, "no such photo")
			return
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM backdrop_photos WHERE id=? AND user_id=?`, id, user.ID); err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "could not remove the photo")
			return
		}
		writeBackdropJSON(writer, map[string]any{"success": true})
	}
}

func (s *Server) backdropPhotoRead(writer http.ResponseWriter, request *http.Request, db *sql.DB, id string) {
	if !backdropPhotoID.MatchString(id) {
		http.NotFound(writer, request)
		return
	}
	var kind, encoded string
	err := db.QueryRowContext(request.Context(), `SELECT content_type, data FROM backdrop_photos WHERE id=?`, id).Scan(&kind, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(writer, request)
		return
	}
	data, decodeErr := base64.StdEncoding.DecodeString(encoded)
	if err != nil || decodeErr != nil {
		http.Error(writer, "photo unavailable", http.StatusInternalServerError)
		return
	}
	// A photo never changes under its ID.
	writer.Header().Set("Content-Type", kind)
	writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Content-Security-Policy", "default-src 'none'")
	_, _ = writer.Write(data)
}

func listBackdropPhotos(ctx context.Context, db *sql.DB, userID string) ([]backdropPhoto, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, created_at FROM backdrop_photos WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	photos := []backdropPhoto{}
	for rows.Next() {
		var id, created string
		if err := rows.Scan(&id, &created); err != nil {
			return nil, err
		}
		at, _ := time.Parse(time.RFC3339Nano, created)
		photos = append(photos, backdropPhoto{ID: id, URL: backdropPhotoPath + id, CreatedAt: at})
	}
	return photos, rows.Err()
}

// addBackdropPhoto stores a picture and keeps the person's newest few.
func addBackdropPhoto(ctx context.Context, db *sql.DB, userID, kind string, data []byte) (backdropPhoto, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return backdropPhoto{}, err
	}
	now := time.Now().UTC()
	photo := backdropPhoto{ID: hex.EncodeToString(raw), CreatedAt: now}
	photo.URL = backdropPhotoPath + photo.ID
	if _, err := db.ExecContext(ctx, `INSERT INTO backdrop_photos (id, user_id, content_type, data, created_at) VALUES (?,?,?,?,?)`,
		photo.ID, userID, kind, base64.StdEncoding.EncodeToString(data), now.Format(time.RFC3339Nano)); err != nil {
		return backdropPhoto{}, err
	}
	photos, err := listBackdropPhotos(ctx, db, userID)
	if err != nil {
		return photo, nil
	}
	for _, old := range photos[min(len(photos), backdropPhotosKept):] {
		_, _ = db.ExecContext(ctx, `DELETE FROM backdrop_photos WHERE id=? AND user_id=?`, old.ID, userID)
	}
	return photo, nil
}

func writeBackdropJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(value)
}
