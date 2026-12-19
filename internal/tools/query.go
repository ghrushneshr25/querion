package tools

import (
	"context"
	"encoding/json"
	"fmt"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/platform"
)

type QueryService struct {
	DB *db.Manager
}

type ExecuteReadInput struct {
	Profile string `json:"profile" jsonschema:"Connection profile name (may be omitted when exactly one profile is configured)"`
	SQL     string `json:"sql" jsonschema:"Single read-only SQL SELECT, SHOW, or non-analyzing EXPLAIN statement"`
}

type ExecuteWriteInput struct {
	Profile string `json:"profile" jsonschema:"Connection profile name (may be omitted when exactly one profile is configured)"`
	SQL     string `json:"sql" jsonschema:"Single INSERT, UPDATE, or DELETE statement for a profile with allow_writes enabled"`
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
	ctx, profile, err := prepareToolProfile(ctx, q.DB, in.Profile)
	if err != nil {
		return nil, err
	}
	name := profile.Name
	connID := profileConnectionID(profile)
	pe, err := authorizeAndStart(ctx, connID, name, profile.Connection.Database, "read", in.SQL, platform.CapConnectionExecuteRead, profile.AllowWrites)
	if err != nil {
		return nil, err
	}
	engine, err := registry.Engine(profile.EngineName())
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "validation_error", err.Error())
		return nil, apperrors.New(apperrors.KindValidation, name, err.Error())
	}
	if err := engine.Dialect.CheckReadAllowed(name, profile.AllowWrites, in.SQL); err != nil {
		recordPolicyDenied(ctx, pe, connID, name, "read", in.SQL, err)
		return nil, err
	}
	sess, release, err := q.DB.Acquire(ctx, name)
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "connection_error", err.Error())
		return nil, err
	}
	defer release()
	res, err := runSelect(ctx, sess.DB, name, sess.Profile.MaxRows, in.SQL)
	if err != nil {
		if db.IsConnectionError(err) {
			q.DB.Invalidate(sess)
		}
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "database_error", err.Error())
		return nil, err
	}
	if pe != nil {
		rows := int64(res.RowCount)
		pe.finish(ctx, "success", &rows, nil, "", "")
	}
	return res, nil
}

func (q *QueryService) ExecuteWrite(ctx context.Context, in ExecuteWriteInput) (*QueryResult, error) {
	ctx, cancel := callContext(ctx)
	defer cancel()
	ctx, profile, err := prepareToolProfile(ctx, q.DB, in.Profile)
	if err != nil {
		return nil, err
	}
	name := profile.Name
	connID := profileConnectionID(profile)
	pe, err := authorizeAndStart(ctx, connID, name, profile.Connection.Database, "write", in.SQL, platform.CapConnectionExecuteWrite, profile.AllowWrites)
	if err != nil {
		return nil, err
	}
	engine, err := registry.Engine(profile.EngineName())
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "validation_error", err.Error())
		return nil, apperrors.New(apperrors.KindValidation, name, err.Error())
	}
	if err := engine.Dialect.CheckWriteAllowed(name, profile.AllowWrites, in.SQL); err != nil {
		recordPolicyDenied(ctx, pe, connID, name, "write", in.SQL, err)
		return nil, err
	}
	sess, release, err := q.DB.Acquire(ctx, name)
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "connection_error", err.Error())
		return nil, err
	}
	defer release()
	affected, err := sess.DB.Exec(ctx, in.SQL)
	if err != nil {
		if db.IsConnectionError(err) {
			q.DB.Invalidate(sess)
		}
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "database_error", err.Error())
		return nil, apperrors.New(apperrors.KindDatabase, name, err.Error())
	}
	if pe != nil {
		pe.finish(ctx, "success", nil, &affected, "", "")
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
