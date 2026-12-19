package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/spf13/cobra"
)

var openSearchOperationAliases = map[string]string{
	"search":        "search.execute",
	"count":         "search.count",
	"msearch":       "search.msearch",
	"health":        "cluster.health",
	"cluster":       "cluster.info",
	"stats":         "cluster.stats",
	"indices":       "indices.list",
	"mappings":      "mappings.get",
	"aliases":       "aliases.get",
	"templates":     "templates.list",
	"pipelines":     "ingest.list",
	"data-streams":  "data_streams.list",
	"snapshots":     "snapshots.repositories.list",
	"users":         "security.users.list",
	"roles":         "security.roles.list",
	"role-mappings": "security.role_mappings.list",
}

func normalizeOpenSearchOperation(name string) string {
	if mapped, ok := openSearchOperationAliases[strings.ToLower(strings.TrimSpace(name))]; ok {
		return mapped
	}
	return name
}

func (r *root) openSearchCmd() *cobra.Command {
	var bodyText, bodyFile, index string
	var params, queries []string
	cmd := &cobra.Command{
		Use:   "opensearch <operation> <connection>",
		Short: "Inspect and execute OpenSearch operations",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
			defer cancel()
			operation := normalizeOpenSearchOperation(args[0])
			if operation == "operations" || operation == "list-operations" || operation == "list_operations" {
				ops := opensearch.RegisteredOperations()
				if r.json {
					return writeJSON(r.stdout, ops)
				}
				for _, op := range ops {
					requires := ""
					if op.Requires != "" {
						requires = " requires=" + op.Requires
					}
					fmt.Fprintf(r.stdout, "%-30s %-8s %-36s %s%s\n", op.Name, op.Class, op.Capability, op.Description, requires)
				}
				return nil
			}
			if len(args) < 2 {
				return fmt.Errorf("usage: querion opensearch <operation> <connection>")
			}
			connection := args[1]
			st, closeStore, err := openStore()
			if err != nil {
				return err
			}
			defer closeStore()
			mgr := opensearch.NewManager(st)
			defer mgr.Close()
			switch operation {
			case "test":
				result, err := mgr.TestConnection(ctx, connection)
				if err != nil {
					return err
				}
				if r.json {
					return writeJSON(r.stdout, result)
				}
				fmt.Fprintf(r.stdout, "ok=%v version=%s cluster=%s latency=%dms\n", result.OK, result.Capabilities.Version, result.Capabilities.ClusterName, result.LatencyMS)
				return nil
			case "capabilities":
				caps, err := mgr.Capabilities(ctx, connection)
				if err != nil {
					return err
				}
				return writeJSON(r.stdout, caps)
			case "audit":
				items, err := mgr.Audit(ctx, connection, 100)
				if err != nil {
					return err
				}
				return writeJSON(r.stdout, map[string]any{"items": items, "events": items})
			}
			paramMap := map[string]string{}
			if index != "" {
				paramMap["index"] = index
			}
			for _, item := range params {
				k, v, ok := strings.Cut(item, "=")
				if !ok || strings.TrimSpace(k) == "" {
					return fmt.Errorf("invalid --param %q; expected key=value", item)
				}
				paramMap[strings.TrimSpace(k)] = v
			}
			queryMap := map[string]string{}
			for _, item := range queries {
				k, v, ok := strings.Cut(item, "=")
				if !ok || strings.TrimSpace(k) == "" {
					return fmt.Errorf("invalid --query %q; expected key=value", item)
				}
				queryMap[strings.TrimSpace(k)] = v
			}
			var body []byte
			if bodyFile != "" {
				raw, err := readFileOrStdin(bodyFile, r.stdin)
				if err != nil {
					return err
				}
				body = raw
			} else if bodyText != "" {
				body = []byte(bodyText)
			}
			resp, err := mgr.Execute(ctx, opensearch.Request{
				Connection: connection, Operation: operation, Params: paramMap, Query: queryMap, Body: body,
			})
			if err != nil {
				return err
			}
			if r.json {
				return writeJSON(r.stdout, resp)
			}
			if len(resp.Body) > 0 {
				var pretty bytes.Buffer
				if err := json.Indent(&pretty, resp.Body, "", "  "); err == nil {
					fmt.Fprintln(r.stdout, pretty.String())
					return nil
				}
				fmt.Fprintln(r.stdout, string(resp.Body))
				return nil
			}
			fmt.Fprintf(r.stdout, "%s status=%d duration=%dms\n", resp.Operation, resp.StatusCode, resp.DurationMS)
			return nil
		},
	}
	cmd.Flags().StringVar(&bodyText, "body", "", "request body (JSON or NDJSON string)")
	cmd.Flags().StringVar(&bodyFile, "file", "", "read request body from a file or - for stdin")
	cmd.Flags().StringVar(&index, "index", "", "convenience path parameter --index")
	cmd.Flags().StringArrayVar(&params, "param", nil, "path parameter key=value (repeatable)")
	cmd.Flags().StringArrayVar(&queries, "query", nil, "URL query parameter key=value (repeatable)")
	return cmd
}
