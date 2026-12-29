package mcp

import (
	"context"
	"fmt"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/ghrushneshr25/querion/internal/tools"
	"github.com/ghrushneshr25/querion/internal/version"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func NewServer(manager *db.Manager, openSearchManagers ...*opensearch.Manager) *sdkmcp.Server {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "querion",
		Version: version.Version,
	}, nil)
	var osManager *opensearch.Manager
	for _, m := range openSearchManagers {
		if m != nil {
			osManager = m
			break
		}
	}

	schema := &tools.SchemaService{DB: manager}
	queries := &tools.QueryService{DB: manager}

	addTool(server, &sdkmcp.Tool{
		Name:        "list_schemas",
		Description: "List schemas or databases visible to the connection profile (read-only catalog access). Supports PostgreSQL, MySQL, and ClickHouse profiles.",
	}, schema.ListSchemas)

	addTool(server, &sdkmcp.Tool{
		Name:        "list_tables",
		Description: "List tables in a schema or database for a named profile (default schema is public for PostgreSQL and the connection database for MySQL/ClickHouse).",
	}, schema.ListTables)

	addTool(server, &sdkmcp.Tool{
		Name:        "describe_table",
		Description: "Describe columns, types, nullability, and primary key for a table.",
	}, schema.DescribeTable)

	addTool(server, &sdkmcp.Tool{
		Name:        "execute_read_query",
		Description: "Run a single read-only SQL statement (SELECT, SHOW, DESCRIBE, or EXPLAIN) on a profile. DML and DDL are rejected.",
	}, queries.ExecuteRead)

	addTool(server, &sdkmcp.Tool{
		Name:        "execute_write_query",
		Description: "Run INSERT, UPDATE, or DELETE when the profile has allow_writes. DDL is always blocked.",
	}, queries.ExecuteWrite)

	addTool(server, &sdkmcp.Tool{
		Name:        "list_profiles",
		Description: "List connection profiles accessible to the caller with the current configuration generation, effective access level, and enabled state. Never returns secrets.",
	}, func(ctx context.Context, _ struct{}) (*ListProfilesOutput, error) {
		state := manager.StoreState()
		if state == "locked" || state == "corrupt" {
			return nil, apperrors.New(apperrors.KindValidation, "", "connection store is "+state+"; fix access or restore a backup")
		}
		app, actor, accessible, err := tools.AuthorizeListProfiles(ctx)
		if err != nil {
			return nil, err
		}
		hasActor := app != nil
		allowed := map[string]bool{}
		for _, id := range accessible {
			allowed[id] = true
		}
		var visible []config.Profile
		for _, p := range manager.Profiles() {
			if hasActor && accessible != nil && !allowed[p.ID] {
				continue
			}
			visible = append(visible, p)
		}
		levels := map[string]platform.AccessLevel{}
		enabled := map[string]bool{}
		if hasActor && len(visible) > 0 {
			ids := make([]string, 0, len(visible))
			for _, p := range visible {
				ids = append(ids, p.ID)
			}
			var err error
			levels, err = app.ResolveConnectionAccessBatch(ctx, actor, ids)
			if err != nil {
				return nil, err
			}
			enabled, err = app.S.EnabledConnections(ctx, ids)
			if err != nil {
				return nil, err
			}
		}
		out := &ListProfilesOutput{Generation: manager.Generation(), StoreState: state}
		for _, p := range visible {
			info := control.ProfileInfo{
				ID:          p.ID,
				Name:        p.Name,
				Engine:      p.EngineName(),
				Database:    p.Connection.Database,
				AllowWrites: p.AllowWrites,
				MaxRows:     p.MaxRows,
				AccessLevel: "full",
				Enabled:     true,
			}
			if hasActor {
				info.AccessLevel = string(levels[p.ID])
				info.Enabled = enabled[p.ID]
			}
			out.Profiles = append(out.Profiles, info)
		}
		return out, nil
	})

	if osManager != nil && osManager.HasConnections() {
		registerOpenSearchTools(server, osManager)
	}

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
			platform.MarkRequestOutcome(ctx, "failure", "tool_error", err.Error())
			var zero Out
			return nil, zero, err
		}
		return nil, *out, nil
	})
}

func Run(ctx context.Context, manager *db.Manager, openSearchManagers ...*opensearch.Manager) error {
	server := NewServer(manager, openSearchManagers...)
	if err := server.Run(ctx, &sdkmcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return fmt.Errorf("mcp server: %w", err)
	}
	return nil
}
