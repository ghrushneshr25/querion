package certs

import (
	_ "embed"
	"fmt"
	"os"
	"strings"
)

// Symbolic sslrootcert values. System roots are also selected by an empty
// value. Everything else is a file path.
const (
	System       = "system"
	AWSRDS       = "aws-rds"
	AWSRDSGlobal = "aws-rds-global"
)

type SourceKind int

const (
	SourceSystem SourceKind = iota
	SourceEmbedded
	SourceFile
)

//go:embed aws-rds-global-bundle.pem
var awsRDSGlobal []byte

func Classify(value string) SourceKind {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", System:
		return SourceSystem
	case AWSRDS, AWSRDSGlobal:
		return SourceEmbedded
	default:
		return SourceFile
	}
}

func Canonical(value string) string {
	switch Classify(value) {
	case SourceSystem:
		return System
	case SourceEmbedded:
		return AWSRDS
	default:
		return strings.TrimSpace(value)
	}
}

// Resolve returns the PEM bytes for a symbolic CA source or a file path.
func Resolve(value string) ([]byte, error) {
	switch Classify(value) {
	case SourceSystem:
		return nil, nil
	case SourceEmbedded:
		return awsRDSGlobal, nil
	default:
		pem, err := os.ReadFile(value)
		if err != nil {
			return nil, fmt.Errorf("read CA bundle %q: %w", value, err)
		}
		return pem, nil
	}
}
