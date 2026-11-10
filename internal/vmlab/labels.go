package vmlab

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A VM's group and note are for the person using the lab: the list shows
// machines of one group together, and the note says what a machine is for.
// They live apart from vmlab_instances so a label never touches the rows the
// lifecycle and recovery code locks and checks.

const labelsTable = `CREATE TABLE IF NOT EXISTS vmlab_instance_labels (
 instance_id text PRIMARY KEY,
 group_name text NOT NULL DEFAULT '',
 note text NOT NULL DEFAULT ''
)`

// Label is what a person wrote about one VM.
type Label struct {
	Group string `json:"group"`
	Note  string `json:"note"`
}

func validLabel(label Label) bool {
	return utf8.RuneCountInString(label.Group) <= 40 && !strings.ContainsAny(label.Group, "\r\n\t") &&
		utf8.RuneCountInString(label.Note) <= 500 && !strings.ContainsRune(label.Note, 0)
}

// labelsReady remembers the databases whose label table exists.
var labelsReady sync.Map

// ensureLabels creates the table once per database, also where the schema
// file has not (SQLite in tests, a panel upgraded without a restart).
func (r *PostgresRepository) ensureLabels(ctx context.Context) error {
	if _, ok := labelsReady.Load(r.DB); ok {
		return nil
	}
	if _, err := r.DB.ExecContext(ctx, labelsTable); err != nil {
		return err
	}
	labelsReady.Store(r.DB, true)
	return nil
}

// Labels returns the labels of all VMs by instance ID.
func (r *PostgresRepository) Labels(ctx context.Context) (map[string]Label, error) {
	if err := r.ensureLabels(ctx); err != nil {
		return nil, err
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT instance_id,group_name,note FROM vmlab_instance_labels`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Label{}
	for rows.Next() {
		var id string
		var label Label
		if err := rows.Scan(&id, &label.Group, &label.Note); err != nil {
			return nil, err
		}
		out[id] = label
	}
	return out, rows.Err()
}

// SetLabel replaces one VM's label; an empty label removes the row.
func (r *PostgresRepository) SetLabel(ctx context.Context, instanceID string, label Label) error {
	if err := r.ensureLabels(ctx); err != nil {
		return err
	}
	if label == (Label{}) {
		_, err := r.DB.ExecContext(ctx, `DELETE FROM vmlab_instance_labels WHERE instance_id=$1`, instanceID)
		return err
	}
	_, err := r.DB.ExecContext(ctx, `INSERT INTO vmlab_instance_labels(instance_id,group_name,note) VALUES($1,$2,$3)
 ON CONFLICT(instance_id) DO UPDATE SET group_name=excluded.group_name,note=excluded.note`, instanceID, label.Group, label.Note)
	return err
}

// SetLabel lets the VM's owner (or an admin) group it and write a note.
func (s *Service) SetLabel(ctx context.Context, actor hosts.User, instanceID string, label Label) (Instance, error) {
	if s == nil || s.Repository == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	label = Label{Group: strings.TrimSpace(label.Group), Note: strings.TrimSpace(label.Note)}
	if !validLabel(label) {
		return Instance{}, ErrInvalidInput
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.State == StateDeleted {
		return Instance{}, ErrNotFound
	}
	if err := s.Repository.SetLabel(ctx, instanceID, label); err != nil {
		return Instance{}, err
	}
	instance.Group, instance.Note = label.Group, label.Note
	return instance, nil
}

// withLabels fills in the labels of listed VMs; a failure to read them
// leaves the list as it is.
func (s *Service) withLabels(ctx context.Context, items []Instance) {
	labels, err := s.Repository.Labels(ctx)
	if err != nil && err != sql.ErrNoRows {
		return
	}
	for index := range items {
		if label, ok := labels[items[index].ID]; ok {
			items[index].Group, items[index].Note = label.Group, label.Note
		}
	}
}
