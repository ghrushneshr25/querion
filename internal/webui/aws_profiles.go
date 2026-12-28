package webui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	awsprofiles "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/profiles"
)

func (s *Server) handleAWSProfiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := awsprofiles.List()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read AWS profiles")
			return
		}
		if list == nil {
			list = []awsprofiles.Profile{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"profiles": list,
			"items":    list,
		})
	case http.MethodPost:
		var in awsprofiles.ProfileInput
		if err := decodeJSONBody(w, r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request")
			return
		}
		profile, err := awsprofiles.Create(in)
		if err != nil {
			if errors.Is(err, awsprofiles.ErrProfileExists) {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"profile": profile})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleAWSProfileImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		writeError(w, http.StatusBadRequest, "credentials_ini is required")
		return
	}
	var req struct {
		CredentialsINI string `json:"credentials_ini"`
		Credentials    string `json:"credentials"`
		Raw            string `json:"raw"`
		Text           string `json:"text"`
		Name           string `json:"name"`
	}
	text := ""
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request")
			return
		}
		for _, candidate := range []string{req.CredentialsINI, req.Credentials, req.Raw, req.Text} {
			if strings.TrimSpace(candidate) != "" {
				text = candidate
				break
			}
		}
	} else {
		text = trimmed
	}
	if strings.TrimSpace(text) == "" {
		writeError(w, http.StatusBadRequest, "credentials_ini is required")
		return
	}
	profiles, err := awsprofiles.ImportCredentials(text, req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles": profiles,
		"imported": len(profiles),
	})
}

func (s *Server) handleAWSProfileItem(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/v1/aws/profiles/")
	if name == "" || strings.Contains(name, "/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		profile, err := awsprofiles.Get(name)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, awsprofiles.ErrProfileNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profile": profile})
	case http.MethodPut, http.MethodPatch:
		var in awsprofiles.ProfileInput
		if err := decodeJSONBody(w, r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request")
			return
		}
		profile, err := awsprofiles.Update(name, in)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, awsprofiles.ErrProfileNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profile": profile})
	case http.MethodDelete:
		if err := awsprofiles.Delete(name); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, awsprofiles.ErrProfileNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "name": name})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
