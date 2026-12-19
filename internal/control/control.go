package control

import (
	"time"

	"github.com/ghrushneshr25/querion/internal/config"
)

const APIVersion = 1

type ProfileInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Engine      string `json:"engine"`
	Database    string `json:"database"`
	AllowWrites bool   `json:"allow_writes"`
	MaxRows     int    `json:"max_rows"`
	AccessLevel string `json:"access_level,omitempty"`
	Enabled     bool   `json:"enabled"`
}

type Status struct {
	Version           string        `json:"version"`
	ControlAPIVersion int           `json:"control_api_version"`
	PID               int           `json:"pid"`
	URL               string        `json:"url"`
	Generation        int           `json:"generation"`
	StoreRevision     string        `json:"store_revision"`
	ContentHash       string        `json:"content_hash"`
	StoreState        string        `json:"store_state"`
	Encryption        string        `json:"encryption"`
	LastReloadError   string        `json:"last_reload_error,omitempty"`
	StartedAt         time.Time     `json:"started_at"`
	Profiles          []ProfileInfo `json:"profiles"`
}

type Diff struct {
	Added            []string `json:"added,omitempty"`
	Removed          []string `json:"removed,omitempty"`
	Changed          []string `json:"changed,omitempty"`
	SecurityRelevant bool     `json:"security_relevant"`
	SecurityDetail   []string `json:"security_detail,omitempty"`
}

type ReloadPreview struct {
	Generation    int      `json:"generation"`
	StoreRevision string   `json:"store_revision"`
	ContentHash   string   `json:"content_hash"`
	Diff          Diff     `json:"diff"`
	Errors        []string `json:"errors,omitempty"`
}

type ReloadApply struct {
	Applied       bool     `json:"applied"`
	Generation    int      `json:"generation"`
	StoreRevision string   `json:"store_revision"`
	ContentHash   string   `json:"content_hash"`
	Diff          Diff     `json:"diff"`
	Errors        []string `json:"errors,omitempty"`
}

type TestRequest struct {
	Name  string          `json:"name,omitempty"`
	Draft *config.Profile `json:"draft,omitempty"`
}

type TestResult struct {
	Name      string `json:"name,omitempty"`
	Draft     bool   `json:"draft,omitempty"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	ErrorKind string `json:"error_kind,omitempty"`
	Error     string `json:"error,omitempty"`
}

type DatabaseList struct {
	Databases           []string `json:"databases"`
	MaintenanceDatabase string   `json:"maintenance_database"`
}

type TokenRotateResult struct {
	TokenGeneration string `json:"token_generation"`
}

type ErrorBody struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Profile string `json:"profile,omitempty"`
}

type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}
