package tools

import (
	"context"
	"fmt"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/platform"
)

type SchemaService struct {
	DB *db.Manager
}

type ListSchemasInput struct {
	Profile string `json:"profile" jsonschema:"Name of the connection profile"`
}

type ListSchemasOutput struct {
	Schemas []string `json:"schemas"`
}

func (s *SchemaService) ListSchemas(ctx context.Context, in ListSchemasInput) (*ListSchemasOutput, error) {
	ctx, cancel := callContext(ctx)
	defer cancel()
	ctx, profile, err := prepareToolProfile(ctx, s.DB, in.Profile)
	if err != nil {
		return nil, err
	}
	connID := profileConnectionID(profile)
	pe, err := authorizeAndStart(ctx, connID, profile.Name, profile.Connection.Database, "schema:list_schemas", "list_schemas", platform.CapConnectionExecuteRead, profile.AllowWrites)
	if err != nil {
		return nil, err
	}
	sess, release, err := s.DB.Acquire(ctx, profile.Name)
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "connection_error", err.Error())
		return nil, err
	}
	defer release()
	schemas, err := sess.Engine.Dialect.ListSchemas(ctx, sess.DB)
	if err != nil {
		if db.IsConnectionError(err) {
			s.DB.Invalidate(sess)
		}
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "database_error", err.Error())
		return nil, apperrors.New(apperrors.KindDatabase, profile.Name, err.Error())
	}
	pe.finish(ctx, "success", nil, nil, "", "")
	return &ListSchemasOutput{Schemas: schemas}, nil
}

type ListTablesInput struct {
	Profile string `json:"profile" jsonschema:"Connection profile name"`
	Schema  string `json:"schema" jsonschema:"Schema name (default public)"`
}

type ListTablesOutput struct {
	Tables []string `json:"tables"`
}

func (s *SchemaService) ListTables(ctx context.Context, in ListTablesInput) (*ListTablesOutput, error) {
	ctx, cancel := callContext(ctx)
	defer cancel()
	ctx, profile, err := prepareToolProfile(ctx, s.DB, in.Profile)
	if err != nil {
		return nil, err
	}
	connID := profileConnectionID(profile)
	pe, err := authorizeAndStart(ctx, connID, profile.Name, profile.Connection.Database, "schema:list_tables", "list_tables", platform.CapConnectionExecuteRead, profile.AllowWrites)
	if err != nil {
		return nil, err
	}
	sess, release, err := s.DB.Acquire(ctx, profile.Name)
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "connection_error", err.Error())
		return nil, err
	}
	defer release()
	schema := in.Schema
	if schema == "" {
		if (profile.IsClickHouse() || profile.IsMySQL()) && profile.Connection.Database != "" {
			schema = profile.Connection.Database
		} else {
			schema = sess.Engine.Dialect.DefaultSchema()
		}
	}
	tables, err := sess.Engine.Dialect.ListTables(ctx, sess.DB, schema)
	if err != nil {
		if db.IsConnectionError(err) {
			s.DB.Invalidate(sess)
		}
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "database_error", err.Error())
		return nil, apperrors.New(apperrors.KindDatabase, profile.Name, err.Error())
	}
	pe.finish(ctx, "success", nil, nil, "", "")
	return &ListTablesOutput{Tables: tables}, nil
}

type DescribeTableInput struct {
	Profile string `json:"profile" jsonschema:"Connection profile name (may be omitted when exactly one profile is configured)"`
	Schema  string `json:"schema" jsonschema:"Schema name (defaults to the connection's default schema, usually public)"`
	Table   string `json:"table" jsonschema:"Table name to describe"`
}

type ColumnDesc struct {
	Name       string `json:"name"`
	DataType   string `json:"data_type"`
	IsNullable bool   `json:"is_nullable"`
	IsPrimary  bool   `json:"is_primary_key"`
}

type DescribeTableOutput struct {
	Schema  string       `json:"schema"`
	Table   string       `json:"table"`
	Columns []ColumnDesc `json:"columns"`
}

func (s *SchemaService) DescribeTable(ctx context.Context, in DescribeTableInput) (*DescribeTableOutput, error) {
	if in.Table == "" {
		return nil, apperrors.New(apperrors.KindValidation, in.Profile, "table is required")
	}
	ctx, cancel := callContext(ctx)
	defer cancel()
	ctx, profile, err := prepareToolProfile(ctx, s.DB, in.Profile)
	if err != nil {
		return nil, err
	}
	connID := profileConnectionID(profile)
	pe, err := authorizeAndStart(ctx, connID, profile.Name, profile.Connection.Database, "schema:describe_table", "describe_table "+in.Table, platform.CapConnectionExecuteRead, profile.AllowWrites)
	if err != nil {
		return nil, err
	}
	sess, release, err := s.DB.Acquire(ctx, profile.Name)
	if err != nil {
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "connection_error", err.Error())
		return nil, err
	}
	defer release()
	schema := in.Schema
	if schema == "" {
		if (profile.IsClickHouse() || profile.IsMySQL()) && profile.Connection.Database != "" {
			schema = profile.Connection.Database
		} else {
			schema = sess.Engine.Dialect.DefaultSchema()
		}
	}
	cols, err := sess.Engine.Dialect.DescribeTable(ctx, sess.DB, schema, in.Table)
	if err != nil {
		if db.IsConnectionError(err) {
			s.DB.Invalidate(sess)
		}
		pe.finish(ctx, execFailureStatus(ctx), nil, nil, "database_error", err.Error())
		return nil, apperrors.New(apperrors.KindDatabase, profile.Name, err.Error())
	}
	if len(cols) == 0 {
		pe.finish(ctx, "failure", nil, nil, "not_found", "table not found or not visible")
		return nil, apperrors.New(apperrors.KindValidation, profile.Name, fmt.Sprintf("table %s.%s not found or not visible", schema, in.Table))
	}
	pe.finish(ctx, "success", nil, nil, "", "")
	out := &DescribeTableOutput{Schema: schema, Table: in.Table}
	for _, c := range cols {
		out.Columns = append(out.Columns, ColumnDesc{
			Name: c.Name, DataType: c.DataType, IsNullable: c.IsNullable, IsPrimary: c.IsPrimary,
		})
	}
	return out, nil
}
