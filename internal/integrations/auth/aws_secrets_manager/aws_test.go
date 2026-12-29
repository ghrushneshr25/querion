package awssecrets

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/registry"
)

func TestResolveUsesSecretUsername(t *testing.T) {
	out, err := resolve(context.Background(), registry.CredentialProfile{
		ProfileName:    "prod",
		ConnectionUser: "override",
		SecretID:       "secret",
		Region:         "us-east-1",
		UsernameField:  "username",
		PasswordField:  "password",
	}, func(context.Context, string, string, string, string) (string, error) {
		return `{"username":"secret-user","password":"secret-pass"}`, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.User != "secret-user" {
		t.Fatalf("user = %q, want the username from the secret", out.User)
	}
	if out.Password != "secret-pass" {
		t.Fatalf("password = %q", out.Password)
	}
}
