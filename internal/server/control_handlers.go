package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func (d *Daemon) snapshotStatus() control.Status {
	st := control.Status{
		Version:           d.version,
		ControlAPIVersion: control.APIVersion,
		PID:               os.Getpid(),
		URL:               d.url + "/mcp",
		Generation:        d.manager.Generation(),
		Encryption:        "none",
		StartedAt:         d.started,
	}
	snap, err := d.store.Load()
	d.mu.RLock()
	st.LastReloadError = d.lastReloadErr
	d.mu.RUnlock()
	if err != nil {
		st.StoreState = storeStateOf(err)
		d.manager.SetStoreState(st.StoreState)
	} else {
		st.StoreState = snap.State
		st.StoreRevision = snap.Revision
		st.ContentHash = snap.ContentHash
		d.manager.SetStoreState(snap.State)
		if snap.Encrypted {
			st.Encryption = "aes-256-gcm"
		} else {
			st.Encryption = "none"
		}
	}
	for _, p := range d.manager.Profiles() {
		st.Profiles = append(st.Profiles, control.ProfileInfo{
			ID: p.ID, Name: p.Name, Engine: p.EngineName(), Database: p.Connection.Database,
			AllowWrites: p.AllowWrites, MaxRows: p.MaxRows, Enabled: true,
		})
	}
	return st
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, d.snapshotStatus())
}

func (d *Daemon) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	snap, err := d.store.Load()
	if err != nil {
		d.manager.SetStoreState(storeStateOf(err))
		d.setReloadError(err)
		writeError(w, http.StatusConflict, "store", "store is unavailable")
		return
	}
	diff, _ := compareProfiles(d.manager.Profiles(), snap.Config.Profiles)
	writeJSON(w, http.StatusOK, control.ReloadPreview{
		Generation:    d.manager.Generation(),
		StoreRevision: snap.Revision,
		ContentHash:   snap.ContentHash,
		Diff:          diff,
	})
}

func (d *Daemon) handleApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req struct {
		StoreRevision string `json:"store_revision"`
		PreviewHash   string `json:"preview_hash"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid reload request")
		return
	}
	if req.StoreRevision == "" || req.PreviewHash == "" {
		writeError(w, http.StatusBadRequest, "request", "store_revision and preview_hash are required")
		return
	}
	snap, err := d.store.Load()
	if err != nil {
		d.logError("store", err)
		d.manager.SetStoreState(storeStateOf(err))
		writeError(w, http.StatusConflict, "store", "store is unavailable")
		return
	}
	if req.StoreRevision != snap.Revision {
		writeError(w, http.StatusConflict, "conflict", "store changed since preview")
		return
	}
	if req.PreviewHash != snap.ContentHash {
		writeError(w, http.StatusConflict, "conflict", "preview changed since preview")
		return
	}
	oldProfiles := d.manager.Profiles()
	gen, err := d.manager.Reload(snap.Config)
	if err != nil {
		d.setReloadError(err)
		writeError(w, http.StatusUnprocessableEntity, "reload", err.Error())
		return
	}
	d.setReloadError(nil)
	d.manager.SetStoreState(snap.State)
	d.refreshOpenSearchProfiles(oldProfiles, snap.Config.Profiles)
	diff, _ := compareProfiles(oldProfiles, snap.Config.Profiles)
	writeJSON(w, http.StatusOK, control.ReloadApply{
		Applied: true, Generation: gen, StoreRevision: snap.Revision, ContentHash: snap.ContentHash, Diff: diff,
	})
}

// refreshOpenSearchProfiles evicts cached OpenSearch clients for profiles whose
// configuration or credentials changed so subsequent operations reconnect with
// the updated profile.
func (d *Daemon) refreshOpenSearchProfiles(oldProfiles, newProfiles []config.Profile) {
	if d.opensearch == nil {
		return
	}
	for i := range oldProfiles {
		oldP := &oldProfiles[i]
		if !oldP.IsOpenSearch() {
			continue
		}
		var newP *config.Profile
		for j := range newProfiles {
			candidate := &newProfiles[j]
			if !candidate.IsOpenSearch() {
				continue
			}
			if oldP.ID != "" && candidate.ID == oldP.ID {
				newP = candidate
				break
			}
			if oldP.ID == "" && candidate.Name == oldP.Name {
				newP = candidate
				break
			}
		}
		if newP == nil {
			d.opensearch.ForgetProfiles(oldP)
			continue
		}
		oldFP, errOld := config.ProfileFingerprint(*oldP)
		newFP, errNew := config.ProfileFingerprint(*newP)
		if errOld != nil || errNew != nil || oldFP != newFP {
			d.opensearch.ForgetProfiles(oldP, newP)
		}
	}
}

func (d *Daemon) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req control.TestRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid test request")
		return
	}
	var osProfile *config.Profile
	if req.Draft != nil {
		draft := *req.Draft
		if draft.IsOpenSearch() {
			if draft.Name == "" {
				draft.Name = "draft"
			}
			osProfile = &draft
		}
	} else if p, ok := d.manager.Profile(req.Name); ok && p.IsOpenSearch() {
		osProfile = p
	}
	if osProfile != nil {
		result, osErr := opensearch.TestProfile(r.Context(), *osProfile)
		if osErr != nil {
			d.logError("test", osErr)
		}
		name := req.Name
		if name == "" {
			name = result.Name
		}
		res := control.TestResult{Name: name, Draft: req.Draft != nil, OK: result.OK, LatencyMS: result.LatencyMS, ErrorKind: result.ErrorKind, Error: result.Error}
		if osErr != nil && res.Error == "" {
			oe := opensearch.AsError(osErr)
			res.ErrorKind = string(oe.Kind)
			res.Error = oe.Message
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	start := time.Now()
	var err error
	if req.Draft != nil {
		draft := *req.Draft
		if draft.Name == "" {
			draft.Name = "draft"
		}
		err = db.TestProfile(r.Context(), draft, d.secrets, d.tunnel)
	} else {
		err = d.manager.Test(r.Context(), req.Name)
	}
	res := control.TestResult{Name: req.Name, Draft: req.Draft != nil, OK: err == nil, LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		d.logError("test", err)
		var app *apperrors.Error
		if errors.As(err, &app) {
			res.ErrorKind = string(app.Kind)
		}
		res.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}

func (d *Daemon) handleDatabases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var req control.TestRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid database list request")
		return
	}
	d.logInfof("databases", "request name=%s draft=%v", req.Name, req.Draft != nil)
	var list *db.DatabaseList
	var err error
	if req.Draft != nil {
		draft := *req.Draft
		if draft.Name == "" {
			draft.Name = "draft"
		}
		list, err = db.ListDatabases(r.Context(), draft, d.secrets, d.tunnel)
	} else {
		list, err = d.manager.ListDatabases(r.Context(), req.Name)
	}
	if err != nil {
		d.logError("databases", err)
		kind := "database"
		var app *apperrors.Error
		if errors.As(err, &app) {
			kind = string(app.Kind)
		}
		writeError(w, http.StatusUnprocessableEntity, kind, err.Error())
		return
	}
	d.logInfof("databases", "listed=%d maintenance=%s", len(list.Databases), list.MaintenanceDatabase)
	writeJSON(w, http.StatusOK, control.DatabaseList{
		Databases:           list.Databases,
		MaintenanceDatabase: list.MaintenanceDatabase,
	})
}

func (d *Daemon) handleTokenRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	var tk tokens.Set
	var err error
	if d.platform != nil {
		// Commercial mode uses an in-process control token; never write the
		// Personal tokens.json file from a platform daemon.
		tk, err = tokens.New()
		if err == nil {
			if envToken := strings.TrimSpace(os.Getenv("QUERION_TOKEN")); envToken != "" {
				tk.Admin = envToken
			}
		}
	} else {
		tk, err = tokens.Rotate()
	}
	if err != nil {
		d.logError("tokens", err)
		writeError(w, http.StatusInternalServerError, "tokens", "token rotation failed")
		return
	}
	d.mu.Lock()
	d.tokens = tk
	d.mu.Unlock()
	if d.ui != nil {
		d.ui.SetControlToken(tk.Admin)
	}
	if d.platformUI != nil {
		d.platformUI.SetControlToken(tk.Admin)
	}
	if err := d.writeDescriptor(); err != nil {
		d.logError("descriptor", err)
	}
	writeJSON(w, http.StatusOK, control.TokenRotateResult{TokenGeneration: tk.Generation})
}

func decodeControlJSON(w http.ResponseWriter, r *http.Request, out any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(out)
}

func (d *Daemon) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go func() { _ = d.Stop() }()
}

func (d *Daemon) logInfof(component, format string, args ...any) {
	if d.book != nil {
		d.book.Infof(component, format, args...)
	}
}

func (d *Daemon) logErrorf(component, format string, args ...any) {
	if d.book != nil {
		d.book.Errorf(component, format, args...)
	}
}

func (d *Daemon) logError(component string, err error) {
	if d.book != nil {
		d.book.Error(component, err)
	}
}

func (d *Daemon) setReloadError(err error) {
	if err != nil {
		d.logError("reload", err)
	}
	d.mu.Lock()
	if err == nil {
		d.lastReloadErr = ""
	} else {
		d.lastReloadErr = redact(err.Error())
	}
	d.mu.Unlock()
}
