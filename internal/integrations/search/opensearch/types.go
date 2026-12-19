package opensearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	commonerrors "github.com/ghrushneshr25/querion/internal/common/errors"
)

const (
	KindConnectionFailure     = commonerrors.KindConnectionFailure
	KindAuthenticationFailure = commonerrors.KindAuthenticationFailure
	KindAuthorizationFailure  = commonerrors.KindAuthorizationFailure
	KindReadOnlyRestriction   = commonerrors.KindReadOnlyRestriction
	KindUnsupportedOperation  = commonerrors.KindUnsupportedOperation
	KindInvalidQuery          = commonerrors.KindInvalidQuery
	KindIndexNotFound         = commonerrors.KindIndexNotFound
	KindDocumentNotFound      = commonerrors.KindDocumentNotFound
	KindOpenSearchRequest     = commonerrors.KindOpenSearchRequest
	KindTimeout               = commonerrors.KindTimeout
	KindRateLimited           = commonerrors.KindRateLimited
	KindPartialBulkFailure    = commonerrors.KindPartialBulkFailure
	KindSnapshotFailure       = commonerrors.KindSnapshotFailure
	KindCapabilityUnavailable = commonerrors.KindCapabilityUnavailable
	KindValidation            = commonerrors.KindValidation
	KindConnectionNotFound    = commonerrors.KindConnectionNotFound
)

// Error is an alias for the common structured integration error model.
type Error = commonerrors.Error

// Kind is the common error kind type.
type Kind = commonerrors.Kind

func errorf(kind Kind, code, format string, args ...any) *Error {
	e := commonerrors.Newf(kind, "", format, args...)
	if code != "" {
		e.Code = code
	}
	return e
}

// AsError converts any error to a structured OpenSearch error.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var oe *Error
	if errors.As(err, &oe) {
		if oe.Category == "" {
			oe.Category = commonerrors.CategoryOf(oe.Kind)
		}
		if oe.HTTPStatus == 0 {
			oe.HTTPStatus = oe.Status()
		}
		return oe
	}
	return commonerrors.Wrap(KindOpenSearchRequest, "", err.Error(), err)
}

// Request describes one OpenSearch operation invocation.
type Request struct {
	Connection string
	Operation  string
	Params     map[string]string
	Query      map[string]string
	Body       []byte
}

// Response is the structured result of an OpenSearch operation.
type Response struct {
	Operation      string          `json:"operation"`
	Class          OperationClass  `json:"class"`
	Capability     string          `json:"capability"`
	AllowWrites    bool            `json:"allow_writes"`
	Method         string          `json:"method"`
	Path           string          `json:"path"`
	StatusCode     int             `json:"status_code"`
	Body           json.RawMessage `json:"body,omitempty"`
	DurationMS     int64           `json:"duration_ms"`
	PartialFailure bool            `json:"partial_failure,omitempty"`
}

// Capabilities is the discovered capability registry for a connection.
type Capabilities struct {
	Version        string          `json:"version"`
	Distribution   string          `json:"distribution,omitempty"`
	ClusterName    string          `json:"cluster_name,omitempty"`
	ClusterUUID    string          `json:"cluster_uuid,omitempty"`
	DeploymentType string          `json:"deployment_type"`
	Features       map[string]bool `json:"features"`
	Plugins        []string        `json:"plugins,omitempty"`
	DiscoveredAt   time.Time       `json:"discovered_at"`
}

func (c *Capabilities) Has(feature string) bool {
	if c == nil {
		return false
	}
	return c.Features[feature]
}

// TestResult summarizes a connection onboarding/discovery probe.
type TestResult struct {
	Name         string       `json:"name,omitempty"`
	OK           bool         `json:"ok"`
	LatencyMS    int64        `json:"latency_ms"`
	Capabilities Capabilities `json:"capabilities"`
	ErrorKind    string       `json:"error_kind,omitempty"`
	Error        string       `json:"error,omitempty"`
}

// UpdatePatch is the partial connection update payload accepted by PATCH.
type UpdatePatch struct {
	AllowWrites              *bool   `json:"allow_writes,omitempty"`
	Endpoint                 *string `json:"endpoint,omitempty"`
	DeploymentType           *string `json:"deployment_type,omitempty"`
	AuthType                 *string `json:"auth_type,omitempty"`
	User                     *string `json:"user,omitempty"`
	Password                 *string `json:"password,omitempty"`
	APIKey                   *string `json:"api_key,omitempty"`
	AWSProfile               *string `json:"aws_profile,omitempty"`
	AWSRegion                *string `json:"aws_region,omitempty"`
	RequestTimeoutSeconds    *int    `json:"request_timeout_seconds,omitempty"`
	ConnectionTimeoutSeconds *int    `json:"connection_timeout_seconds,omitempty"`
	TLSInsecureSkipVerify    *bool   `json:"tls_insecure_skip_verify,omitempty"`
}

// updatePatchEnvelope accepts nested credentials too so two API shapes remain
// compatible (flat fields and {"credentials":{"api_key":...}}).
type updatePatchEnvelope struct {
	UpdatePatch
	Credentials *struct {
		Username string  `json:"username"`
		User     string  `json:"user"`
		Password *string `json:"password"`
		APIKey   *string `json:"api_key"`
	} `json:"credentials,omitempty"`
	Connection *struct {
		Endpoint                 *string `json:"endpoint"`
		DeploymentType           *string `json:"deployment_type"`
		AuthType                 *string `json:"auth_type"`
		User                     *string `json:"user"`
		RequestTimeoutSeconds    *int    `json:"request_timeout_seconds"`
		ConnectionTimeoutSeconds *int    `json:"connection_timeout_seconds"`
		TLSInsecureSkipVerify    *bool   `json:"tls_insecure_skip_verify"`
	} `json:"connection,omitempty"`
	AWS *struct {
		Profile *string `json:"profile"`
		Region  *string `json:"region"`
	} `json:"aws,omitempty"`
}

func parseUpdatePatch(raw []byte) (UpdatePatch, error) {
	var env updatePatchEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return UpdatePatch{}, &Error{Kind: KindValidation, Code: "invalid_patch", Message: "invalid connection update payload", HTTPStatus: http.StatusBadRequest}
	}
	patch := env.UpdatePatch
	if env.Connection != nil {
		if env.Connection.Endpoint != nil {
			patch.Endpoint = env.Connection.Endpoint
		}
		if env.Connection.DeploymentType != nil {
			patch.DeploymentType = env.Connection.DeploymentType
		}
		if env.Connection.AuthType != nil {
			patch.AuthType = env.Connection.AuthType
		}
		if env.Connection.User != nil {
			patch.User = env.Connection.User
		}
		if env.Connection.RequestTimeoutSeconds != nil {
			patch.RequestTimeoutSeconds = env.Connection.RequestTimeoutSeconds
		}
		if env.Connection.ConnectionTimeoutSeconds != nil {
			patch.ConnectionTimeoutSeconds = env.Connection.ConnectionTimeoutSeconds
		}
		if env.Connection.TLSInsecureSkipVerify != nil {
			patch.TLSInsecureSkipVerify = env.Connection.TLSInsecureSkipVerify
		}
	}
	if env.Credentials != nil {
		if patch.Password == nil && env.Credentials.Password != nil {
			patch.Password = env.Credentials.Password
		}
		if patch.APIKey == nil && env.Credentials.APIKey != nil {
			patch.APIKey = env.Credentials.APIKey
		}
		if patch.User == nil {
			user := env.Credentials.Username
			if user == "" {
				user = env.Credentials.User
			}
			if user != "" {
				patch.User = &user
			}
		}
	}
	if env.AWS != nil {
		if env.AWS.Profile != nil {
			patch.AWSProfile = env.AWS.Profile
		}
		if env.AWS.Region != nil {
			patch.AWSRegion = env.AWS.Region
		}
	}
	return patch, nil
}

// capabilityError describes an operation that requires an unavailable feature.
func capabilityError(op Operation) *Error {
	return &Error{
		Kind:    KindCapabilityUnavailable,
		Code:    "capability_unavailable",
		Message: fmt.Sprintf("operation %s requires the %q capability, which is not available on this deployment", op.Name, op.Requires),
	}
}
