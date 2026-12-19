package server

import (
	"net/http"

	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/platform"
)

// handleIntegrationsAPI returns the registered integration catalog and the
// declarative fields each connection editor should render. The UI can add new
// integrations by rendering this schema without hardcoding provider fields.
func (d *Daemon) handleIntegrationsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if app, ok := platform.AppFromContext(r.Context()); ok && app != nil {
		if actor, ok := platform.ActorFromContext(r.Context()); ok && actor.Type != "" && actor.Type != platform.ActorAnonymous {
			if err := app.Authz.Authorize(actor, platform.CapConnectionRead, platform.Resource{}); err != nil {
				writeError(w, http.StatusForbidden, "forbidden", "access denied: "+err.Error())
				return
			}
		}
	}
	registered := registry.Integrations()
	integrations := make([]models.Integration, 0, len(registered))
	for _, info := range registered {
		cp := info
		cp.Capabilities = append([]string(nil), info.Capabilities...)
		cp.Fields = append([]models.FieldSchema(nil), info.Fields...)
		cp.Sections = append([]models.FormSection(nil), info.Sections...)
		integrations = append(integrations, cp)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema_version": commonconfig.SchemaVersion,
		"integrations":   integrations,
	})
}
