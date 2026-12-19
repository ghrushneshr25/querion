package postgres

import (
	"testing"

	"github.com/ghrushneshr25/querion/internal/certs"
)

func TestEffectiveSSLMode(t *testing.T) {
	tests := []struct {
		mode       string
		hasRootPEM bool
		want       string
	}{
		{"", false, "verify-full"},
		{"", true, "verify-full"},
		{"require", false, "require"},
		{"require", true, "verify-ca"},
		{"prefer", false, "prefer"},
		{"verify-full", true, "verify-full"},
		{"disable", true, "disable"},
	}
	for _, tc := range tests {
		if got := effectiveSSLMode(tc.mode, tc.hasRootPEM); got != tc.want {
			t.Fatalf("effectiveSSLMode(%q, %v) = %q, want %q", tc.mode, tc.hasRootPEM, got, tc.want)
		}
	}
}

func TestRootCertPool(t *testing.T) {
	pem, err := certs.Resolve(certs.AWSRDS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rootCertPool(pem); err != nil {
		t.Fatalf("embedded AWS RDS bundle: %v", err)
	}
	if _, err := rootCertPool([]byte("not a certificate")); err == nil {
		t.Fatal("expected invalid PEM to fail")
	}
}
