// Package builtin registers default drivers, authentication strategies, and
// transports. Add new plugins with a blank import here (plug-and-play).
package builtin

import (
	_ "github.com/ghrushneshr25/querion/internal/plugin/authentication/awsiam"
	_ "github.com/ghrushneshr25/querion/internal/plugin/authentication/awssecrets"
	_ "github.com/ghrushneshr25/querion/internal/plugin/authentication/password"
	_ "github.com/ghrushneshr25/querion/internal/plugin/driver/postgres"
	_ "github.com/ghrushneshr25/querion/internal/plugin/transport/awsssm"
	_ "github.com/ghrushneshr25/querion/internal/plugin/transport/direct"
)
