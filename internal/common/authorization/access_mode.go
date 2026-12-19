package authorization

import (
	"strings"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// AccessMode is re-exported from the common model package. The canonical
// persisted policy is allow_writes; read_only/read_write is a derived view.
type AccessMode = models.AccessMode

const (
	AccessModeReadOnly  = models.AccessModeReadOnly
	AccessModeReadWrite = models.AccessModeReadWrite
)

// AccessModeFromAllowWrites maps allow_writes to the standardized mode.
func AccessModeFromAllowWrites(allowWrites bool) AccessMode {
	return models.AccessModeFromAllowWrites(allowWrites)
}

// ParseAccessMode accepts the derived labels for API/UI compatibility. It is
// not a persisted configuration field.
func ParseAccessMode(value string) (AccessMode, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "read_only", "readonly", "read-only":
		return AccessModeReadOnly, true
	case "read_write", "readwrite", "read-write":
		return AccessModeReadWrite, true
	default:
		return AccessModeReadOnly, false
	}
}
