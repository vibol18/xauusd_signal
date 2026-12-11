package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/xau-signals/go-backend/internal/models"
)

// ErrDrawingNotFound is returned when a drawing does not exist or is not owned
// by the requesting user. The API maps it to 404 so foreign IDs never leak.
var ErrDrawingNotFound = errors.New("db: drawing not found")

const drawingColumns = `id, user_id, symbol, tool_type, points, style, text,
	timeframe_scope, locked, visible, z_index,
	UNIX_TIMESTAMP(created_at), UNIX_TIMESTAMP(updated_at)`

// ListDrawings returns all live drawings for a user and symbol, oldest first.
func (d *DB) ListDrawings(ctx context.Context, userID, symbol string) ([]models.Drawing, error) {
	rows, err := d.Pool.QueryContext(ctx,
		`SELECT `+drawingColumns+` FROM drawings
		 WHERE user_id=? AND symbol=? AND deleted_at IS NULL
		 ORDER BY z_index ASC, created_at ASC`, userID, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Drawing, 0, 32)
	for rows.Next() {
		dw, err := scanDrawing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, dw)
	}
	return out, rows.Err()
}

// GetDrawing loads a single drawing scoped to its owner.
func (d *DB) GetDrawing(ctx context.Context, userID, id string) (models.Drawing, error) {
	row := d.Pool.QueryRowContext(ctx,
		`SELECT `+drawingColumns+` FROM drawings
		 WHERE id=? AND user_id=? AND deleted_at IS NULL`, id, userID)
	dw, err := scanDrawing(row)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Drawing{}, ErrDrawingNotFound
	}
	return dw, err
}

// SaveDrawing inserts or updates a drawing owned by userID and returns the
// persisted row. Ownership is enforced: an update to a foreign ID is rejected.
func (d *DB) SaveDrawing(ctx context.Context, userID string, in models.Drawing) (models.Drawing, error) {
	if in.Symbol == "" {
		return models.Drawing{}, errors.New("db: drawing symbol is required")
	}
	if in.ID == "" {
		in.ID = uuid.NewString()
	}
	pointsJSON, err := json.Marshal(in.Points)
	if err != nil {
		return models.Drawing{}, fmt.Errorf("db: encode drawing points: %w", err)
	}
	styleJSON, err := json.Marshal(in.Style)
	if err != nil {
		return models.Drawing{}, fmt.Errorf("db: encode drawing style: %w", err)
	}
	if len(styleJSON) == 0 || string(styleJSON) == "null" {
		styleJSON = []byte("{}")
	}
	now := time.Now().UTC()
	res, err := d.Pool.ExecContext(ctx,
		`UPDATE drawings SET tool_type=?, points=?, style=?, text=?, timeframe_scope=?,
			locked=?, visible=?, z_index=?, updated_at=?
		 WHERE id=? AND user_id=? AND deleted_at IS NULL`,
		in.ToolType, pointsJSON, styleJSON, in.Text, in.TimeframeScope,
		in.Locked, in.Visible, in.ZIndex, now, in.ID, userID)
	if err != nil {
		return models.Drawing{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		// MariaDB reports 0 affected rows when the UPDATE matched but changed
		// nothing. Distinguish "owned, unchanged" from "new" and "foreign id"
		// before deciding to insert, so re-saving identical data succeeds and a
		// foreign id can never be overwritten.
		var owned int
		if err := d.Pool.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM drawings WHERE id=? AND user_id=?`, in.ID, userID).Scan(&owned); err != nil {
			return models.Drawing{}, err
		}
		if owned == 0 {
			var exists int
			if err := d.Pool.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM drawings WHERE id=?`, in.ID).Scan(&exists); err != nil {
				return models.Drawing{}, err
			}
			if exists > 0 {
				return models.Drawing{}, ErrDrawingNotFound
			}
			_, err := d.Pool.ExecContext(ctx,
				`INSERT INTO drawings
					(id, user_id, symbol, tool_type, points, style, text, timeframe_scope,
					 locked, visible, z_index, created_at, updated_at)
				 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				in.ID, userID, in.Symbol, in.ToolType, pointsJSON, styleJSON, in.Text,
				in.TimeframeScope, in.Locked, in.Visible, in.ZIndex, now, now)
			if err != nil {
				return models.Drawing{}, err
			}
		}
	}
	return d.GetDrawing(ctx, userID, in.ID)
}

// BulkSaveDrawings upserts many drawings in a single transaction. Any failure
// rolls the whole batch back so autosave batches stay consistent.
func (d *DB) BulkSaveDrawings(ctx context.Context, userID string, items []models.Drawing) ([]models.Drawing, error) {
	out := make([]models.Drawing, 0, len(items))
	tx, err := d.Pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	for _, in := range items {
		if in.ID == "" {
			in.ID = uuid.NewString()
		}
		pointsJSON, err := json.Marshal(in.Points)
		if err != nil {
			return nil, err
		}
		styleJSON, err := json.Marshal(in.Style)
		if err != nil {
			return nil, err
		}
		if len(styleJSON) == 0 || string(styleJSON) == "null" {
			styleJSON = []byte("{}")
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE drawings SET tool_type=?, points=?, style=?, text=?, timeframe_scope=?,
				locked=?, visible=?, z_index=?, updated_at=?
			 WHERE id=? AND user_id=? AND deleted_at IS NULL`,
			in.ToolType, pointsJSON, styleJSON, in.Text, in.TimeframeScope,
			in.Locked, in.Visible, in.ZIndex, now, in.ID, userID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT IGNORE INTO drawings
				(id, user_id, symbol, tool_type, points, style, text, timeframe_scope,
				 locked, visible, z_index, created_at, updated_at)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			in.ID, userID, in.Symbol, in.ToolType, pointsJSON, styleJSON, in.Text,
			in.TimeframeScope, in.Locked, in.Visible, in.ZIndex, now, now); err != nil {
			return nil, err
		}
		in.UserID = userID
		out = append(out, in)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteDrawing soft-deletes a drawing scoped to its owner.
func (d *DB) DeleteDrawing(ctx context.Context, userID, id string) error {
	res, err := d.Pool.ExecContext(ctx,
		`UPDATE drawings SET deleted_at=? WHERE id=? AND user_id=? AND deleted_at IS NULL`,
		time.Now().UTC(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDrawingNotFound
	}
	return nil
}

func scanDrawing(s scanner) (models.Drawing, error) {
	var dw models.Drawing
	var points, style []byte
	if err := s.Scan(&dw.ID, &dw.UserID, &dw.Symbol, &dw.ToolType, &points, &style,
		&dw.Text, &dw.TimeframeScope, &dw.Locked, &dw.Visible, &dw.ZIndex,
		&dw.CreatedAt, &dw.UpdatedAt); err != nil {
		return models.Drawing{}, err
	}
	dw.Points = []models.DrawingPoint{}
	dw.Style = map[string]any{}
	_ = json.Unmarshal(points, &dw.Points)
	_ = json.Unmarshal(style, &dw.Style)
	if dw.Style == nil {
		dw.Style = map[string]any{}
	}
	return dw, nil
}

// ---- Chart layouts -------------------------------------------------------

const layoutColumns = `id, user_id, symbol, name, config,
	UNIX_TIMESTAMP(created_at), UNIX_TIMESTAMP(updated_at)`

// ListLayouts returns a user's saved chart presets for a symbol.
func (d *DB) ListLayouts(ctx context.Context, userID, symbol string) ([]models.ChartLayout, error) {
	rows, err := d.Pool.QueryContext(ctx,
		`SELECT `+layoutColumns+` FROM chart_layouts
		 WHERE user_id=? AND symbol=? AND deleted_at IS NULL
		 ORDER BY updated_at DESC`, userID, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.ChartLayout, 0, 8)
	for rows.Next() {
		var l models.ChartLayout
		var cfg []byte
		if err := rows.Scan(&l.ID, &l.UserID, &l.Symbol, &l.Name, &cfg,
			&l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		l.Config = map[string]any{}
		_ = json.Unmarshal(cfg, &l.Config)
		if l.Config == nil {
			l.Config = map[string]any{}
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SaveLayout inserts or updates a saved chart preset owned by userID.
func (d *DB) SaveLayout(ctx context.Context, userID string, in models.ChartLayout) (models.ChartLayout, error) {
	if in.Name == "" || in.Symbol == "" {
		return models.ChartLayout{}, errors.New("db: layout name and symbol are required")
	}
	if in.ID == "" {
		in.ID = uuid.NewString()
	}
	cfgJSON, err := json.Marshal(in.Config)
	if err != nil {
		return models.ChartLayout{}, err
	}
	if len(cfgJSON) == 0 || string(cfgJSON) == "null" {
		cfgJSON = []byte("{}")
	}
	now := time.Now().UTC()
	res, err := d.Pool.ExecContext(ctx,
		`UPDATE chart_layouts SET name=?, config=?, updated_at=?
		 WHERE id=? AND user_id=? AND deleted_at IS NULL`,
		in.Name, cfgJSON, now, in.ID, userID)
	if err != nil {
		return models.ChartLayout{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := d.Pool.ExecContext(ctx,
			`INSERT IGNORE INTO chart_layouts (id, user_id, symbol, name, config, created_at, updated_at)
			 VALUES (?,?,?,?,?,?,?)`,
			in.ID, userID, in.Symbol, in.Name, cfgJSON, now, now); err != nil {
			return models.ChartLayout{}, err
		}
	}
	in.UserID = userID
	in.UpdatedAt = now.Unix()
	return in, nil
}

// DeleteLayout soft-deletes a saved chart preset scoped to its owner.
func (d *DB) DeleteLayout(ctx context.Context, userID, id string) error {
	res, err := d.Pool.ExecContext(ctx,
		`UPDATE chart_layouts SET deleted_at=? WHERE id=? AND user_id=? AND deleted_at IS NULL`,
		time.Now().UTC(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDrawingNotFound
	}
	return nil
}
