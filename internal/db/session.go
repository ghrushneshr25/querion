package db

import (
	"github.com/ghrushneshr25/querion/internal/common/registry"
	"github.com/ghrushneshr25/querion/internal/config"
)

// Session is an open database handle for one profile (engine plugin + connection).
type Session struct {
	ProfileName string
	Profile     *config.Profile
	Engine      *registry.EnginePlugin
	DB          registry.Database
}
