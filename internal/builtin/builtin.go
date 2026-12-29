// Package builtin registers default integrations, drivers, authentication
// strategies, and transports. Add new providers with a blank import here
// (plug-and-play); common/registry holds deterministic integration metadata.
package builtin

import (
	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws"
	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/iam"
	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secretsmanager"
	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmtransport"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/auth/password"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/clickhouse"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/mysql"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/postgres"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/transport/direct"
	_ "github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
)
