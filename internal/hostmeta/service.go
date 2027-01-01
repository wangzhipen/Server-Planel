// Package hostmeta stores lightweight grouping and tagging metadata for Hosts.
// It intentionally does not duplicate Host records or change authorization:
// callers must authorize the Host through hosts.AccessResolver first.
package hostmeta

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvalid = errors.New("host metadata is invalid")
	ErrMissing = errors.New("host metadata not found")
)

type Group struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}
type Tag struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Color     string    `json:"color,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type Metadata struct {
	HostID string `json:"hostId"`
	Group  *Group `json:"group,omitempty"`
	Tags   []Tag  `json:"tags"`
}

type Service struct {
	db     *sql.DB
	mu     sync.RWMutex
	groups map[string]Group
	tags   map[string]Tag
	links  map[string]Metadata
	now    func() time.Time
}

func NewService(db *sql.DB) *Service {
	s := &Service{db: db, groups: map[string]Group{}, tags: map[string]Tag{}, links: map[string]Metadata{}, now: time.Now}
	if db != nil {
		_ = ensureSchema(context.Background(), db)
	}
	return s
}

func (s *Service) Groups(ctx context.Context) ([]Group, error) {
	if s == nil {
		return nil, ErrMissing
	}
	if s.db != nil {
		return listGroups(ctx, s.db)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Group, 0, len(s.groups))
	for _, item := range s.groups {
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) CreateGroup(ctx context.Context, name, description string) (Group, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if !validLabel(name, 128) || len(description) > 512 {
		return Group{}, ErrInvalid
	}
	item := Group{ID: uuid.NewString(), Name: name, Description: description, CreatedAt: s.now().UTC(), UpdatedAt: s.now().UTC()}
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `INSERT INTO host_groups (id,name,description,created_at,updated_at) VALUES (?,?,?,?,?)`, item.ID, item.Name, item.Description, item.CreatedAt.Format(time.RFC3339Nano), item.UpdatedAt.Format(time.RFC3339Nano))
		return item, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.groups {
		if strings.EqualFold(existing.Name, name) {
			return Group{}, ErrInvalid
		}
	}
	s.groups[item.ID] = item
	return item, nil
}

func (s *Service) UpdateGroup(ctx context.Context, id, name, description string) (Group, error) {
	id, name, description = strings.TrimSpace(id), strings.TrimSpace(name), strings.TrimSpace(description)
	if !validID(id) || !validLabel(name, 128) || len(description) > 512 {
		return Group{}, ErrInvalid
	}
	stamp := s.now().UTC()
	if s.db != nil {
		result, err := s.db.ExecContext(ctx, `UPDATE host_groups SET name=?,description=?,updated_at=? WHERE id=?`, name, description, stamp.Format(time.RFC3339Nano), id)
		if err != nil {
			return Group{}, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return Group{}, ErrMissing
		}
		return s.group(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.groups[id]
	if !ok {
		return Group{}, ErrMissing
	}
	item.Name, item.Description, item.UpdatedAt = name, description, stamp
	s.groups[id] = item
	return item, nil
}

func (s *Service) DeleteGroup(ctx context.Context, id string) error {
	if !validID(strings.TrimSpace(id)) {
		return ErrInvalid
	}
	if s.db != nil {
		result, err := s.db.ExecContext(ctx, `DELETE FROM host_groups WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrMissing
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.groups[id]; !ok {
		return ErrMissing
	}
	delete(s.groups, id)
	for host, link := range s.links {
		if link.Group != nil && link.Group.ID == id {
			link.Group = nil
			s.links[host] = link
		}
	}
	return nil
}

func (s *Service) Tags(ctx context.Context) ([]Tag, error) {
	if s == nil {
		return nil, ErrMissing
	}
	if s.db != nil {
		return listTags(ctx, s.db)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Tag, 0, len(s.tags))
	for _, item := range s.tags {
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) CreateTag(ctx context.Context, name, color string) (Tag, error) {
	name, color = strings.TrimSpace(name), strings.TrimSpace(color)
	if !validLabel(name, 64) || len(color) > 32 {
		return Tag{}, ErrInvalid
	}
	item := Tag{ID: uuid.NewString(), Name: name, Color: color, CreatedAt: s.now().UTC(), UpdatedAt: s.now().UTC()}
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `INSERT INTO host_tags (id,name,color,created_at,updated_at) VALUES (?,?,?,?,?)`, item.ID, item.Name, item.Color, item.CreatedAt.Format(time.RFC3339Nano), item.UpdatedAt.Format(time.RFC3339Nano))
		return item, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.tags {
		if strings.EqualFold(existing.Name, name) {
			return Tag{}, ErrInvalid
		}
	}
	s.tags[item.ID] = item
	return item, nil
}

func (s *Service) UpdateTag(ctx context.Context, id, name, color string) (Tag, error) {
	id, name, color = strings.TrimSpace(id), strings.TrimSpace(name), strings.TrimSpace(color)
	if !validID(id) || !validLabel(name, 64) || len(color) > 32 {
		return Tag{}, ErrInvalid
	}
	stamp := s.now().UTC()
	if s.db != nil {
		result, err := s.db.ExecContext(ctx, `UPDATE host_tags SET name=?,color=?,updated_at=? WHERE id=?`, name, color, stamp.Format(time.RFC3339Nano), id)
		if err != nil {
			return Tag{}, err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return Tag{}, ErrMissing
		}
		return s.tag(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.tags[id]
	if !ok {
		return Tag{}, ErrMissing
	}
	for otherID, existing := range s.tags {
		if otherID != id && strings.EqualFold(existing.Name, name) {
			return Tag{}, ErrInvalid
		}
	}
	item.Name, item.Color, item.UpdatedAt = name, color, stamp
	s.tags[id] = item
	for host, meta := range s.links {
		for i, tag := range meta.Tags {
			if tag.ID == id {
				meta.Tags[i] = item
			}
		}
		s.links[host] = meta
	}
	return item, nil
}

func (s *Service) DeleteTag(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if !validID(id) {
		return ErrInvalid
	}
	if s.db != nil {
		result, err := s.db.ExecContext(ctx, `DELETE FROM host_tags WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return ErrMissing
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tags[id]; !ok {
		return ErrMissing
	}
	delete(s.tags, id)
	for host, item := range s.links {
		filtered := item.Tags[:0]
		for _, tag := range item.Tags {
			if tag.ID != id {
				filtered = append(filtered, tag)
			}
		}
		item.Tags = filtered
		s.links[host] = item
	}
	return nil
}

func (s *Service) Get(ctx context.Context, hostID string) (Metadata, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return Metadata{}, ErrInvalid
	}
	if s.db != nil {
		return getSQLite(ctx, s.db, hostID)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.links[hostID]
	if !ok {
		return Metadata{HostID: hostID, Tags: []Tag{}}, nil
	}
	item.Tags = append([]Tag(nil), item.Tags...)
	return item, nil
}

func (s *Service) Set(ctx context.Context, hostID, groupID string, tagIDs []string) (Metadata, error) {
	hostID, groupID = strings.TrimSpace(hostID), strings.TrimSpace(groupID)
	if hostID == "" || groupID != "" && !validID(groupID) {
		return Metadata{}, ErrInvalid
	}
	clean := make([]string, 0, len(tagIDs))
	seen := map[string]bool{}
	for _, id := range tagIDs {
		id = strings.TrimSpace(id)
		if !validID(id) || seen[id] {
			return Metadata{}, ErrInvalid
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if s.db != nil {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return Metadata{}, err
		}
		defer tx.Rollback()
		if groupID != "" {
			var one int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM host_groups WHERE id=?`, groupID).Scan(&one); err != nil {
				return Metadata{}, ErrInvalid
			}
		}
		for _, id := range clean {
			var one int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM host_tags WHERE id=?`, id).Scan(&one); err != nil {
				return Metadata{}, ErrInvalid
			}
		}
		stamp := s.now().UTC().Format(time.RFC3339Nano)
		if _, err = tx.ExecContext(ctx, `DELETE FROM host_group_bindings WHERE host_id=?`, hostID); err != nil {
			return Metadata{}, err
		}
		if groupID != "" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO host_group_bindings(host_id,group_id,updated_at) VALUES(?,?,?)`, hostID, groupID, stamp); err != nil {
				return Metadata{}, err
			}
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM host_tag_bindings WHERE host_id=?`, hostID); err != nil {
			return Metadata{}, err
		}
		for _, id := range clean {
			if _, err = tx.ExecContext(ctx, `INSERT INTO host_tag_bindings(host_id,tag_id,updated_at) VALUES(?,?,?)`, hostID, id, stamp); err != nil {
				return Metadata{}, err
			}
		}
		if err = tx.Commit(); err != nil {
			return Metadata{}, err
		}
		return s.Get(ctx, hostID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item := Metadata{HostID: hostID, Tags: []Tag{}}
	if groupID != "" {
		group, ok := s.groups[groupID]
		if !ok {
			return Metadata{}, ErrInvalid
		}
		item.Group = &group
	}
	for _, id := range clean {
		tag, ok := s.tags[id]
		if !ok {
			return Metadata{}, ErrInvalid
		}
		item.Tags = append(item.Tags, tag)
	}
	s.links[hostID] = item
	return item, nil
}

func (s *Service) group(ctx context.Context, id string) (Group, error) {
	var item Group
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,description,created_at,updated_at FROM host_groups WHERE id=?`, id).Scan(&item.ID, &item.Name, &item.Description, &created, &updated)
	if err != nil {
		return Group{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}
func (s *Service) tag(ctx context.Context, id string) (Tag, error) {
	var item Tag
	var created, updated string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,color,created_at,updated_at FROM host_tags WHERE id=?`, id).Scan(&item.ID, &item.Name, &item.Color, &created, &updated)
	if err != nil {
		return Tag{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}
func validID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
func validLabel(value string, max int) bool {
	return value != "" && len(value) <= max && !strings.ContainsAny(value, "\r\n")
}
func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}

func ensureSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_groups (id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE COLLATE NOCASE,description TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL); CREATE TABLE IF NOT EXISTS host_group_bindings (host_id TEXT PRIMARY KEY,group_id TEXT NOT NULL,updated_at TEXT NOT NULL,FOREIGN KEY(host_id) REFERENCES hosts(id) ON DELETE CASCADE,FOREIGN KEY(group_id) REFERENCES host_groups(id) ON DELETE CASCADE); CREATE TABLE IF NOT EXISTS host_tags (id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE COLLATE NOCASE,color TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,updated_at TEXT NOT NULL); CREATE TABLE IF NOT EXISTS host_tag_bindings (host_id TEXT NOT NULL,tag_id TEXT NOT NULL,updated_at TEXT NOT NULL,PRIMARY KEY(host_id,tag_id),FOREIGN KEY(host_id) REFERENCES hosts(id) ON DELETE CASCADE,FOREIGN KEY(tag_id) REFERENCES host_tags(id) ON DELETE CASCADE);`)
	return err
}

func listGroups(ctx context.Context, db *sql.DB) ([]Group, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,name,description,created_at,updated_at FROM host_groups ORDER BY LOWER(name),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Group{}
	for rows.Next() {
		var item Group
		var c, u string
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &c, &u); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		items = append(items, item)
	}
	return items, rows.Err()
}
func listTags(ctx context.Context, db *sql.DB) ([]Tag, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,name,color,created_at,updated_at FROM host_tags ORDER BY LOWER(name),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Tag{}
	for rows.Next() {
		var item Tag
		var c, u string
		if err := rows.Scan(&item.ID, &item.Name, &item.Color, &c, &u); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		items = append(items, item)
	}
	return items, rows.Err()
}
func getSQLite(ctx context.Context, db *sql.DB, hostID string) (Metadata, error) {
	item := Metadata{HostID: hostID, Tags: []Tag{}}
	var group Group
	var c, u string
	err := db.QueryRowContext(ctx, `SELECT g.id,g.name,g.description,g.created_at,g.updated_at FROM host_group_bindings b JOIN host_groups g ON g.id=b.group_id WHERE b.host_id=?`, hostID).Scan(&group.ID, &group.Name, &group.Description, &c, &u)
	if err == nil {
		group.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		group.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		item.Group = &group
	}
	rows, err := db.QueryContext(ctx, `SELECT t.id,t.name,t.color,t.created_at,t.updated_at FROM host_tag_bindings b JOIN host_tags t ON t.id=b.tag_id WHERE b.host_id=? ORDER BY LOWER(t.name)`, hostID)
	if err != nil {
		return Metadata{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var tag Tag
		if err := rows.Scan(&tag.ID, &tag.Name, &tag.Color, &c, &u); err != nil {
			return Metadata{}, err
		}
		tag.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		tag.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		item.Tags = append(item.Tags, tag)
	}
	return item, rows.Err()
}

// Members lists the hosts bound to a group.
func (s *Service) Members(ctx context.Context, groupID string) ([]string, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, ErrInvalid
	}
	out := []string{}
	if s.db != nil {
		rows, err := s.db.QueryContext(ctx, `SELECT host_id FROM host_group_bindings WHERE group_id=? ORDER BY host_id`, groupID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var hostID string
			if err := rows.Scan(&hostID); err != nil {
				return nil, err
			}
			out = append(out, hostID)
		}
		return out, rows.Err()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for hostID, item := range s.links {
		if item.Group != nil && item.Group.ID == groupID {
			out = append(out, hostID)
		}
	}
	sort.Strings(out)
	return out, nil
}
