package mcp

import (
	"context"
	"fmt"

	"github.com/ghrushneshr25/querion/internal/apperrors"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/tools"
	"github.com/ghrushneshr25/querion/internal/version"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func NewServer(manager *db.Manager) *sdkmcp.Server {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "querion",
		Version: version.Version,
	}, nil)

	schema := &tools.SchemaService{DB: manager}
	queries := &tools.QueryService{DB: manager}

	addTool(server, &sdkmcp.Tool{
		Name:        "list_schemas",
		Description: "List PostgreSQL schemas visible to the connection profile (read-only catalog access).",
	}, schema.ListSchemas)

	addTool(server, &sdkmcp.Tool{
		Name:        "list_tables",
		Description: "List base tables in a schema for a named profile (default schema public).",
	}, schema.ListTables)

	addTool(server, &sdkmcp.Tool{
		Name:        "describe_table",
		Description: "Describe columns, types, nullability, and primary key for a table.",
	}, schema.DescribeTable)

	addTool(server, &sdkmcp.Tool{
		Name:        "execute_read_query",
		Description: "Run a single SELECT or EXPLAIN on a profile. DML and DDL are rejected.",
	}, queries.ExecuteRead)

	addTool(server, &sdkmcp.Tool{
		Name:        "execute_write_query",
		Description: "Run INSERT, UPDATE, or DELETE when the profile has allow_writes. DDL is always blocked.",
	}, queries.ExecuteWrite)

	addTool(server, &sdkmcp.Tool{
		Name:        "list_profiles",
		Description: "List configured connection profiles and the current configuration generation. Never returns secrets.",
	}, func(_ context.Context, _ struct{}) (*ListProfilesOutput, error) {
		state := manager.StoreState()
		if state == "locked" || state == "corrupt" {
			return nil, apperrors.New(apperrors.KindValidation, "", "connection store is "+state+"; fix access or restore a backup")
		}
		out := &ListProfilesOutput{Generation: manager.Generation(), StoreState: state}
		for _, p := range manager.Profiles() {
			out.Profiles = append(out.Profiles, control.ProfileInfo{
				ID:          p.ID,
				Name:        p.Name,
				Engine:      p.EngineName(),
				Database:    p.Connection.Database,
				AllowWrites: p.AllowWrites,
				MaxRows:     p.MaxRows,
			})
		}
		return out, nil
	})

	return server
}

type ListProfilesOutput struct {
	Generation int                   `json:"generation"`
	StoreState string                `json:"store_state"`
	Profiles   []control.ProfileInfo `json:"profiles"`
}

func addTool[In, Out any](server *sdkmcp.Server, tool *sdkmcp.Tool, handle func(context.Context, In) (*Out, error)) {
	sdkmcp.AddTool(server, tool, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in In) (*sdkmcp.CallToolResult, Out, error) {
		out, err := handle(ctx, in)
		if err != nil {
			var zero Out
			return nil, zero, err
		}
		return nil, *out, nil
	})
}

func Run(ctx context.Context, manager *db.Manager) error {
	server := NewServer(manager)
	if err := server.Run(ctx, &sdkmcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return fmt.Errorf("mcp server: %w", err)
	}
	return nil
}
