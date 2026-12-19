// Package edition selects between the Commercial (server: PostgreSQL + SSO)
// and Personal (local: SQLite + optional simple auth) deployment variants.
package edition

import (
	"os"
	"path/filepath"
	"strings"
)

type Edition string

const (
	Commercial Edition = "commercial"
	Personal   Edition = "personal"
)

// Current returns the configured deployment edition. When QUERION_EDITION is
// unset, presence of platform PostgreSQL/SSO configuration selects
// commercial; otherwise personal is used.
func Current() Edition {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("QUERION_EDITION"))) {
	case "commercial":
		return Commercial
	case "personal":
		return Personal
	}
	if strings.TrimSpace(os.Getenv("QUERION_DATABASE_URL")) != "" || strings.TrimSpace(os.Getenv("QUERION_OIDC_ISSUER")) != "" {
		return Commercial
	}
	return Personal
}

func IsCommercial() bool { return Current() == Commercial }

// PersonalAuthMode is "none" (default) or "password".
func PersonalAuthMode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("QUERION_PERSONAL_AUTH")))
	if mode == "password" || mode == "none" {
		return mode
	}
	return "none"
}

// PersonalAuthFile returns the path storing the hashed personal credentials.
func PersonalAuthFile() string {
	if p := strings.TrimSpace(os.Getenv("QUERION_PERSONAL_AUTH_FILE")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "personal-auth.json"
	}
	return filepath.Join(home, ".querion", "personal-auth.json")
}
