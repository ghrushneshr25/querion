package opensearch

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	authorization "github.com/ghrushneshr25/querion/internal/common/authorization"
	commonmodels "github.com/ghrushneshr25/querion/internal/common/models"
)

// OperationClass and operation classification constants come from the common
// integration model. OpenSearch uses the same READ/MUTATION values everywhere.
type OperationClass = commonmodels.OperationClass

const (
	ClassRead     = commonmodels.OperationRead
	ClassMutation = commonmodels.OperationMutation
)

// BodyFormat describes the request body encoding for an operation.
type BodyFormat string

const (
	BodyNone   BodyFormat = "none"
	BodyJSON   BodyFormat = "json"
	BodyNDJSON BodyFormat = "ndjson"
)

// Operation is a registered OpenSearch API endpoint and its policy metadata.
type Operation struct {
	Name         string                   `json:"name"`
	Class        OperationClass           `json:"class"`
	Capability   authorization.Capability `json:"capability"`
	Method       string                   `json:"method"`
	Path         string                   `json:"path"`
	BodyFormat   BodyFormat               `json:"body_format"`
	Requires     string                   `json:"requires,omitempty"`
	Description  string                   `json:"description"`
	Required     []string                 `json:"required,omitempty"`
	DefaultQuery map[string]string        `json:"default_query,omitempty"`
}

// Model converts the provider operation descriptor into the common operation
// model used by capability discovery, authorization, and audit events.
func (op Operation) Model() commonmodels.Operation {
	if op.Class == "" {
		op.Class = commonmodels.OperationUnknown
	}
	return commonmodels.Operation{
		ID:            op.Name,
		Name:          op.Name,
		IntegrationID: IntegrationID,
		Category:      string(op.Class),
		Resource:      op.Path,
		Action:        op.Method,
		Class:         op.Class,
		Mutating:      op.Class == ClassMutation,
		Capability:    string(op.Capability),
		Requires:      op.Requires,
		Description:   op.Description,
		Metadata: commonmodels.Metadata{
			"method":      op.Method,
			"path":        op.Path,
			"body_format": string(op.BodyFormat),
			"required":    op.Required,
		},
	}.Normalize()
}

var operationList = []Operation{
	// Cluster discovery and monitoring.
	{Name: "cluster.info", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/", Description: "Cluster name, UUID, version, and distribution"},
	{Name: "cluster.health", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cluster/health", Description: "Cluster health"},
	{Name: "cluster.stats", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cluster/stats", Description: "Cluster statistics"},
	{Name: "cluster.settings.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cluster/settings", Description: "Inspect cluster settings"},
	{Name: "cluster.settings.update", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPut, Path: "/_cluster/settings", BodyFormat: BodyJSON, Description: "Update cluster settings"},
	{Name: "cluster.nodes", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_nodes", Description: "Node information"},
	{Name: "cluster.nodes.stats", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_nodes/stats", Description: "Node statistics"},
	{Name: "cluster.shards", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cat/shards", DefaultQuery: map[string]string{"format": "json"}, Description: "Shard allocation"},
	{Name: "cluster.pending_tasks", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cluster/pending_tasks", Description: "Pending cluster tasks"},
	{Name: "cluster.tasks", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_tasks", Description: "Active tasks"},
	{Name: "cluster.task.cancel", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_tasks/{task_id}/_cancel", Required: []string{"task_id"}, Description: "Cancel a task"},
	{Name: "cluster.recovery", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_recovery", Description: "Recovery information"},
	{Name: "cluster.thread_pool", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cat/thread_pool", DefaultQuery: map[string]string{"format": "json"}, Description: "Thread pool status"},
	{Name: "cluster.reroute", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_cluster/reroute", BodyFormat: BodyJSON, Description: "Cluster reroute"},
	{Name: "cluster.allocation.explain", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_cluster/allocation/explain", Description: "Explain shard allocation"},

	// Index management.
	{Name: "indices.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_cat/indices", DefaultQuery: map[string]string{"format": "json"}, Description: "List indexes"},
	{Name: "indices.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/{index}", Required: []string{"index"}, Description: "Get index information"},
	{Name: "indices.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/{index}", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Create an index"},
	{Name: "indices.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/{index}", Required: []string{"index"}, Description: "Delete an index"},
	{Name: "indices.open", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_open", Required: []string{"index"}, Description: "Open an index"},
	{Name: "indices.close", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_close", Required: []string{"index"}, Description: "Close an index"},
	{Name: "indices.refresh", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_refresh", Required: []string{"index"}, Description: "Refresh an index"},
	{Name: "indices.flush", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_flush", Required: []string{"index"}, Description: "Flush an index"},
	{Name: "indices.clear_cache", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_cache/clear", Required: []string{"index"}, Description: "Clear index cache"},
	{Name: "indices.settings.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/{index}/_settings", Required: []string{"index"}, Description: "Inspect index settings"},
	{Name: "indices.settings.update", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/{index}/_settings", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Update index settings"},
	{Name: "indices.stats", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/{index}/_stats", Required: []string{"index"}, Description: "Index statistics"},
	{Name: "mappings.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/{index}/_mapping", Description: "Inspect index mappings"},
	{Name: "mappings.update", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/{index}/_mapping", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Update index mappings"},
	{Name: "indices.validate_query", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodPost, Path: "/{index}/_validate/query", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Validate a query"},
	{Name: "indices.clone", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_clone/{target}", BodyFormat: BodyJSON, Required: []string{"index", "target"}, Description: "Clone an index"},
	{Name: "indices.split", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_split/{target}", BodyFormat: BodyJSON, Required: []string{"index", "target"}, Description: "Split an index"},
	{Name: "indices.shrink", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{index}/_shrink/{target}", BodyFormat: BodyJSON, Required: []string{"index", "target"}, Description: "Shrink an index"},
	{Name: "indices.rollover", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{alias}/_rollover", BodyFormat: BodyJSON, Required: []string{"alias"}, Description: "Rollover an index alias"},
	{Name: "indices.reindex", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/_reindex", BodyFormat: BodyJSON, Description: "Reindex data"},

	// Search and Query DSL.
	{Name: "search.execute", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_search", BodyFormat: BodyJSON, Description: "Execute Query DSL"},
	{Name: "search.msearch", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/_msearch", BodyFormat: BodyNDJSON, Description: "Execute multi-search"},
	{Name: "search.count", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_count", BodyFormat: BodyJSON, Description: "Count matching documents"},
	{Name: "search.explain", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_explain/{doc_id}", BodyFormat: BodyJSON, Required: []string{"index", "doc_id"}, Description: "Explain document scoring"},
	{Name: "search.validate", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_validate/query", BodyFormat: BodyJSON, Description: "Validate a query"},
	{Name: "search.analyze", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/_analyze", BodyFormat: BodyJSON, Description: "Analyze text"},
	{Name: "search.profile", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_search", BodyFormat: BodyJSON, DefaultQuery: map[string]string{"profile": "true"}, Description: "Profile a search query"},
	{Name: "search.pit.create", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/{index}/_search/point_in_time", BodyFormat: BodyJSON, Description: "Create a point-in-time search context"},
	{Name: "search.pit.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_search/point_in_time", Description: "Delete point-in-time search contexts"},
	{Name: "search.scroll", Class: ClassRead, Capability: authorization.CapOpenSearchSearchExecute, Method: http.MethodPost, Path: "/_search/scroll", BodyFormat: BodyJSON, Description: "Continue a scroll search"},
	{Name: "search.scroll.clear", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_search/scroll", BodyFormat: BodyJSON, Description: "Clear scroll contexts"},

	// Documents and bulk operations.
	{Name: "documents.get", Class: ClassRead, Capability: authorization.CapOpenSearchDocumentRead, Method: http.MethodGet, Path: "/{index}/_doc/{doc_id}", Required: []string{"index", "doc_id"}, Description: "Get a document"},
	{Name: "documents.exists", Class: ClassRead, Capability: authorization.CapOpenSearchDocumentRead, Method: http.MethodHead, Path: "/{index}/_doc/{doc_id}", Required: []string{"index", "doc_id"}, Description: "Check whether a document exists"},
	{Name: "documents.mget", Class: ClassRead, Capability: authorization.CapOpenSearchDocumentRead, Method: http.MethodPost, Path: "/_mget", BodyFormat: BodyJSON, Description: "Get multiple documents"},
	{Name: "documents.index", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPut, Path: "/{index}/_doc/{doc_id}", BodyFormat: BodyJSON, Required: []string{"index", "doc_id"}, Description: "Index a document with an ID"},
	{Name: "documents.create", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_doc", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Create a document with an auto-generated ID"},
	{Name: "documents.create_with_id", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_doc/{doc_id}", BodyFormat: BodyJSON, Required: []string{"index", "doc_id"}, Description: "Create a document with an ID"},
	{Name: "documents.update", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_update/{doc_id}", BodyFormat: BodyJSON, Required: []string{"index", "doc_id"}, Description: "Update a document"},
	{Name: "documents.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodDelete, Path: "/{index}/_doc/{doc_id}", Required: []string{"index", "doc_id"}, Description: "Delete a document"},
	{Name: "documents.update_by_query", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_update_by_query", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Update documents matching a query"},
	{Name: "documents.delete_by_query", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_delete_by_query", BodyFormat: BodyJSON, Required: []string{"index"}, Description: "Delete documents matching a query"},
	{Name: "documents.bulk", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/_bulk", BodyFormat: BodyNDJSON, Description: "Execute bulk operations"},
	{Name: "documents.bulk_index", Class: ClassMutation, Capability: authorization.CapOpenSearchDocumentWrite, Method: http.MethodPost, Path: "/{index}/_bulk", BodyFormat: BodyNDJSON, Required: []string{"index"}, Description: "Execute bulk operations for one index"},

	// Aliases.
	{Name: "aliases.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_cat/aliases", DefaultQuery: map[string]string{"format": "json"}, Description: "List aliases"},
	{Name: "aliases.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/{index}/_alias", Description: "Inspect aliases"},
	{Name: "aliases.update", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/_aliases", BodyFormat: BodyJSON, Description: "Perform alias actions"},
	{Name: "aliases.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/{index}/_alias/{alias}", BodyFormat: BodyJSON, Required: []string{"index", "alias"}, Description: "Create an alias"},
	{Name: "aliases.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/{index}/_alias/{alias}", Required: []string{"index", "alias"}, Description: "Delete an alias"},

	// Templates and component templates.
	{Name: "templates.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_index_template", Description: "List index templates"},
	{Name: "templates.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_index_template/{template}", Required: []string{"template"}, Description: "Get an index template"},
	{Name: "templates.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/_index_template/{template}", BodyFormat: BodyJSON, Required: []string{"template"}, Description: "Create or update an index template"},
	{Name: "templates.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_index_template/{template}", Required: []string{"template"}, Description: "Delete an index template"},
	{Name: "component_templates.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_component_template", Description: "List component templates"},
	{Name: "component_templates.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_component_template/{template}", Required: []string{"template"}, Description: "Get a component template"},
	{Name: "component_templates.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/_component_template/{template}", BodyFormat: BodyJSON, Required: []string{"template"}, Description: "Create or update a component template"},
	{Name: "component_templates.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_component_template/{template}", Required: []string{"template"}, Description: "Delete a component template"},

	// Data streams.
	{Name: "data_streams.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_data_stream", Description: "List data streams"},
	{Name: "data_streams.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_data_stream/{data_stream}", Required: []string{"data_stream"}, Description: "Get a data stream"},
	{Name: "data_streams.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/_data_stream/{data_stream}", Required: []string{"data_stream"}, Description: "Create a data stream"},
	{Name: "data_streams.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_data_stream/{data_stream}", Required: []string{"data_stream"}, Description: "Delete a data stream"},
	{Name: "data_streams.rollover", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPost, Path: "/{data_stream}/_rollover", Required: []string{"data_stream"}, Description: "Rollover a data stream"},

	// Ingest pipelines.
	{Name: "ingest.list", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_ingest/pipeline", Description: "List ingest pipelines"},
	{Name: "ingest.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_ingest/pipeline/{pipeline_id}", Required: []string{"pipeline_id"}, Description: "Get an ingest pipeline"},
	{Name: "ingest.simulate", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodPost, Path: "/_ingest/pipeline/_simulate", BodyFormat: BodyJSON, Description: "Simulate an ingest pipeline"},
	{Name: "ingest.create", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPut, Path: "/_ingest/pipeline/{pipeline_id}", BodyFormat: BodyJSON, Required: []string{"pipeline_id"}, Description: "Create or update an ingest pipeline"},
	{Name: "ingest.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodDelete, Path: "/_ingest/pipeline/{pipeline_id}", Required: []string{"pipeline_id"}, Description: "Delete an ingest pipeline"},

	// Snapshots and restore.
	{Name: "snapshots.repositories.list", Class: ClassRead, Capability: authorization.CapOpenSearchSnapshotRead, Method: http.MethodGet, Path: "/_snapshot", Description: "List snapshot repositories"},
	{Name: "snapshots.repositories.get", Class: ClassRead, Capability: authorization.CapOpenSearchSnapshotRead, Method: http.MethodGet, Path: "/_snapshot/{repository}", Required: []string{"repository"}, Description: "Get snapshot repository"},
	{Name: "snapshots.repositories.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSnapshotManage, Method: http.MethodPut, Path: "/_snapshot/{repository}", BodyFormat: BodyJSON, Required: []string{"repository"}, Description: "Register a snapshot repository"},
	{Name: "snapshots.repositories.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSnapshotManage, Method: http.MethodDelete, Path: "/_snapshot/{repository}", Required: []string{"repository"}, Description: "Delete a snapshot repository"},
	{Name: "snapshots.list", Class: ClassRead, Capability: authorization.CapOpenSearchSnapshotRead, Method: http.MethodGet, Path: "/_snapshot/{repository}/_all", Required: []string{"repository"}, Description: "List snapshots"},
	{Name: "snapshots.get", Class: ClassRead, Capability: authorization.CapOpenSearchSnapshotRead, Method: http.MethodGet, Path: "/_snapshot/{repository}/{snapshot}", Required: []string{"repository", "snapshot"}, Description: "Inspect a snapshot"},
	{Name: "snapshots.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSnapshotManage, Method: http.MethodPut, Path: "/_snapshot/{repository}/{snapshot}", BodyFormat: BodyJSON, Required: []string{"repository", "snapshot"}, Description: "Create a snapshot"},
	{Name: "snapshots.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSnapshotManage, Method: http.MethodDelete, Path: "/_snapshot/{repository}/{snapshot}", Required: []string{"repository", "snapshot"}, Description: "Delete a snapshot"},
	{Name: "snapshots.restore", Class: ClassMutation, Capability: authorization.CapOpenSearchSnapshotManage, Method: http.MethodPost, Path: "/_snapshot/{repository}/{snapshot}/_restore", BodyFormat: BodyJSON, Required: []string{"repository", "snapshot"}, Description: "Restore a snapshot"},
	{Name: "snapshots.status", Class: ClassRead, Capability: authorization.CapOpenSearchSnapshotRead, Method: http.MethodGet, Path: "/_snapshot/_status", Description: "Snapshot status"},

	// Security (capability-gated).
	{Name: "security.users.list", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/internalusers", Requires: "security", Description: "List security users"},
	{Name: "security.users.get", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/internalusers/{username}", Requires: "security", Required: []string{"username"}, Description: "Get a security user"},
	{Name: "security.users.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodPut, Path: "/_plugins/_security/api/internalusers/{username}", Requires: "security", BodyFormat: BodyJSON, Required: []string{"username"}, Description: "Create or update a security user"},
	{Name: "security.users.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodDelete, Path: "/_plugins/_security/api/internalusers/{username}", Requires: "security", Required: []string{"username"}, Description: "Delete a security user"},
	{Name: "security.roles.list", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/roles", Requires: "security", Description: "List security roles"},
	{Name: "security.roles.get", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/roles/{role}", Requires: "security", Required: []string{"role"}, Description: "Get a security role"},
	{Name: "security.roles.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodPut, Path: "/_plugins/_security/api/roles/{role}", Requires: "security", BodyFormat: BodyJSON, Required: []string{"role"}, Description: "Create or update a security role"},
	{Name: "security.roles.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodDelete, Path: "/_plugins/_security/api/roles/{role}", Requires: "security", Required: []string{"role"}, Description: "Delete a security role"},
	{Name: "security.role_mappings.list", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/rolesmapping", Requires: "security", Description: "List role mappings"},
	{Name: "security.role_mappings.get", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/rolesmapping/{role}", Requires: "security", Required: []string{"role"}, Description: "Get a role mapping"},
	{Name: "security.role_mappings.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodPut, Path: "/_plugins/_security/api/rolesmapping/{role}", Requires: "security", BodyFormat: BodyJSON, Required: []string{"role"}, Description: "Create or update a role mapping"},
	{Name: "security.role_mappings.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodDelete, Path: "/_plugins/_security/api/rolesmapping/{role}", Requires: "security", Required: []string{"role"}, Description: "Delete a role mapping"},
	{Name: "security.tenants.list", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/tenants", Requires: "security", Description: "List tenants"},
	{Name: "security.tenants.get", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/tenants/{tenant}", Requires: "security", Required: []string{"tenant"}, Description: "Get a tenant"},
	{Name: "security.tenants.create", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodPut, Path: "/_plugins/_security/api/tenants/{tenant}", Requires: "security", BodyFormat: BodyJSON, Required: []string{"tenant"}, Description: "Create or update a tenant"},
	{Name: "security.tenants.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodDelete, Path: "/_plugins/_security/api/tenants/{tenant}", Requires: "security", Required: []string{"tenant"}, Description: "Delete a tenant"},
	{Name: "security.config.get", Class: ClassRead, Capability: authorization.CapOpenSearchSecurityRead, Method: http.MethodGet, Path: "/_plugins/_security/api/securityconfig", Requires: "security", Description: "Inspect security configuration"},
	{Name: "security.config.update", Class: ClassMutation, Capability: authorization.CapOpenSearchSecurityManage, Method: http.MethodPut, Path: "/_plugins/_security/api/securityconfig/config", Requires: "security", BodyFormat: BodyJSON, Description: "Update security configuration"},

	// Advanced, plugin-dependent capabilities.
	{Name: "ism.policies.list", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_plugins/_ism/policies", Requires: "ism", Description: "List ISM policies"},
	{Name: "ism.policies.get", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_plugins/_ism/policies/{policy_id}", Requires: "ism", Required: []string{"policy_id"}, Description: "Get an ISM policy"},
	{Name: "ism.policies.create", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodPut, Path: "/_plugins/_ism/policies/{policy_id}", Requires: "ism", BodyFormat: BodyJSON, Required: []string{"policy_id"}, Description: "Create or update an ISM policy"},
	{Name: "ism.policies.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchIndexManage, Method: http.MethodDelete, Path: "/_plugins/_ism/policies/{policy_id}", Requires: "ism", Required: []string{"policy_id"}, Description: "Delete an ISM policy"},
	{Name: "ism.explain", Class: ClassRead, Capability: authorization.CapOpenSearchIndexRead, Method: http.MethodGet, Path: "/_plugins/_ism/explain/{index}", Requires: "ism", Required: []string{"index"}, Description: "Explain ISM state for an index"},
	{Name: "transforms.list", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_transform", Requires: "transform", Description: "List transforms"},
	{Name: "transforms.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_transform/{transform_id}", Requires: "transform", Required: []string{"transform_id"}, Description: "Get a transform"},
	{Name: "transforms.create", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPut, Path: "/_plugins/_transform/{transform_id}", Requires: "transform", BodyFormat: BodyJSON, Required: []string{"transform_id"}, Description: "Create or update a transform"},
	{Name: "transforms.start", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_plugins/_transform/{transform_id}/_start", Requires: "transform", Required: []string{"transform_id"}, Description: "Start a transform"},
	{Name: "transforms.stop", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_plugins/_transform/{transform_id}/_stop", Requires: "transform", Required: []string{"transform_id"}, Description: "Stop a transform"},
	{Name: "transforms.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodDelete, Path: "/_plugins/_transform/{transform_id}", Requires: "transform", Required: []string{"transform_id"}, Description: "Delete a transform"},
	{Name: "alerting.monitors.list", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_alerting/monitors", Requires: "alerting", Description: "List alerting monitors"},
	{Name: "alerting.monitors.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_alerting/monitors/{monitor_id}", Requires: "alerting", Required: []string{"monitor_id"}, Description: "Get an alerting monitor"},
	{Name: "alerting.monitors.create", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_plugins/_alerting/monitors", Requires: "alerting", BodyFormat: BodyJSON, Description: "Create an alerting monitor"},
	{Name: "alerting.monitors.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodDelete, Path: "/_plugins/_alerting/monitors/{monitor_id}", Requires: "alerting", Required: []string{"monitor_id"}, Description: "Delete an alerting monitor"},
	{Name: "anomaly.detectors.list", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_anomaly_detection/detectors", Requires: "anomaly_detection", Description: "List anomaly detectors"},
	{Name: "anomaly.detectors.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_anomaly_detection/detectors/{detector_id}", Requires: "anomaly_detection", Required: []string{"detector_id"}, Description: "Get an anomaly detector"},
	{Name: "anomaly.detectors.create", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodPost, Path: "/_plugins/_anomaly_detection/detectors", Requires: "anomaly_detection", BodyFormat: BodyJSON, Description: "Create an anomaly detector"},
	{Name: "anomaly.detectors.delete", Class: ClassMutation, Capability: authorization.CapOpenSearchClusterManage, Method: http.MethodDelete, Path: "/_plugins/_anomaly_detection/detectors/{detector_id}", Requires: "anomaly_detection", Required: []string{"detector_id"}, Description: "Delete an anomaly detector"},
	{Name: "ml.models.list", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_ml/models", Requires: "ml", Description: "List ML models"},
	{Name: "ml.models.get", Class: ClassRead, Capability: authorization.CapOpenSearchClusterRead, Method: http.MethodGet, Path: "/_plugins/_ml/models/{model_id}", Requires: "ml", Required: []string{"model_id"}, Description: "Get an ML model"},
}

var operationsByName map[string]Operation

func init() {
	operationsByName = make(map[string]Operation, len(operationList))
	for _, op := range operationList {
		if op.BodyFormat == "" {
			op.BodyFormat = BodyNone
		}
		if op.Method == "" {
			op.Method = http.MethodGet
		}
		if _, dup := operationsByName[op.Name]; dup {
			panic("opensearch: duplicate operation " + op.Name)
		}
		operationsByName[op.Name] = op
	}
}

// OperationByName resolves a registered operation. Unknown operations are
// rejected by callers.
func OperationByName(name string) (Operation, bool) {
	op, ok := operationsByName[strings.TrimSpace(name)]
	return op, ok
}

// RegisteredOperations returns all operations in deterministic order.
func RegisteredOperations() []Operation {
	out := make([]Operation, len(operationList))
	copy(out, operationList)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// BuildPath expands an operation path template. Optional path parameters with
// empty values remove that segment (for example /{index}/_search becomes
// /_search). All values are path-escaped.
func BuildPath(op Operation, params map[string]string) (string, error) {
	for _, name := range op.Required {
		if strings.TrimSpace(params[name]) == "" {
			return "", &Error{Kind: KindValidation, Code: "missing_parameter", Message: fmt.Sprintf("operation %s requires parameter %q", op.Name, name), HTTPStatus: http.StatusBadRequest}
		}
	}
	segments := strings.Split(strings.TrimPrefix(op.Path, "/"), "/")
	out := make([]string, 0, len(segments))
	if op.Path == "/" {
		return "/", nil
	}
	seen := map[string]bool{}
	for _, seg := range segments {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
			seen[name] = true
			val, ok := params[name]
			if !ok || strings.TrimSpace(val) == "" {
				continue
			}
			if strings.ContainsAny(val, "\x00\r\n") {
				return "", &Error{Kind: KindValidation, Code: "invalid_parameter", Message: fmt.Sprintf("parameter %q contains control characters", name), HTTPStatus: http.StatusBadRequest}
			}
			out = append(out, url.PathEscape(strings.TrimSpace(val)))
			continue
		}
		out = append(out, seg)
	}
	for _, name := range op.Required {
		if !seen[name] {
			return "", errors.New("operation registry error: required parameter not present in path")
		}
	}
	return "/" + strings.Join(out, "/"), nil
}
