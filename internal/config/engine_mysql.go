package config

import "strings"

// EngineMySQL selects the MySQL SQL engine plugin.
const EngineMySQL = "mysql"

// IsMySQL reports whether the profile targets MySQL.
func (p *Profile) IsMySQL() bool {
	return strings.EqualFold(p.EngineName(), EngineMySQL)
}
