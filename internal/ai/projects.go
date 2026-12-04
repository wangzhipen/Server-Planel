package ai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// A project is what the assistant made for a user: a named set of text files
// kept by the panel, so a page can be previewed, downloaded and deployed
// without passing through a chat message or a model's output limit. Projects
// belong to the user who asked for them.

const (
	maxProjectFileBytes  = 1 << 20
	maxProjectBytes      = 5 << 20
	maxProjectFiles      = 200
	maxProjectsPerUser   = 50
	maxProjectPathLength = 200
)

var (
	ErrProjectNotFound = errorText("project not found")
	projectNameClean   = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)
)

type ProjectFile struct {
	Path    string `json:"path"`
	Size    int    `json:"size"`
	Content string `json:"content,omitempty"`
}

type Project struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Title     string        `json:"title"`
	Size      int           `json:"size"`
	Files     []ProjectFile `json:"files"`
	CreatedAt string        `json:"createdAt"`
	UpdatedAt string        `json:"updatedAt"`
	// Pruned names the user's oldest projects that this write removed to
	// stay within maxProjectsPerUser, so the removal is never silent.
	Pruned []string `json:"pruned,omitempty"`
}

// ProjectChange is one edit of one file: whole content, an addition to the end
// of it, an exact replacement inside it, or its removal.
type ProjectChange struct {
	Path    string
	Content string
	Append  bool
	Old     string
	New     string
	Delete  bool
}

// CleanProjectPath checks a file's place in a project. Project paths end up on
// a host's disk, so nothing may lead out of the project.
func CleanProjectPath(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	clean := path.Clean(value)
	if value == "" || clean == "." || strings.HasPrefix(value, "/") || clean == ".." || strings.HasPrefix(clean, "../") || len(clean) > maxProjectPathLength || strings.Contains(clean, ":") {
		return "", fmt.Errorf("invalid file path %q: use a relative path such as index.html or src/app.js", value)
	}
	for _, char := range clean {
		if char < 0x20 || char == 0x7f || strings.ContainsRune(`*?"<>|$`+"`", char) {
			return "", fmt.Errorf("invalid file path %q", value)
		}
	}
	return clean, nil
}

func cleanProjectName(value string) string {
	name := strings.Trim(projectNameClean.ReplaceAllString(strings.TrimSpace(value), "-"), "-.")
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	return name
}

// ProjectApply creates the named project if it is new and applies the changes,
// all of them or none. It returns the project without file contents.
func (s *Service) ProjectApply(ctx context.Context, userID, name, title string, changes []ProjectChange) (Project, error) {
	if !s.extensions() {
		return Project{}, ErrUnavailable
	}
	name = cleanProjectName(name)
	if name == "" {
		return Project{}, errors.New("project name is required")
	}
	if len(changes) == 0 {
		return Project{}, errors.New("no files to write")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	var id string
	created := false
	err = tx.QueryRowContext(ctx, `SELECT id FROM ai_projects WHERE user_id=? AND name=?`, userID, name).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		buffer := make([]byte, 12)
		_, _ = rand.Read(buffer)
		id = "prj_" + hex.EncodeToString(buffer)
		if title == "" {
			title = name
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO ai_projects (id, user_id, name, title, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, id, userID, name, title, now, now); err != nil {
			return Project{}, err
		}
		created = true
	case err != nil:
		return Project{}, err
	case title != "":
		if _, err = tx.ExecContext(ctx, `UPDATE ai_projects SET title=? WHERE id=?`, title, id); err != nil {
			return Project{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE ai_projects SET updated_at=updated_at WHERE id=?`, id); err != nil {
		return Project{}, err
	}
	for _, change := range changes {
		if err := applyProjectChange(ctx, tx, id, change); err != nil {
			return Project{}, err
		}
	}
	var count, total int
	// OCTET_LENGTH counts UTF-8 bytes in PostgreSQL and the bundled SQLite.
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(OCTET_LENGTH(content)),0) FROM ai_project_files WHERE project_id=?`, id).Scan(&count, &total); err != nil {
		return Project{}, err
	}

	if count > maxProjectFiles {
		return Project{}, fmt.Errorf("a project can have at most %d files", maxProjectFiles)
	}
	if total > maxProjectBytes {
		return Project{}, fmt.Errorf("a project can be at most %d MiB", maxProjectBytes>>20)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ai_projects SET updated_at=? WHERE id=?`, now, id); err != nil {
		return Project{}, err
	}
	if err := tx.Commit(); err != nil {
		return Project{}, err
	}
	var pruned []string
	if created {
		pruned = s.pruneProjects(ctx, userID, id)
	}
	project, err := s.Project(ctx, userID, id, false)
	project.Pruned = pruned
	return project, err
}

func applyProjectChange(ctx context.Context, tx *sql.Tx, id string, change ProjectChange) error {
	file, err := CleanProjectPath(change.Path)
	if err != nil {
		return err
	}
	if change.Delete {
		_, err := tx.ExecContext(ctx, `DELETE FROM ai_project_files WHERE project_id=? AND path=?`, id, file)
		return err
	}
	var current string
	err = tx.QueryRowContext(ctx, `SELECT content FROM ai_project_files WHERE project_id=? AND path=?`, id, file).Scan(&current)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next := change.Content
	switch {
	case change.Old != "":
		if !exists {
			return fmt.Errorf("%s does not exist in this project", file)
		}
		if found := strings.Count(current, change.Old); found != 1 {
			return fmt.Errorf("the text to replace in %s must appear exactly once; it appears %d times", file, found)
		}
		next = strings.Replace(current, change.Old, change.New, 1)
	case change.Append:
		next = current + change.Content
	}
	if len(next) > maxProjectFileBytes {
		return fmt.Errorf("%s is larger than %d MiB", file, maxProjectFileBytes>>20)
	}
	if !utf8.ValidString(next) || strings.ContainsRune(next, 0) {
		return fmt.Errorf("%s is not text", file)
	}
	if exists {
		_, err = tx.ExecContext(ctx, `UPDATE ai_project_files SET content=? WHERE project_id=? AND path=?`, next, id, file)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO ai_project_files (project_id, path, content) VALUES (?, ?, ?)`, id, file, next)
	}
	return err
}

// pruneProjects keeps a user's most recent projects, always including keep:
// the project just written. Times are stored to the second, so several
// projects written in the same second tie, and the order among them must not
// decide that the newest one goes.
func (s *Service) pruneProjects(ctx context.Context, userID, keep string) []string {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM ai_projects WHERE user_id=? ORDER BY updated_at DESC, created_at DESC, id`, userID)
	if err != nil {
		return nil
	}
	var old, names []string
	seen := 1 // keep is always one of the projects kept
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) != nil || id == keep {
			continue
		}
		if seen >= maxProjectsPerUser {
			old = append(old, id)
			names = append(names, name)
		}
		seen++
	}
	rows.Close()
	for _, id := range old {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_project_files WHERE project_id=?`, id)
		_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_projects WHERE id=?`, id)
	}
	return names
}

// ProjectSummaries lists the user's projects, newest first, without files:
// what a "project not found" answer offers instead.
func (s *Service) ProjectSummaries(ctx context.Context, userID string, limit int) ([]Project, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	if limit <= 0 || limit > maxProjectsPerUser {
		limit = maxProjectsPerUser
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, title, created_at, updated_at FROM ai_projects WHERE user_id=? ORDER BY updated_at DESC, id LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var project Project
		if err := rows.Scan(&project.ID, &project.Name, &project.Title, &project.CreatedAt, &project.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, project)
	}
	return out, rows.Err()
}

// Project returns one of the user's projects, by id or by name.
func (s *Service) Project(ctx context.Context, userID, idOrName string, withContent bool) (Project, error) {
	if !s.extensions() {
		return Project{}, ErrUnavailable
	}
	var project Project
	err := s.db.QueryRowContext(ctx, `SELECT id, name, title, created_at, updated_at FROM ai_projects WHERE user_id=? AND (id=? OR name=?)`, userID, idOrName, cleanProjectName(idOrName)).
		Scan(&project.ID, &project.Name, &project.Title, &project.CreatedAt, &project.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) && strings.TrimSpace(idOrName) != "" {
		// The title is what the user saw, and what a later conversation
		// remembers; the newest project with that title is the one meant.
		err = s.db.QueryRowContext(ctx, `SELECT id, name, title, created_at, updated_at FROM ai_projects WHERE user_id=? AND title=? ORDER BY updated_at DESC, id LIMIT 1`, userID, strings.TrimSpace(idOrName)).
			Scan(&project.ID, &project.Name, &project.Title, &project.CreatedAt, &project.UpdatedAt)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrProjectNotFound
	}
	if err != nil {
		return Project{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT path, content FROM ai_project_files WHERE project_id=?`, project.ID)
	if err != nil {
		return Project{}, err
	}
	defer rows.Close()
	project.Files = []ProjectFile{}
	for rows.Next() {
		var file ProjectFile
		var content string
		if err := rows.Scan(&file.Path, &content); err != nil {
			return Project{}, err
		}
		file.Size = len(content)
		if withContent {
			file.Content = content
		}
		project.Size += file.Size
		project.Files = append(project.Files, file)
	}
	if err := rows.Err(); err != nil {
		return Project{}, err
	}
	sort.Slice(project.Files, func(i, j int) bool { return project.Files[i].Path < project.Files[j].Path })
	return project, nil
}
