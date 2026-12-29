package password

import (
	"context"
	"testing"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestPasswordAuthRegistrationAndErrors(t *testing.T) {
	if _, err := registry.Credential("inline"); err != nil {
		t.Fatalf("inline credential plugin missing: %v", err)
	}
	t.Setenv("QUERION_TEST_PASSWORD", "secret")
	mat, err := registry.Authenticate(context.Background(), registry.AuthSpec{
		Type:    "password",
		Options: map[string]any{"user": "alice", "password": "${QUERION_TEST_PASSWORD}"},
	}, nil)
	if err != nil || mat.User != "alice" || mat.Password != "secret" {
		t.Fatalf("auth material = %+v err=%v", mat, err)
	}
	_, err = registry.Authenticate(context.Background(), registry.AuthSpec{
		Type: "password", Options: map[string]any{"user": "alice"},
	}, nil)
	if err == nil {
		t.Fatal("missing password should fail validation")
	}
	var appErr *apperrors.Error
	if !errorsAs(err, &appErr) || appErr.Kind != apperrors.KindValidation {
		t.Fatalf("expected common validation error, got %T: %v", err, err)
	}
}

func errorsAs(err error, target **apperrors.Error) bool {
	e, ok := err.(*apperrors.Error)
	if ok {
		*target = e
	}
	return ok
}
