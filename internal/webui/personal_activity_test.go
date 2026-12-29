package webui

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	activitylog "github.com/ghrushneshr25/querion/internal/activity"
	"github.com/ghrushneshr25/querion/internal/platform"
)

func TestWebUIPersonalActivityEndpoints(t *testing.T) {
	srv, ts, _ := personalTestServer(t, "none")
	defer ts.Close()
	act, err := activitylog.Open(filepath.Join(t.TempDir(), "activity.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv.SetActivity(act)

	ctx := context.Background()
	actor := platform.Actor{Type: platform.ActorUser, Subject: "personal", Username: "local", ClientID: "local"}
	reqID, err := act.StartRequest(ctx, "mcp", "POST /mcp", "/mcp", platform.AuthMeta{SourceIP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	execID, err := act.StartExecution(ctx, actor, reqID, "mcp", "conn-1", "feature", "postgres", "read", "select 42")
	if err != nil {
		t.Fatal(err)
	}
	rows := int64(1)
	if err := act.FinishExecution(ctx, execID, platform.ExecutionFinish{Status: "success", RowsReturned: &rows}); err != nil {
		t.Fatal(err)
	}
	if err := act.FinishRequest(ctx, reqID, actor, "success", 200, "conn-1", "", ""); err != nil {
		t.Fatal(err)
	}

	client := ts.Client()
	status, overview, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/activity/overview", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("overview status = %d: %v", status, overview)
	}
	if overview["total_executions"] != float64(1) || overview["total_requests"] != float64(1) {
		t.Fatalf("overview = %v", overview)
	}
	recent, _ := overview["recent_activity"].([]any)
	if len(recent) != 2 {
		t.Fatalf("recent activity = %v", overview["recent_activity"])
	}

	status, page, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/activity/executions", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("executions status = %d: %v", status, page)
	}
	items := page["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("executions items = %v", page)
	}
	item := items[0].(map[string]any)
	if item["query_text"] != nil || item["query_text_restricted"] != true {
		t.Fatalf("execution list leaked query text: %v", item)
	}

	status, detail, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/activity/executions/"+execID.String(), nil, nil)
	if status != http.StatusOK || detail["query_text"] != "select 42" {
		t.Fatalf("execution detail status=%d body=%v", status, detail)
	}

	status, detail, _ = jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/activity/requests/"+reqID.String(), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("request detail status = %d: %v", status, detail)
	}
	if detail["request"].(map[string]any)["request_id"] != reqID.String() {
		t.Fatalf("request detail = %v", detail)
	}
	if execs, _ := detail["executions"].([]any); len(execs) != 1 {
		t.Fatalf("request executions = %v", detail)
	}
}
