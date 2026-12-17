package tools

import (
	"context"
	"fmt"

	"github.com/ghrushneshr25/querion/internal/apperrors"
	"github.com/ghrushneshr25/querion/internal/db"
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
	sess, release, err := s.DB.Acquire(ctx, in.Profile)
	if err != nil {
		return nil, err
	}
	defer release()
	schemas, err := sess.Engine.Dialect.ListSchemas(ctx, sess.DB)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, in.Profile, err.Error())
	}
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
	sess, release, err := s.DB.Acquire(ctx, in.Profile)
	if err != nil {
		return nil, err
	}
	defer release()
	schema := in.Schema
	if schema == "" {
		schema = sess.Engine.Dialect.DefaultSchema()
	}
	tables, err := sess.Engine.Dialect.ListTables(ctx, sess.DB, schema)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, in.Profile, err.Error())
	}
	return &ListTablesOutput{Tables: tables}, nil
}

type DescribeTableInput struct {
	Profile string `json:"profile"`
	Schema  string `json:"schema"`
	Table   string `json:"table"`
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
	sess, release, err := s.DB.Acquire(ctx, in.Profile)
	if err != nil {
		return nil, err
	}
	defer release()
	schema := in.Schema
	if schema == "" {
		schema = sess.Engine.Dialect.DefaultSchema()
	}

	cols, err := sess.Engine.Dialect.DescribeTable(ctx, sess.DB, schema, in.Table)
	if err != nil {
		return nil, apperrors.New(apperrors.KindDatabase, in.Profile, err.Error())
	}
	if len(cols) == 0 {
		return nil, apperrors.New(apperrors.KindValidation, in.Profile, fmt.Sprintf("table %s.%s not found or not visible", schema, in.Table))
	}
	out := &DescribeTableOutput{Schema: schema, Table: in.Table}
	for _, c := range cols {
		out.Columns = append(out.Columns, ColumnDesc{
			Name: c.Name, DataType: c.DataType, IsNullable: c.IsNullable, IsPrimary: c.IsPrimary,
		})
	}
	return out, nil
}
