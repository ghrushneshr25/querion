package platform

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type MCPCredential struct {
	ID           uuid.UUID  `json:"id"`
	Label        string     `json:"label"`
	ClientID     string     `json:"client_id"`
	ClientSecret string     `json:"client_secret,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
}

func actorUserID(actor Actor) (uuid.UUID, error) {
	if actor.Type != ActorUser {
		return uuid.Nil, errors.New("only signed-in users can manage MCP credentials")
	}
	id, err := uuid.Parse(actor.Subject)
	if err != nil {
		return uuid.Nil, errors.New("invalid user identity")
	}
	return id, nil
}

// CreateMCPCredential creates a per-user MCP client_id/client_secret pair. The
// secret is returned once and only its SHA-256 hash is stored.
func (a *App) CreateMCPCredential(ctx context.Context, actor Actor, label string, expiresAt *time.Time) (MCPCredential, error) {
	userID, err := actorUserID(actor)
	if err != nil {
		return MCPCredential{}, err
	}
	clientID := "qmcp_" + strings.TrimPrefix(mustRandom(18), "")
	secret, err := randomToken(32)
	if err != nil {
		return MCPCredential{}, err
	}
	id := uuid.New()
	now := time.Now().UTC()
	_, err = a.S.Pool.Exec(ctx, `INSERT INTO mcp_credentials(id, user_id, label, client_id, secret_hash, expires_at, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, id, userID, strings.TrimSpace(label), clientID, hashToken(secret), expiresAt, now)
	if err != nil {
		return MCPCredential{}, err
	}
	return MCPCredential{ID: id, Label: strings.TrimSpace(label), ClientID: clientID, ClientSecret: secret, CreatedAt: now, ExpiresAt: expiresAt}, nil
}

func mustRandom(n int) string {
	s, _ := randomToken(n)
	return s
}

func (a *App) ListMCPCredentials(ctx context.Context, actor Actor) ([]MCPCredential, error) {
	userID, err := actorUserID(actor)
	if err != nil {
		return nil, err
	}
	rows, err := a.S.Pool.Query(ctx, `SELECT id, label, client_id, created_at, expires_at, revoked_at, last_used_at
		FROM mcp_credentials WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPCredential{}
	for rows.Next() {
		var c MCPCredential
		if err := rows.Scan(&c.ID, &c.Label, &c.ClientID, &c.CreatedAt, &c.ExpiresAt, &c.RevokedAt, &c.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (a *App) RevokeMCPCredential(ctx context.Context, actor Actor, credentialID uuid.UUID) error {
	userID, err := actorUserID(actor)
	if err != nil {
		return err
	}
	tag, err := a.S.Pool.Exec(ctx, `UPDATE mcp_credentials SET revoked_at=now() WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, credentialID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("credential not found")
	}
	return nil
}

// AuthenticateMCPCredential resolves client_id + client_secret to the owning
// user and their current roles/scopes.
func (a *App) AuthenticateMCPCredential(ctx context.Context, clientID, secret string) (Actor, error) {
	if clientID == "" || secret == "" {
		return Actor{}, ErrUnauthenticated
	}
	var credID, userID uuid.UUID
	var secretHash string
	err := a.S.Pool.QueryRow(ctx, `SELECT c.id, c.user_id, c.secret_hash FROM mcp_credentials c
		JOIN users u ON u.id=c.user_id
		WHERE c.client_id=$1 AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at > now()) AND u.enabled=true`, clientID).
		Scan(&credID, &userID, &secretHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Actor{}, ErrUnauthenticated
		}
		return Actor{}, err
	}
	if !subtleCompare(hashToken(secret), secretHash) {
		return Actor{}, ErrUnauthenticated
	}
	u, err := a.GetUser(ctx, userID)
	if err != nil || !u.Enabled {
		return Actor{}, ErrUnauthenticated
	}
	scopes, err := a.ScopesForRoles(ctx, u.Roles)
	if err != nil {
		return Actor{}, err
	}
	// Usage timestamps are best-effort and must not fail authentication.
	_, _ = a.S.Pool.Exec(ctx, `UPDATE mcp_credentials SET last_used_at=now() WHERE id=$1`, credID)
	return Actor{
		Type: ActorUser, Subject: u.ID.String(), Username: u.Username, Email: u.Email, DisplayName: u.DisplayName,
		ClientID: clientID, Roles: u.Roles, Scopes: scopes, AuthMethod: "mcp_credentials",
	}, nil
}

// --- HTTP handlers for account MCP credentials ---

func (h *HTTPServer) handleMCPCredentials(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	switch r.Method {
	case http.MethodGet:
		creds, err := h.App.ListMCPCredentials(r.Context(), actor)
		if err != nil {
			writeError(w, http.StatusForbidden, "forbidden", clientErrorMessage(err, "forbidden"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": creds, "credentials": creds})
	case http.MethodPost:
		var req struct {
			Label         string     `json:"label"`
			ExpiresAt     *time.Time `json:"expires_at"`
			ExpiresInDays int        `json:"expires_in_days"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "request", "invalid request")
			return
		}
		if req.ExpiresAt == nil && req.ExpiresInDays > 0 {
			t := time.Now().UTC().AddDate(0, 0, req.ExpiresInDays)
			req.ExpiresAt = &t
		}
		cred, err := h.App.CreateMCPCredential(r.Context(), actor, req.Label, req.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusForbidden, "forbidden", clientErrorMessage(err, "forbidden"))
			return
		}
		h.audit(r, AuditEvent{EventType: "auth", Operation: "mcp_credential.create", Status: "success", Protocol: "http",
			ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID,
			Metadata: []byte(`{"credential_id":"` + cred.ID.String() + `","client_id":"` + cred.ClientID + `"}`)})
		writeJSON(w, http.StatusCreated, cred)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
	}
}

func (h *HTTPServer) handleMCPCredentialByID(w http.ResponseWriter, r *http.Request, actor Actor, _ string, _ bool) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/api/v1/account/mcp-credentials/")
	id, err := uuid.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "request", "invalid credential id")
		return
	}
	if err := h.App.RevokeMCPCredential(r.Context(), actor, id); err != nil {
		writeError(w, http.StatusNotFound, "not_found", clientErrorMessage(err, "credential not found"))
		return
	}
	h.audit(r, AuditEvent{EventType: "auth", Operation: "mcp_credential.revoke", Status: "success", Protocol: "http",
		ActorType: string(actor.Type), Subject: actor.Subject, ClientID: actor.ClientID})
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}
