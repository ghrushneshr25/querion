package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type osConnectionInput struct {
	Connection string `json:"connection" jsonschema:"OpenSearch connection ID or name"`
}

type osIndexInput struct {
	Connection string `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string `json:"index,omitempty" jsonschema:"Target index, alias, or data stream"`
}

type osGetDocumentInput struct {
	Connection string `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string `json:"index" jsonschema:"Index name"`
	DocumentID string `json:"document_id" jsonschema:"Document ID"`
}

type osSearchInput struct {
	Connection  string            `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index       string            `json:"index,omitempty" jsonschema:"Target index (optional; omit to search all indexes)"`
	Body        map[string]any    `json:"body,omitempty" jsonschema:"OpenSearch Query DSL JSON request body"`
	QueryParams map[string]string `json:"query_params,omitempty" jsonschema:"Optional URL query parameters"`
}

type osDocumentInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string         `json:"index" jsonschema:"Index name"`
	DocumentID string         `json:"document_id,omitempty" jsonschema:"Document ID"`
	Body       map[string]any `json:"body" jsonschema:"Document JSON body"`
}

type osDeleteDocumentInput struct {
	Connection string `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string `json:"index" jsonschema:"Index name"`
	DocumentID string `json:"document_id" jsonschema:"Document ID"`
}

type osCreateIndexInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string         `json:"index" jsonschema:"Index name"`
	Body       map[string]any `json:"body,omitempty" jsonschema:"Optional index settings and mappings"`
}

type osBulkInput struct {
	Connection  string            `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index       string            `json:"index,omitempty" jsonschema:"Optional default index for bulk items"`
	Operations  []map[string]any  `json:"operations,omitempty" jsonschema:"Bulk action/source JSON lines in order"`
	RawBody     string            `json:"raw_body,omitempty" jsonschema:"Optional raw NDJSON bulk body"`
	QueryParams map[string]string `json:"query_params,omitempty" jsonschema:"Optional URL query parameters"`
}

type osMappingInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Index      string         `json:"index" jsonschema:"Index name"`
	Body       map[string]any `json:"body" jsonschema:"Mapping definition"`
}

type osAliasInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Body       map[string]any `json:"body" jsonschema:"Alias action payload for _aliases"`
}

type osPipelineInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	PipelineID string         `json:"pipeline_id" jsonschema:"Ingest pipeline ID"`
	Body       map[string]any `json:"body" jsonschema:"Pipeline definition"`
}

type osSnapshotInput struct {
	Connection string         `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Repository string         `json:"repository" jsonschema:"Snapshot repository name"`
	Snapshot   string         `json:"snapshot" jsonschema:"Snapshot name"`
	Body       map[string]any `json:"body,omitempty" jsonschema:"Optional snapshot or restore body"`
}

type osOperationInput struct {
	Connection string            `json:"connection" jsonschema:"OpenSearch connection ID or name"`
	Operation  string            `json:"operation" jsonschema:"Registered OpenSearch operation name, for example cluster.settings.get or security.users.list"`
	Params     map[string]string `json:"params,omitempty" jsonschema:"Path parameters required by the operation"`
	Query      map[string]string `json:"query,omitempty" jsonschema:"URL query parameters"`
	Body       any               `json:"body,omitempty" jsonschema:"Optional JSON body"`
	RawBody    string            `json:"raw_body,omitempty" jsonschema:"Optional raw request body (for NDJSON operations)"`
}

type osToolOutput struct {
	Operation      string `json:"operation"`
	Class          string `json:"class"`
	Capability     string `json:"capability"`
	AllowWrites    bool   `json:"allow_writes"`
	StatusCode     int    `json:"status_code"`
	DurationMS     int64  `json:"duration_ms"`
	PartialFailure bool   `json:"partial_failure,omitempty"`
	Body           any    `json:"body,omitempty"`
}

type osOperationInfo struct {
	Name        string `json:"name"`
	Class       string `json:"class"`
	Capability  string `json:"capability"`
	Method      string `json:"method"`
	Description string `json:"description"`
	Requires    string `json:"requires,omitempty"`
}

type osOperationsOutput struct {
	Operations []osOperationInfo `json:"operations"`
}

func executeOS(ctx context.Context, manager *opensearch.Manager, connection, operation string, params, query map[string]string, body []byte) (*osToolOutput, error) {
	resp, err := manager.Execute(ctx, opensearch.Request{
		Connection: connection, Operation: operation, Params: params, Query: query, Body: body,
	})
	if err != nil {
		return nil, err
	}
	var decoded any
	if len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, &decoded); err != nil {
			decoded = string(resp.Body)
		}
	}
	return &osToolOutput{
		Operation: resp.Operation, Class: string(resp.Class), Capability: resp.Capability,
		AllowWrites: resp.AllowWrites, StatusCode: resp.StatusCode, DurationMS: resp.DurationMS,
		PartialFailure: resp.PartialFailure, Body: decoded,
	}, nil
}

func marshalBody(v any) []byte {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

func registerOpenSearchTools(server *sdkmcp.Server, manager *opensearch.Manager) {
	if manager == nil {
		return
	}
	addTool(server, &sdkmcp.Tool{Name: "opensearch_cluster_info", Description: "Get OpenSearch cluster name, UUID, version, and distribution."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "cluster.info", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_cluster_health", Description: "Get OpenSearch cluster health."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "cluster.health", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_get_cluster_stats", Description: "Get OpenSearch cluster statistics."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "cluster.stats", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_list_indices", Description: "List indexes in the connected OpenSearch cluster."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "indices.list", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_get_index", Description: "Get settings and mappings for an OpenSearch index."}, func(ctx context.Context, in osIndexInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "indices.get", map[string]string{"index": in.Index}, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_get_mappings", Description: "Inspect mappings for an index or all indexes."}, func(ctx context.Context, in osIndexInput) (*osToolOutput, error) {
		params := map[string]string{}
		if in.Index != "" {
			params["index"] = in.Index
		}
		return executeOS(ctx, manager, in.Connection, "mappings.get", params, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_search", Description: "Execute an OpenSearch Query DSL search request."}, func(ctx context.Context, in osSearchInput) (*osToolOutput, error) {
		params := map[string]string{}
		if in.Index != "" {
			params["index"] = in.Index
		}
		return executeOS(ctx, manager, in.Connection, "search.execute", params, in.QueryParams, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_count", Description: "Count documents matching an OpenSearch query."}, func(ctx context.Context, in osSearchInput) (*osToolOutput, error) {
		params := map[string]string{}
		if in.Index != "" {
			params["index"] = in.Index
		}
		return executeOS(ctx, manager, in.Connection, "search.count", params, in.QueryParams, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_get_document", Description: "Retrieve a document by index and document ID."}, func(ctx context.Context, in osGetDocumentInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "documents.get", map[string]string{"index": in.Index, "doc_id": in.DocumentID}, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_get_aliases", Description: "Inspect OpenSearch aliases for an index or all indexes."}, func(ctx context.Context, in osIndexInput) (*osToolOutput, error) {
		params := map[string]string{}
		if in.Index != "" {
			params["index"] = in.Index
		}
		return executeOS(ctx, manager, in.Connection, "aliases.get", params, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_list_templates", Description: "List OpenSearch index templates."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "templates.list", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_list_data_streams", Description: "List OpenSearch data streams."}, func(ctx context.Context, in osConnectionInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "data_streams.list", nil, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_create_index", Description: "Create an OpenSearch index (mutation; requires allow_writes)."}, func(ctx context.Context, in osCreateIndexInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "indices.create", map[string]string{"index": in.Index}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_delete_index", Description: "Delete an OpenSearch index (mutation; requires allow_writes)."}, func(ctx context.Context, in osIndexInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "indices.delete", map[string]string{"index": in.Index}, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_create_document", Description: "Create or index a document (mutation; requires allow_writes)."}, func(ctx context.Context, in osDocumentInput) (*osToolOutput, error) {
		op := "documents.create"
		params := map[string]string{"index": in.Index}
		if in.DocumentID != "" {
			op = "documents.create_with_id"
			params["doc_id"] = in.DocumentID
		}
		return executeOS(ctx, manager, in.Connection, op, params, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_update_document", Description: "Update a document (mutation; requires allow_writes)."}, func(ctx context.Context, in osDocumentInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "documents.update", map[string]string{"index": in.Index, "doc_id": in.DocumentID}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_delete_document", Description: "Delete a document (mutation; requires allow_writes)."}, func(ctx context.Context, in osDeleteDocumentInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "documents.delete", map[string]string{"index": in.Index, "doc_id": in.DocumentID}, nil, nil)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_bulk", Description: "Execute a bulk request (mutation; requires allow_writes)."}, func(ctx context.Context, in osBulkInput) (*osToolOutput, error) {
		op := "documents.bulk"
		params := map[string]string{}
		if in.Index != "" {
			op = "documents.bulk_index"
			params["index"] = in.Index
		}
		var body []byte
		if strings.TrimSpace(in.RawBody) != "" {
			body = []byte(in.RawBody)
		} else {
			var b strings.Builder
			for _, item := range in.Operations {
				raw, err := json.Marshal(item)
				if err != nil {
					return nil, err
				}
				b.Write(raw)
				b.WriteByte('\n')
			}
			body = []byte(b.String())
		}
		return executeOS(ctx, manager, in.Connection, op, params, in.QueryParams, body)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_update_mapping", Description: "Update index mappings (mutation; requires allow_writes)."}, func(ctx context.Context, in osMappingInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "mappings.update", map[string]string{"index": in.Index}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_manage_alias", Description: "Perform alias actions via _aliases (mutation; requires allow_writes)."}, func(ctx context.Context, in osAliasInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "aliases.update", nil, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_create_pipeline", Description: "Create or update an ingest pipeline (mutation; requires allow_writes)."}, func(ctx context.Context, in osPipelineInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "ingest.create", map[string]string{"pipeline_id": in.PipelineID}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_create_snapshot", Description: "Create a snapshot (mutation; requires allow_writes)."}, func(ctx context.Context, in osSnapshotInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "snapshots.create", map[string]string{"repository": in.Repository, "snapshot": in.Snapshot}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_restore_snapshot", Description: "Restore a snapshot (mutation; requires allow_writes)."}, func(ctx context.Context, in osSnapshotInput) (*osToolOutput, error) {
		return executeOS(ctx, manager, in.Connection, "snapshots.restore", map[string]string{"repository": in.Repository, "snapshot": in.Snapshot}, nil, marshalBody(in.Body))
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_operation", Description: "Execute any registered OpenSearch operation (mutation operations require allow_writes and capability support)."}, func(ctx context.Context, in osOperationInput) (*osToolOutput, error) {
		var body []byte
		if in.RawBody != "" {
			body = []byte(in.RawBody)
		} else if in.Body != nil {
			body = marshalBody(in.Body)
		}
		return executeOS(ctx, manager, in.Connection, in.Operation, in.Params, in.Query, body)
	})
	addTool(server, &sdkmcp.Tool{Name: "opensearch_list_operations", Description: "List registered OpenSearch operations with class, permission, and method metadata."}, func(ctx context.Context, _ struct{}) (*osOperationsOutput, error) {
		ops := opensearch.RegisteredOperations()
		out := &osOperationsOutput{Operations: make([]osOperationInfo, 0, len(ops))}
		for _, op := range ops {
			out.Operations = append(out.Operations, osOperationInfo{
				Name: op.Name, Class: string(op.Class), Capability: string(op.Capability),
				Method: op.Method, Description: op.Description, Requires: op.Requires,
			})
		}
		return out, nil
	})
}
