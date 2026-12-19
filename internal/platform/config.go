package platform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AuthConfig selects local username/password authentication and/or a directly
// configured OIDC SSO provider. OIDC tokens are expected to carry Querion role
// names in the constant "querion_roles" claim.
type AuthConfig struct {
	Local LocalAuthConfig `json:"local"`
	SSO   SSOConfig       `json:"sso"`
}

type LocalAuthConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

func (l LocalAuthConfig) IsEnabled() bool {
	if l.Enabled == nil {
		return true
	}
	return *l.Enabled
}

type SSOConfig struct {
	Enabled             bool     `json:"enabled"`
	Name                string   `json:"name"`
	Slug                string   `json:"slug"`
	Issuer              string   `json:"issuer"`
	ClientID            string   `json:"client_id"`
	ClientSecret        string   `json:"client_secret"`
	Scopes              string   `json:"scopes"`
	RedirectURL         string   `json:"redirect_url"`
	AutoProvision       bool     `json:"auto_provision"`
	DefaultRole         string   `json:"default_role"`
	AllowedEmailDomains []string `json:"allowed_email_domains"`
}

// RolesClaim is the fixed token claim expected to contain Querion role names.
const RolesClaim = "querion_roles"

// Config is the process-level platform configuration loaded from a JSON config
// file (QUERION_CONFIG_FILE or ~/.querion/config.json) plus environment
// overrides.
type Config struct {
	DatabaseURL          string     `json:"database_url"`
	PublicURL            string     `json:"public_url"`
	CookieSecure         bool       `json:"cookie_secure"`
	AutoMigrate          bool       `json:"auto_migrate"`
	InstanceID           string     `json:"instance_id"`
	Auth                 AuthConfig `json:"auth"`
	RetentionInterval    time.Duration
	DefaultRetentionDays int
	QueryTextMode        string
	SlowQueryThresholdMS int
	MaxConns             int32
	MinConns             int32
	ConnectTimeout       time.Duration
	RetentionBatchSize   int
}

type fileConfig struct {
	DatabaseURL          string     `json:"database_url"`
	PublicURL            string     `json:"public_url"`
	CookieSecure         *bool      `json:"cookie_secure"`
	AutoMigrate          *bool      `json:"auto_migrate"`
	InstanceID           string     `json:"instance_id"`
	Auth                 AuthConfig `json:"auth"`
	DefaultRetentionDays int        `json:"default_retention_days"`
	QueryTextMode        string     `json:"query_text_mode"`
	SlowQueryThresholdMS int        `json:"slow_query_threshold_ms"`
	MaxConns             int        `json:"max_conns"`
	MinConns             int        `json:"min_conns"`
	RetentionInterval    string     `json:"retention_interval"`
	RetentionBatchSize   int        `json:"retention_batch_size"`
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil {
		return def
	}
	return n
}

func configFilePath() string {
	if p := strings.TrimSpace(os.Getenv("QUERION_CONFIG_FILE")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(home, ".querion", "config.json")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

func LoadConfig() (Config, error) {
	var fc fileConfig
	if path := configFilePath(); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read config file: %w", err)
		}
		if err := json.Unmarshal(raw, &fc); err != nil {
			return Config{}, fmt.Errorf("parse config file %s: %w", path, err)
		}
	}
	publicURL := strings.TrimRight(strings.TrimSpace(fc.PublicURL), "/")
	if env := strings.TrimSpace(os.Getenv("QUERION_PUBLIC_URL")); env != "" {
		publicURL = strings.TrimRight(env, "/")
	}
	dbURL := strings.TrimSpace(fc.DatabaseURL)
	if env := strings.TrimSpace(os.Getenv("QUERION_DATABASE_URL")); env != "" {
		dbURL = env
	}
	cookieSecure := strings.HasPrefix(publicURL, "https://")
	if fc.CookieSecure != nil {
		cookieSecure = *fc.CookieSecure
	}
	cookieSecure = envBool("QUERION_COOKIE_SECURE", cookieSecure)
	autoMigrate := true
	if fc.AutoMigrate != nil {
		autoMigrate = *fc.AutoMigrate
	}
	autoMigrate = envBool("QUERION_AUTO_MIGRATE", autoMigrate)
	cfg := Config{
		DatabaseURL:          dbURL,
		PublicURL:            publicURL,
		CookieSecure:         cookieSecure,
		AutoMigrate:          autoMigrate,
		InstanceID:           firstNonEmpty(strings.TrimSpace(os.Getenv("QUERION_INSTANCE_ID")), fc.InstanceID),
		Auth:                 fc.Auth,
		RetentionInterval:    6 * time.Hour,
		DefaultRetentionDays: fc.DefaultRetentionDays,
		QueryTextMode:        strings.TrimSpace(fc.QueryTextMode),
		SlowQueryThresholdMS: fc.SlowQueryThresholdMS,
		MaxConns:             int32(fc.MaxConns),
		MinConns:             int32(fc.MinConns),
		ConnectTimeout:       5 * time.Second,
		RetentionBatchSize:   fc.RetentionBatchSize,
	}
	if cfg.DefaultRetentionDays == 0 {
		cfg.DefaultRetentionDays = 180
	}
	if env := envInt("QUERION_ACTIVITY_DEFAULT_RETENTION_DAYS", 0); env > 0 {
		cfg.DefaultRetentionDays = env
	}
	if cfg.QueryTextMode == "" {
		cfg.QueryTextMode = "full"
	}
	if env := strings.TrimSpace(os.Getenv("QUERION_QUERY_TEXT_MODE")); env != "" {
		cfg.QueryTextMode = env
	}
	if cfg.SlowQueryThresholdMS == 0 {
		cfg.SlowQueryThresholdMS = 1000
	}
	if env := envInt("QUERION_SLOW_QUERY_MS", 0); env > 0 {
		cfg.SlowQueryThresholdMS = env
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = int32(envInt("QUERION_DB_MAX_CONNS", 10))
	}
	if cfg.MinConns == 0 {
		cfg.MinConns = int32(envInt("QUERION_DB_MIN_CONNS", 1))
	}
	if cfg.RetentionBatchSize == 0 {
		cfg.RetentionBatchSize = envInt("QUERION_RETENTION_BATCH_SIZE", 5000)
	}
	if d, err := time.ParseDuration(strings.TrimSpace(fc.RetentionInterval)); err == nil && d > 0 {
		cfg.RetentionInterval = d
	}
	if raw := strings.TrimSpace(os.Getenv("QUERION_RETENTION_INTERVAL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			cfg.RetentionInterval = d
		}
	}
	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("database_url is required (config file or QUERION_DATABASE_URL) for the Commercial edition")
	}
	if cfg.DefaultRetentionDays < 1 || cfg.DefaultRetentionDays > 3650 {
		cfg.DefaultRetentionDays = 180
	}
	if cfg.QueryTextMode != "full" && cfg.QueryTextMode != "redacted" && cfg.QueryTextMode != "disabled" {
		cfg.QueryTextMode = "full"
	}
	if cfg.Auth.SSO.Enabled {
		if cfg.Auth.SSO.Issuer == "" || cfg.Auth.SSO.ClientID == "" || cfg.Auth.SSO.ClientSecret == "" {
			return cfg, fmt.Errorf("auth.sso requires issuer, client_id, and client_secret when enabled")
		}
		if !validIssuerURL(strings.TrimRight(cfg.Auth.SSO.Issuer, "/")) {
			return cfg, fmt.Errorf("auth.sso.issuer must use https (localhost http allowed for development)")
		}
		if cfg.Auth.SSO.Name == "" {
			cfg.Auth.SSO.Name = "SSO"
		}
		if cfg.Auth.SSO.Slug == "" {
			cfg.Auth.SSO.Slug = "sso"
		}
		if cfg.Auth.SSO.Scopes == "" {
			cfg.Auth.SSO.Scopes = "openid profile email"
		}
		if cfg.Auth.SSO.DefaultRole == "" {
			cfg.Auth.SSO.DefaultRole = "read_only"
		}
	}
	return cfg, nil
}
