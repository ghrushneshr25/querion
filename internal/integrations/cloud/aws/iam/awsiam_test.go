package awsiam

import (
	"testing"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestAWSIAMRegistrationAndValidation(t *testing.T) {
	_, err := registry.Authenticate(t.Context(), registry.AuthSpec{
		Type:    "aws_iam",
		Options: map[string]any{"user": "dbuser"},
	}, nil)
	if err == nil {
		t.Fatal("missing region should fail validation")
	}
	// Common credential validation is registered as well.
	plug, err := registry.Credential("aws_iam")
	if err != nil {
		t.Fatal(err)
	}
	err = plug.Validate(registry.CredentialProfile{ProfileName: "p", ConnectionUser: "u"})
	var appErr *apperrors.Error
	if ok := errorsAs(err, &appErr); !ok || appErr.Kind != apperrors.KindValidation {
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
