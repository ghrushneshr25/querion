package errors

import (
	"errors"
	"strings"
	"testing"
)

func TestCommonErrorModelCategoriesAndStatus(t *testing.T) {
	e := New(KindValidation, "profile-a", "database is required")
	if e.Category != CategoryValidation || e.Status() != 400 {
		t.Fatalf("validation error = %+v", e)
	}
	if !strings.Contains(e.Error(), `validation (profile "profile-a"): database is required`) {
		t.Fatalf("compatible error string = %q", e.Error())
	}
	oe := &Error{Kind: KindReadOnlyRestriction, Code: "read_only_connection", Message: "blocked", HTTPStatus: 403}
	if oe.Category != "" {
		t.Fatalf("struct literal category = %q", oe.Category)
	}
	if !IsKind(oe, KindReadOnlyRestriction) || !IsCategory(oe, CategoryAuthorization) || StatusOf(oe) != 403 {
		t.Fatalf("kind/category/status helpers failed: %+v", oe)
	}
	if !strings.Contains(oe.Error(), "read_only_connection") {
		t.Fatalf("error code not rendered: %q", oe.Error())
	}
}

func TestWrapPreservesCauseAndHidesInternals(t *testing.T) {
	cause := errors.New("dial tcp 10.0.0.1:9200: secret detail")
	e := Wrap(KindConnectionFailure, "logs", "could not reach OpenSearch endpoint", cause)
	if !errors.Is(e, cause) {
		t.Fatal("wrapped error does not preserve cause")
	}
	if e.SafeMessage() != "could not reach OpenSearch endpoint" || strings.Contains(e.SafeMessage(), "secret detail") {
		t.Fatalf("safe message = %q", e.SafeMessage())
	}
	if CategoryOf(e.Kind) != CategoryConnection || e.Status() != 502 {
		t.Fatalf("connection mapping = %+v", e)
	}
}

func TestAsNormalizesForeignErrors(t *testing.T) {
	raw := errors.New("provider exploded with secret token=abc")
	as := As(raw)
	if as.Kind != KindInternal || as.Category != CategoryExecution {
		t.Fatalf("as = %+v", as)
	}
	if strings.Contains(as.Message, "secret") {
		t.Fatalf("foreign error message leaked raw provider details: %q", as.Message)
	}
	if !errors.Is(as, raw) {
		t.Fatal("As lost cause")
	}
	if As(nil) != nil {
		t.Fatal("As(nil) should be nil")
	}
}

func TestKindCategoriesAndHTTPStatuses(t *testing.T) {
	cases := []struct {
		kind     Kind
		category Category
		status   int
	}{
		{KindUnknownProfile, CategoryValidation, 404},
		{KindPolicy, CategoryAuthorization, 403},
		{KindReadOnlyRestriction, CategoryAuthorization, 403},
		{KindTunnel, CategoryConnection, 502},
		{KindCredentials, CategoryAuthentication, 401},
		{KindDatabase, CategoryConnection, 502},
		{KindConflict, CategoryConfiguration, 409},
		{KindConnectionFailure, CategoryConnection, 502},
		{KindAuthenticationFailure, CategoryAuthentication, 401},
		{KindAuthorizationFailure, CategoryAuthorization, 403},
		{KindUnsupportedOperation, CategoryUnsupported, 404},
		{KindInvalidQuery, CategoryValidation, 400},
		{KindIndexNotFound, CategoryExecution, 404},
		{KindDocumentNotFound, CategoryExecution, 404},
		{KindOpenSearchRequest, CategoryExecution, 502},
		{KindTimeout, CategoryTimeout, 504},
		{KindRateLimited, CategoryRateLimit, 429},
		{KindPartialBulkFailure, CategoryValidation, 502},
		{KindSnapshotFailure, CategoryValidation, 502},
		{KindCapabilityUnavailable, CategoryUnsupported, 403},
		{KindConnectionNotFound, CategoryConnection, 404},
		{KindConfiguration, CategoryConfiguration, 400},
	}
	for _, tc := range cases {
		if got := CategoryOf(tc.kind); got != tc.category {
			t.Errorf("CategoryOf(%s) = %s, want %s", tc.kind, got, tc.category)
		}
		e := New(tc.kind, "", "x")
		if e.Status() != tc.status {
			t.Errorf("New(%s).Status() = %d, want %d", tc.kind, e.Status(), tc.status)
		}
	}
}
