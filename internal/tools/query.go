package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ghrushneshr25/querion/internal/apperrors"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/registry"
)

type QueryService struct {
	DB *db.Manager
}

type ExecuteReadInput struct {
	Profile string `json:"profile"`
	SQL     string `json:"sql"`
}

type ExecuteWriteInput struct {
	Profile string `json:"profile"`
	SQL     string `json:"sql"`
}

type QueryResult struct {
	Columns      []string         `json:"columns,omitempty"`
	Rows         []map[string]any `json:"rows,omitempty"`
	RowCount     int              `json:"row_count"`
	Truncated    bool             `json:"truncated,omitempty"`
	RowsAffected int64            `json:"rows_affected,omitempty"`
	Message      string           `json:"message,omitempty"`
}

func (q *QueryService) ExecuteRead(ctx context.Context, in ExecuteReadInput) (*QueryResult, error) {
	ctx, cancel := callContext(ctx)
	defer cancel()
	sess, release, err := q.DB.Acquire(ctx, in.Profile)
	if err != nil {
		return nil, err
	}
	defer release()
	name := sess.ProfileName
	if err := sess.Engine.Dialect.CheckReadAllowed(name, sess.Profile.AllowWrites, in.SQL); err != nil {
		return nil, err
	}
	return runSelect(ctx, sess.DB, name, sess.Profile.MaxRows, in.SQL)
}

func (q *QueryService) ExecuteWrite(ctx context.Context, in ExecuteWriteInput) (*QueryResult, error) {
	ctx, cancel := callContext(ctx)
	defer cancel()
	sess, release, err := q.DB.Acquire(ctx, in.Profile)
	if err != nil {
		return nil, err
	}
	defer release()
	name := sess.ProfileName
	if err := sess.Engine.Dialect.CheckWriteAllowed(name, sess.Profile.AllowWrites, in.SQL); err != nil {
		return nil, err
	}
	affected, err := sess.DB.Exec(ctx, in.SQL)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, name, err.Error())
	}
	return &QueryResult{
		RowsAffected: affected,
		RowCount:     int(affected),
		Message:      fmt.Sprintf("%d rows affected", affected),
	}, nil
}

const maxResultBytes = 12 << 20

func runSelect(ctx context.Context, database registry.Database, profile string, maxRows int, sql string) (*QueryResult, error) {
	rows, err := database.Query(ctx, sql)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, profile, err.Error())
	}
	defer rows.Close()

	cols := rows.ColumnNames()
	result := &QueryResult{Columns: cols}
	var resultBytes int
	for rows.Next() {
		if len(result.Rows) >= maxRows {
			result.Truncated = true
			break
		}
		values, err := rows.ScanRow()
		if err != nil {
			return nil, apperrors.New(apperrors.KindDatabase, profile, err.Error())
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = jsonFriendly(values[i])
		}
		encoded, err := json.Marshal(row)
		if err != nil {
			return nil, apperrors.New(apperrors.KindDatabase, profile, err.Error())
		}
		if resultBytes+len(encoded) > maxResultBytes {
			result.Truncated = true
			break
		}
		resultBytes += len(encoded)
		result.Rows = append(result.Rows, row)
	}
	result.RowCount = len(result.Rows)
	if err := rows.Err(); err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, profile, err.Error())
	}
	return result, nil
}

func jsonFriendly(v any) any {
	switch t := v.(type) {
	case []byte:
		return string(t)
	default:
		return t
	}
}
