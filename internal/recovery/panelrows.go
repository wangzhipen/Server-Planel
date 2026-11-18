package recovery

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The panel's own objects (hosts, accounts, alert rules, backup policies
// …) are kept as their database rows before a delete and put back by
// inserting the same rows: a 30-day soft delete that needs no change to
// every store's queries.

// RowSet is the rows of one table that belong to an object.
type RowSet struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

// PanelObject describes one kind of panel object.
type PanelObject struct {
	// Type names it ("host", "account" …); Label is a column of the first
	// table shown as its name.
	Type  string
	Label string
	// Rows: the first set is the object itself (Column is its key).
	Rows []RowSet
}

var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

type cell struct {
	T string `json:"t"`
	V any    `json:"v,omitempty"`
}

type rowsSnapshot struct {
	Type   string `json:"type"`
	Key    string `json:"key"`
	Tables []struct {
		RowSet
		Rows []map[string]cell `json:"rows"`
	} `json:"tables"`
}

func encodeCell(value any) cell {
	switch v := value.(type) {
	case nil:
		return cell{T: "n"}
	case int64:
		return cell{T: "i", V: v}
	case int:
		return cell{T: "i", V: int64(v)}
	case int32:
		return cell{T: "i", V: int64(v)}
	case float64:
		return cell{T: "f", V: v}
	case bool:
		return cell{T: "b", V: v}
	case []byte:
		return cell{T: "x", V: base64.StdEncoding.EncodeToString(v)}
	case time.Time:
		return cell{T: "d", V: v.UTC().Format(time.RFC3339Nano)}
	case string:
		return cell{T: "s", V: v}
	}
	return cell{T: "s", V: fmt.Sprint(value)}
}

func (c cell) value() any {
	switch c.T {
	case "n":
		return nil
	case "i":
		if number, ok := c.V.(float64); ok {
			return int64(number)
		}
	case "f":
		return c.V
	case "b":
		return c.V
	case "x":
		text, _ := c.V.(string)
		data, _ := base64.StdEncoding.DecodeString(text)
		return data
	case "d":
		text, _ := c.V.(string)
		at, _ := time.Parse(time.RFC3339Nano, text)
		return at
	}
	text, _ := c.V.(string)
	return text
}

// SnapshotRows reads an object's rows. The key matches every set's column.
func SnapshotRows(ctx context.Context, db *sql.DB, object PanelObject, key string) (Taken, string, error) {
	if db == nil || len(object.Rows) == 0 {
		return Taken{}, "", ErrUnavailable
	}
	snapshot := rowsSnapshot{Type: object.Type, Key: key}
	label := ""
	items := 0
	for index, set := range object.Rows {
		if !identifier.MatchString(set.Table) || !identifier.MatchString(set.Column) {
			return Taken{}, "", fmt.Errorf("%w: table %q", ErrInvalid, set.Table)
		}
		rows, err := db.QueryContext(ctx, `SELECT * FROM `+set.Table+` WHERE `+set.Column+`=?`, key)
		if err != nil {
			if index == 0 {
				return Taken{}, "", err
			}
			continue // an optional table that does not exist here
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			return Taken{}, "", err
		}
		table := struct {
			RowSet
			Rows []map[string]cell `json:"rows"`
		}{RowSet: set}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				return Taken{}, "", err
			}
			row := map[string]cell{}
			for i, column := range columns {
				row[strings.ToLower(column)] = encodeCell(values[i])
				if index == 0 && strings.EqualFold(column, object.Label) && label == "" {
					label = fmt.Sprint(row[strings.ToLower(column)].value())
				}
			}
			table.Rows = append(table.Rows, row)
		}
		rows.Close()
		if index == 0 && len(table.Rows) == 0 {
			return Taken{}, "", ErrNotFound
		}
		items += len(table.Rows)
		snapshot.Tables = append(snapshot.Tables, table)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return Taken{}, "", err
	}
	return Taken{Payload: data, Size: int64(len(data)), Manifest: Manifest{Items: items}, Meta: map[string]string{"type": object.Type, "key": key}}, label, nil
}

// RowsHandler restores panel objects.
type RowsHandler struct{ DB *sql.DB }

func decodeRows(payload []byte) (rowsSnapshot, error) {
	var snapshot rowsSnapshot
	if len(payload) == 0 {
		return snapshot, ErrGone
	}
	err := json.Unmarshal(payload, &snapshot)
	return snapshot, err
}

func (h RowsHandler) exists(ctx context.Context, set RowSet, key string) bool {
	var one int
	return h.DB.QueryRowContext(ctx, `SELECT 1 FROM `+set.Table+` WHERE `+set.Column+`=? LIMIT 1`, key).Scan(&one) == nil
}

func (h RowsHandler) Preview(ctx context.Context, _ hosts.User, point Point, payload []byte) (Preview, error) {
	snapshot, err := decodeRows(payload)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{Modes: []string{ModeAuto}}
	for index, table := range snapshot.Tables {
		state := "missing"
		if index == 0 && h.exists(ctx, table.RowSet, snapshot.Key) {
			state = "exists"
		}
		preview.Items = append(preview.Items, PreviewItem{Name: table.Table, State: state, Detail: fmt.Sprintf("%d rows", len(table.Rows))})
	}
	return preview, nil
}

func (h RowsHandler) Restore(ctx context.Context, _ hosts.User, point *Point, payload []byte, _ Options) (Restoration, error) {
	snapshot, err := decodeRows(payload)
	if err != nil {
		return Restoration{}, err
	}
	if len(snapshot.Tables) == 0 {
		return Restoration{}, ErrGone
	}
	if h.exists(ctx, snapshot.Tables[0].RowSet, snapshot.Key) {
		return Restoration{}, fmt.Errorf("%w: %s %s exists again; delete or rename it first", ErrInvalid, snapshot.Type, point.Label)
	}
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		return Restoration{}, err
	}
	defer func() { _ = tx.Rollback() }()
	inserted := 0
	for index, table := range snapshot.Tables {
		if index > 0 {
			// Rows left behind that point at the object (no cascade) give
			// way to the kept ones.
			if !identifier.MatchString(table.Table) || !identifier.MatchString(table.Column) {
				return Restoration{}, fmt.Errorf("%w: table %q", ErrInvalid, table.Table)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table.Table+` WHERE `+table.Column+`=?`, snapshot.Key); err != nil {
				return Restoration{}, fmt.Errorf("%s: %w", table.Table, err)
			}
		}
		for _, row := range table.Rows {
			columns, marks, values := []string{}, []string{}, []any{}
			for column, value := range row {
				if !identifier.MatchString(column) {
					return Restoration{}, fmt.Errorf("%w: column %q", ErrInvalid, column)
				}
				columns, marks, values = append(columns, column), append(marks, "?"), append(values, value.value())
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO `+table.Table+` (`+strings.Join(columns, ",")+`) VALUES (`+strings.Join(marks, ",")+`)`, values...); err != nil {
				return Restoration{}, fmt.Errorf("%s: %w", table.Table, err)
			}
			inserted++
		}
	}
	if err := tx.Commit(); err != nil {
		return Restoration{}, err
	}
	restoration := Restoration{Mode: ModeAuto, Target: snapshot.Type + " " + point.Label, Undo: map[string]string{"key": snapshot.Key}}
	restoration.Verified = inserted == point.Manifest.Items && h.exists(ctx, snapshot.Tables[0].RowSet, snapshot.Key)
	restoration.Detail = fmt.Sprintf("%d of %d rows back", inserted, point.Manifest.Items)
	return restoration, nil
}

func (h RowsHandler) Revert(ctx context.Context, _ hosts.User, point *Point, restoration Restoration) error {
	key := restoration.Undo["key"]
	if key == "" {
		return ErrGone
	}
	// The rows are in the point's payload; read which tables they were in
	// from there is not possible here, so the tables are named in Meta.
	tables := strings.Split(point.Meta["tables"], ",")
	if len(tables) == 0 || tables[0] == "" {
		return errors.New("the restored rows cannot be told apart")
	}
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i := len(tables) - 1; i >= 0; i-- {
		table, column, ok := strings.Cut(tables[i], ".")
		if !ok || !identifier.MatchString(table) || !identifier.MatchString(column) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+column+`=?`, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h RowsHandler) Discard(context.Context, Point) error { return nil }

// TablesMeta lists an object's tables for Meta["tables"].
func TablesMeta(object PanelObject) string {
	parts := make([]string, len(object.Rows))
	for i, set := range object.Rows {
		parts[i] = set.Table + "." + set.Column
	}
	return strings.Join(parts, ",")
}
