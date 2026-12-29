package activity

import "github.com/ghrushneshr25/querion/internal/platform"

// The activity backend persists the same requests, query_executions and
// audit_events tables used by the Commercial platform so both editions share
// one activity schema.

type loadedActivity struct {
	Requests   []platform.RequestRecord
	Executions []platform.ExecutionRecord
	Audits     []platform.AuditEvent
}

type backend interface {
	UpsertRequest(platform.RequestRecord) error
	UpsertExecution(platform.ExecutionRecord) error
	UpsertAudit(platform.AuditEvent) error
	DeleteRequest(id string) error
	DeleteExecution(id string) error
	DeleteAudit(id string) error
	Load() (loadedActivity, error)
	Close() error
}

type memoryBackend struct{}

func (memoryBackend) UpsertRequest(platform.RequestRecord) error     { return nil }
func (memoryBackend) UpsertExecution(platform.ExecutionRecord) error { return nil }
func (memoryBackend) UpsertAudit(platform.AuditEvent) error          { return nil }
func (memoryBackend) DeleteRequest(string) error                     { return nil }
func (memoryBackend) DeleteExecution(string) error                   { return nil }
func (memoryBackend) DeleteAudit(string) error                       { return nil }
func (memoryBackend) Load() (loadedActivity, error)                  { return loadedActivity{}, nil }
func (memoryBackend) Close() error                                   { return nil }
