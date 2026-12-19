package authorization

import (
	"context"
	"errors"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

func principal(scopes ...Capability) Principal {
	m := map[string]bool{}
	for _, s := range scopes {
		m[string(s)] = true
	}
	return Principal{Authenticated: true, Scopes: m, Subject: "u1"}
}

func TestAccessModeDerivedFromAllowWrites(t *testing.T) {
	if got := AccessModeFromAllowWrites(false); got != AccessModeReadOnly {
		t.Fatalf("allow_writes=false mode = %q", got)
	}
	if got := AccessModeFromAllowWrites(true); got != AccessModeReadWrite {
		t.Fatalf("allow_writes=true mode = %q", got)
	}
	if AccessModeReadOnly.AllowWrites() {
		t.Fatal("read_only must not allow writes")
	}
	if !AccessModeReadWrite.AllowWrites() {
		t.Fatal("read_write must allow writes")
	}
	if _, ok := ParseAccessMode("read_only"); !ok {
		t.Fatal("parse read_only")
	}
	if _, ok := ParseAccessMode("invalid"); ok {
		t.Fatal("invalid access mode accepted")
	}
	if AccessModeReadOnly.AllowsOperationClass(OperationMutation) {
		t.Fatal("read_only must deny mutation class")
	}
	if !AccessModeReadWrite.AllowsOperationClass(OperationMutation) {
		t.Fatal("read_write must allow mutation class")
	}
	if AccessModeReadOnly.AllowsOperationClass(OperationUnknown) {
		t.Fatal("read_only must deny unknown class")
	}
}

func TestEvaluatorReadOnlyAndWritePolicy(t *testing.T) {
	ev := Evaluator{}
	mutation := NewOperation("documents.index", "documents.index", "opensearch", OperationMutation, CapOpenSearchDocumentWrite, true)
	read := NewOperation("search.execute", "search.execute", "opensearch", OperationRead, CapOpenSearchSearchExecute, false)
	dev := principal(CapOpenSearchDocumentWrite, CapOpenSearchSearchExecute)

	// Read operations are allowed on a read-only connection.
	decision := ev.Evaluate(context.Background(), Request{
		Principal: dev, Capability: CapOpenSearchSearchExecute,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true, AllowWrites: false},
		Operation: &read,
	})
	if !decision.Allowed || decision.ConfiguredAccessMode != AccessModeReadOnly {
		t.Fatalf("read decision = %+v", decision)
	}

	// Mutations are denied before provider access with the policy sentinel.
	decision = ev.Evaluate(context.Background(), Request{
		Principal: dev, Capability: CapOpenSearchDocumentWrite,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: false},
		Operation: &mutation,
	})
	if decision.Allowed || !errors.Is(decision.Error, ErrPolicy) {
		t.Fatalf("read-only mutation decision = %+v", decision)
	}
	if err := ev.Authorize(context.Background(), Request{
		Principal: dev, Capability: CapOpenSearchDocumentWrite,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: false},
		Operation: &mutation,
	}); !errors.Is(err, ErrPolicy) {
		t.Fatalf("Authorize error = %v", err)
	}

	// Same mutation succeeds once allow_writes is true.
	decision = ev.Evaluate(context.Background(), Request{
		Principal: dev, Capability: CapOpenSearchDocumentWrite,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true},
		Operation: &mutation,
	})
	if !decision.Allowed || decision.ConfiguredAccessMode != AccessModeReadWrite || !decision.Mutating {
		t.Fatalf("write decision = %+v", decision)
	}
}

func TestEvaluatorUnknownAndAdministrativeOperations(t *testing.T) {
	ev := Evaluator{}
	admin := Principal{Authenticated: true, Admin: true, Scopes: map[string]bool{"*": true}}
	unknown := Operation{ID: "future.op", Name: "future.op", Class: OperationUnknown}
	decision := ev.Evaluate(context.Background(), Request{
		Principal: admin, Capability: CapOpenSearchClusterManage,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true, AllowWrites: true},
		Operation: &unknown,
	})
	if decision.Allowed || !errors.Is(decision.Error, ErrPolicy) || decision.Code != "unclassified_operation" {
		t.Fatalf("unknown operation must be denied by default: %+v", decision)
	}

	// Administrative mutation (cluster settings/reroute) is denied read-only.
	clusterOp := NewOperation("cluster.reroute", "cluster.reroute", "opensearch", OperationMutation, CapOpenSearchClusterManage, true)
	decision = ev.Evaluate(context.Background(), Request{
		Principal: principal(CapOpenSearchClusterManage), Capability: CapOpenSearchClusterManage,
		Resource:  Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true, AllowWrites: false},
		Operation: &clusterOp,
	})
	if decision.Allowed || !errors.Is(decision.Error, ErrPolicy) {
		t.Fatalf("administrative mutation read-only decision = %+v", decision)
	}
}

func TestEvaluatorScopesACLsAndDelegation(t *testing.T) {
	ev := Evaluator{}
	anon := Principal{}
	if d := ev.Evaluate(context.Background(), Request{Principal: anon, Capability: CapConnectionRead, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true}}); d.Allowed || !errors.Is(d.Error, ErrUnauthenticated) {
		t.Fatalf("anonymous decision = %+v", d)
	}

	reader := principal(CapConnectionRead, CapOpenSearchSearchExecute)
	if d := ev.Evaluate(context.Background(), Request{Principal: reader, Capability: CapOpenSearchSearchExecute, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: true}}); !d.Allowed {
		t.Fatalf("reader decision = %+v", d)
	}
	if d := ev.Evaluate(context.Background(), Request{Principal: reader, Capability: CapOpenSearchSearchExecute, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessNone, Enabled: true}}); d.Allowed || !errors.Is(d.Error, ErrForbidden) {
		t.Fatalf("missing ACL decision = %+v", d)
	}
	if d := ev.Evaluate(context.Background(), Request{Principal: reader, Capability: CapOpenSearchSearchExecute, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessRead, Enabled: false}}); d.Allowed {
		t.Fatalf("disabled connection decision = %+v", d)
	}
	if d := ev.Evaluate(context.Background(), Request{Principal: reader, Capability: CapOpenSearchDocumentWrite, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessWrite, Enabled: true, AllowWrites: true}}); d.Allowed || !errors.Is(d.Error, ErrForbidden) {
		t.Fatalf("missing write scope decision = %+v", d)
	}

	fullOnly := principal()
	if d := ev.Evaluate(context.Background(), Request{Principal: fullOnly, Capability: CapOpenSearchConnectionManage, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true}}); !d.Allowed {
		t.Fatalf("full ACL delegation decision = %+v", d)
	}
	if d := ev.Evaluate(context.Background(), Request{Principal: fullOnly, Capability: CapConnectionManage, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessFull, Enabled: true}}); !d.Allowed {
		t.Fatalf("full ACL SQL delegation decision = %+v", d)
	}
	admin := Principal{Authenticated: true, Admin: true, Scopes: map[string]bool{"*": true}}
	if d := ev.Evaluate(context.Background(), Request{Principal: admin, Capability: CapOpenSearchSecurityManage, Resource: Resource{ConnectionID: "c1", AccessLevel: AccessNone, Enabled: true, AllowWrites: true}}); !d.Allowed {
		t.Fatalf("admin decision = %+v", d)
	}
}

func TestCapabilityCatalogIncludesOpenSearch(t *testing.T) {
	seen := map[Capability]bool{}
	for _, cap := range AllCapabilities {
		seen[cap] = true
	}
	for _, want := range []Capability{
		CapConnectionRead, CapOpenSearchSearchExecute, CapOpenSearchDocumentWrite,
		CapOpenSearchSecurityManage, CapOpenSearchAuditRead,
	} {
		if !seen[want] {
			t.Fatalf("capability %q missing from catalog", want)
		}
	}
	if RequiredLevel(CapOpenSearchDocumentWrite) != AccessWrite {
		t.Fatal("OpenSearch write capability should require write ACL")
	}
	if RequiredLevel(CapOpenSearchConnectionManage) != AccessFull {
		t.Fatal("OpenSearch connection manage capability should require full ACL")
	}
	op := NewOperation("x", "x", "opensearch", OperationMutation, CapOpenSearchIndexManage, true)
	if op.Class != models.OperationMutation || !IsMutating(op) {
		t.Fatalf("operation normalization = %+v", op)
	}
	if ValidateOperation(Operation{}) == nil {
		t.Fatal("empty operation should fail validation")
	}
	if ClassifyOperation("nonsense") != OperationUnknown {
		t.Fatal("unknown class should normalize to UNKNOWN")
	}
}
