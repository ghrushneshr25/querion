package activity

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/google/uuid"
)

func TestStoreRecordsAndQueriesActivity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	actor := platform.Actor{
		Type: platform.ActorUser, Subject: "personal", Username: "local",
		DisplayName: "Personal user", ClientID: "local",
	}

	reqID, err := st.StartRequest(ctx, "mcp", "POST /mcp", "/mcp", platform.AuthMeta{SourceIP: "127.0.0.1", UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	stdin := "select 1"
	execID, err := st.StartExecution(ctx, actor, reqID, "mcp", "conn-1", "feature", "postgres", "read", stdin)
	if err != nil {
		t.Fatal(err)
	}
	execs, err := st.ListExecutions(platform.RequestFilter{RequestID: reqID.String()})
	if err != nil || len(execs.Items) != 1 {
		t.Fatalf("running executions = %+v, err=%v", execs, err)
	}
	if execs.Items[0].QueryText == nil || *execs.Items[0].QueryText != stdin {
		t.Fatalf("query text = %v", execs.Items[0].QueryText)
	}

	rows := int64(1)
	if err := st.FinishExecution(ctx, execID, platform.ExecutionFinish{Status: "success", RowsReturned: &rows}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRequest(ctx, reqID, actor, "success", 200, "conn-1", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendAudit(ctx, platform.AuditEvent{
		EventType: "authorization", Operation: "read", Status: "denied", Protocol: "mcp",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID,
		ConnectionID: "conn-1", RequestID: &reqID, ExecutionID: &execID,
		Metadata: json.RawMessage(`{"error":"policy"}`),
	}); err != nil {
		t.Fatal(err)
	}

	reqPage, err := st.ListRequests(platform.RequestFilter{})
	if err != nil || len(reqPage.Items) != 1 {
		t.Fatalf("requests = %+v, err=%v", reqPage, err)
	}
	if reqPage.Items[0].Status != "success" || reqPage.Items[0].Subject != "personal" {
		t.Fatalf("request = %+v", reqPage.Items[0])
	}
	req, linked, err := st.GetRequest(reqID)
	if err != nil || req == nil || len(linked) != 1 || linked[0].ExecutionID != execID {
		t.Fatalf("request detail = %v, %v, %v", req, linked, err)
	}
	exec, err := st.GetExecution(execID)
	if err != nil || exec.Status != "success" || exec.RowsReturned == nil || *exec.RowsReturned != 1 {
		t.Fatalf("execution = %+v, err=%v", exec, err)
	}
	auditPage, err := st.ListAudit(platform.RequestFilter{Status: "denied"})
	if err != nil || len(auditPage.Items) != 1 {
		t.Fatalf("audit = %+v, err=%v", auditPage, err)
	}

	ov := st.Overview(platform.RequestFilter{}, 1000)
	if ov.TotalRequests != 1 || ov.TotalExecutions != 1 || ov.FailedRequests != 0 || len(ov.RecentActivity) != 3 {
		t.Fatalf("overview = %+v", ov)
	}
	if ov.ActiveUsers != 1 {
		t.Fatalf("active users = %d", ov.ActiveUsers)
	}

	// Fast execution is not slow; a longer one counts as slow.
	if err := st.FinishExecution(ctx, execID, platform.ExecutionFinish{Status: "failure", ErrorCode: "db_error"}); err != nil {
		t.Fatal(err)
	}
	ov = st.Overview(platform.RequestFilter{}, 0)
	if ov.FailedExecutions != 1 {
		t.Fatalf("failed executions = %d", ov.FailedExecutions)
	}

	// Reopening restores persisted activity.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	page, err := reopened.ListExecutions(platform.RequestFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("reopened executions = %+v, err=%v", page, err)
	}
}

func TestStoreDeniedAndFilters(t *testing.T) {
	st, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	actor := platform.Actor{Type: platform.ActorUser, Subject: "personal", ClientID: "local"}
	id, err := st.RecordDeniedExecution(ctx, actor, uuid.New(), "mcp", "c1", "conn", "write", "delete from t", "policy", "denied")
	if err != nil || id == uuid.Nil {
		t.Fatalf("denied id=%v err=%v", id, err)
	}
	page, err := st.ListExecutions(platform.RequestFilter{Status: "denied", ConnectionID: "c1", Operation: "write"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("denied page = %+v, err=%v", page, err)
	}
	none, err := st.ListExecutions(platform.RequestFilter{Status: "success"})
	if err != nil || len(none.Items) != 0 {
		t.Fatalf("success page = %+v, err=%v", none, err)
	}

	// Range filter excludes records outside the window.
	past := time.Now().UTC().Add(-48 * time.Hour)
	from := past
	to := past.Add(time.Hour)
	page, err = st.ListExecutions(platform.RequestFilter{From: &from, To: &to})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("range page = %+v, err=%v", page, err)
	}
}
