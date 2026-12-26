package config

import "strings"

// EngineClickHouse selects the ClickHouse native SQL engine plugin.
const EngineClickHouse = "clickhouse"

// IsClickHouse reports whether the profile targets ClickHouse.
func (p *Profile) IsClickHouse() bool {
	return strings.EqualFold(p.EngineName(), EngineClickHouse)
}
