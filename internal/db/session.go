package db

import (
	"github.com/databahn/querion/internal/common/registry"
	"github.com/databahn/querion/internal/config"
)

// Session is an open database handle for one profile (engine plugin + connection).
type Session struct {
	ProfileName string
	Profile     *config.Profile
	Engine      *registry.EnginePlugin
	DB          registry.Database
}
