INSERT INTO scopes (name, description) VALUES
  ('opensearch.connection.view', 'View OpenSearch connection configuration'),
  ('opensearch.connection.manage', 'Create and modify OpenSearch connections and read/write policy'),
  ('opensearch.search.execute', 'Execute OpenSearch Query DSL and search utilities'),
  ('opensearch.document.read', 'Read OpenSearch documents, mappings, aliases, and metadata'),
  ('opensearch.document.write', 'Create, update, delete, and bulk mutate OpenSearch documents'),
  ('opensearch.index.read', 'Inspect OpenSearch indexes, templates, data streams, and ingest pipelines'),
  ('opensearch.index.manage', 'Manage OpenSearch indexes, mappings, aliases, templates, data streams, and pipelines'),
  ('opensearch.cluster.read', 'Inspect OpenSearch cluster health, settings, nodes, shards, and tasks'),
  ('opensearch.cluster.manage', 'Modify OpenSearch cluster settings and administrative state'),
  ('opensearch.snapshot.read', 'Inspect OpenSearch snapshot repositories and snapshots'),
  ('opensearch.snapshot.manage', 'Create, delete, and restore OpenSearch snapshots'),
  ('opensearch.security.read', 'Inspect OpenSearch security configuration'),
  ('opensearch.security.manage', 'Modify OpenSearch security configuration'),
  ('opensearch.audit.read', 'View OpenSearch operation audit history')
ON CONFLICT (name) DO NOTHING;

INSERT INTO role_scopes (role_name, scope) VALUES
  ('developer', 'opensearch.connection.view'),
  ('developer', 'opensearch.search.execute'),
  ('developer', 'opensearch.document.read'),
  ('developer', 'opensearch.document.write'),
  ('developer', 'opensearch.index.read'),
  ('developer', 'opensearch.index.manage'),
  ('developer', 'opensearch.cluster.read'),
  ('developer', 'opensearch.cluster.manage'),
  ('developer', 'opensearch.snapshot.read'),
  ('developer', 'opensearch.snapshot.manage'),
  ('developer', 'opensearch.security.read'),
  ('developer', 'opensearch.audit.read'),
  ('read_only', 'opensearch.connection.view'),
  ('read_only', 'opensearch.search.execute'),
  ('read_only', 'opensearch.document.read'),
  ('read_only', 'opensearch.index.read'),
  ('read_only', 'opensearch.cluster.read'),
  ('read_only', 'opensearch.snapshot.read'),
  ('read_only', 'opensearch.security.read'),
  ('read_only', 'opensearch.audit.read')
ON CONFLICT (role_name, scope) DO NOTHING;
