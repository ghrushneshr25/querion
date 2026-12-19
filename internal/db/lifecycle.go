package db

import (
	"context"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Metadata exposes secret-free common connection metadata for a leased
// database session. AccessMode is derived from allow_writes.
func (s *Session) Metadata() models.Connection {
	if s == nil || s.Profile == nil {
		return models.Connection{Status: models.StatusDisconnected}
	}
	p := s.Profile
	status := models.StatusActive
	if s.DB == nil {
		status = models.StatusDisconnected
	}
	return models.Connection{
		ID:              p.ID,
		Name:            p.Name,
		IntegrationID:   p.EngineName(),
		IntegrationType: p.EngineName(),
		Category:        models.CategoryDatabase,
		Provider:        p.EngineName(),
		Status:          status,
		AccessMode:      models.AccessModeFromAllowWrites(p.WritesAllowed()),
		AllowWrites:     p.WritesAllowed(),
		Enabled:         true,
		ConfigRef:       p.ID,
	}
}

// HealthCheck pings the leased session using the common health model.
func (s *Session) HealthCheck(ctx context.Context) (models.HealthCheckResult, error) {
	start := time.Now()
	if s == nil || s.DB == nil {
		return models.HealthCheckResult{Status: models.HealthUnhealthy, CheckedAt: time.Now().UTC(), Error: "session is closed"}, nil
	}
	if err := s.DB.Ping(ctx); err != nil {
		return models.HealthCheckResult{Status: models.HealthUnhealthy, LatencyMS: time.Since(start).Milliseconds(), CheckedAt: time.Now().UTC(), Error: err.Error()}, err
	}
	return models.HealthCheckResult{Status: models.HealthHealthy, LatencyMS: time.Since(start).Milliseconds(), CheckedAt: time.Now().UTC()}, nil
}
