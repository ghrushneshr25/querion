package certs

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveEmbeddedAWSRDS(t *testing.T) {
	pem, err := Resolve("aws-rds")
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		t.Fatal("embedded AWS RDS bundle did not parse")
	}
	if got := strings.Count(string(pem), "BEGIN CERTIFICATE"); got < 10 {
		t.Fatalf("embedded bundle has only %d certificates", got)
	}
}

func TestClassifyAndCanonical(t *testing.T) {
	classify := map[string]SourceKind{
		"":                SourceSystem,
		"system":          SourceSystem,
		" SYSTEM ":        SourceSystem,
		"aws-rds":         SourceEmbedded,
		"AWS-RDS-GLOBAL":  SourceEmbedded,
		"/etc/ssl/ca.pem": SourceFile,
	}
	for value, want := range classify {
		if got := Classify(value); got != want {
			t.Fatalf("Classify(%q) = %v, want %v", value, got, want)
		}
	}
	if got := Canonical(" system "); got != System {
		t.Fatalf("Canonical(system) = %q", got)
	}
	if got := Canonical("aws-rds-global"); got != AWSRDS {
		t.Fatalf("Canonical(aws-rds-global) = %q", got)
	}
	if got := Canonical(" /tmp/ca.pem "); got != "/tmp/ca.pem" {
		t.Fatalf("Canonical(path) = %q", got)
	}
}

func TestResolveSystemRoots(t *testing.T) {
	for _, value := range []string{"", "system", " SYSTEM "} {
		pem, err := Resolve(value)
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		if pem != nil {
			t.Fatalf("%q: expected nil PEM for system roots", value)
		}
	}
}

func TestResolveCustomFile(t *testing.T) {
	pem, err := Resolve("aws-rds")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "custom-ca.pem")
	if err := os.WriteFile(path, pem, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(pem) {
		t.Fatalf("custom bundle length = %d, want %d", len(got), len(pem))
	}
	if _, err := Resolve(filepath.Join(t.TempDir(), "missing.pem")); err == nil {
		t.Fatal("expected an error for a missing custom bundle")
	}
}
