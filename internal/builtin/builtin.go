// Package builtin registers default integrations, drivers, authentication
// strategies, and transports. Add new providers with a blank import here
// (plug-and-play); common/registry holds deterministic integration metadata.
package builtin

import (
	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws"
	_ "github.com/ghrushneshr25/querion/internal/integrations/auth/aws_iam"
	_ "github.com/ghrushneshr25/querion/internal/integrations/auth/aws_secrets_manager"
	_ "github.com/ghrushneshr25/querion/internal/integrations/transport/aws_ssm"
	_ "github.com/ghrushneshr25/querion/internal/integrations/auth/password"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/clickhouse"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/mysql"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/postgres"
	_ "github.com/ghrushneshr25/querion/internal/integrations/transport/direct"
	_ "github.com/ghrushneshr25/querion/internal/integrations/search/opensearch"
)
