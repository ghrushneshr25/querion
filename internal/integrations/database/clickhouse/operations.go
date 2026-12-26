package clickhouse

import (
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/integrations/database/clickhouse/policy"
)

// ClassifyOperation maps SQL policy classification into the common operation
// model. Unknown or unparseable SQL is reported as UNKNOWN, which the common
// authorization evaluator denies by default on read-only connections.
func ClassifyOperation(sql string) (models.Operation, error) {
	class, err := policy.ClassifySQL(sql)
	if err != nil {
		return models.Operation{
			ID:            "sql.unknown",
			Name:          "sql.unknown",
			IntegrationID: IntegrationID,
			Category:      string(models.CategoryDatabase),
			Resource:      "sql",
			Class:         models.OperationUnknown,
			Mutating:      true,
			Metadata:      models.Metadata{"sql": sql},
		}.Normalize(), err
	}
	var op models.Operation
	switch class {
	case policy.ClassRead:
		op = models.Operation{
			ID: "sql.read", Name: "sql.read", IntegrationID: IntegrationID,
			Category: string(models.CategoryDatabase), Resource: "sql", Action: "read",
			Class: models.OperationRead, Capability: "connection.execute_read",
			Metadata: models.Metadata{"sql_class": string(class)},
		}
	case policy.ClassWrite:
		op = models.Operation{
			ID: "sql.write", Name: "sql.write", IntegrationID: IntegrationID,
			Category: string(models.CategoryDatabase), Resource: "sql", Action: "write",
			Class: models.OperationMutation, Mutating: true, Capability: "connection.execute_write",
			Metadata: models.Metadata{"sql_class": string(class)},
		}
	case policy.ClassDDL:
		op = models.Operation{
			ID: "sql.ddl", Name: "sql.ddl", IntegrationID: IntegrationID,
			Category: string(models.CategoryDatabase), Resource: "sql", Action: "ddl",
			Class: models.OperationMutation, Mutating: true, Capability: "connection.execute_write",
			Metadata: models.Metadata{"sql_class": string(class)},
		}
	default:
		op = models.Operation{
			ID: "sql.unknown", Name: "sql.unknown", IntegrationID: IntegrationID,
			Category: string(models.CategoryDatabase), Resource: "sql",
			Class: models.OperationUnknown, Mutating: true,
			Metadata: models.Metadata{"sql_class": string(class)},
		}
	}
	return op.Normalize(), nil
}
