package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
)

func storeStateOf(err error) string {
	if errors.Is(err, store.ErrCorrupt) {
		return "corrupt"
	}
	return "locked"
}

func redact(s string) string {
	// Control responses never carry raw DB/AWS text. Keep the error kind and a
	// short message; the full detail belongs in the local log.
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

func compareProfiles(old, next []config.Profile) (control.Diff, bool) {
	oldMap := map[string]config.Profile{}
	nextMap := map[string]config.Profile{}
	for _, p := range old {
		oldMap[p.Name] = p
	}
	for _, p := range next {
		nextMap[p.Name] = p
	}
	var diff control.Diff
	for name, p := range nextMap {
		op, ok := oldMap[name]
		if !ok {
			diff.Added = append(diff.Added, name)
			diff.SecurityRelevant = true
			diff.SecurityDetail = append(diff.SecurityDetail, name+" (added)")
			continue
		}
		if !sameJSON(op, p) {
			diff.Changed = append(diff.Changed, name)
			if securityChanged(op, p) {
				diff.SecurityRelevant = true
				diff.SecurityDetail = append(diff.SecurityDetail, name)
			}
		}
	}
	for name := range oldMap {
		if _, ok := nextMap[name]; !ok {
			diff.Removed = append(diff.Removed, name)
			diff.SecurityRelevant = true
			diff.SecurityDetail = append(diff.SecurityDetail, name+" (removed)")
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	sort.Strings(diff.SecurityDetail)
	return diff, diff.SecurityRelevant
}

func sameJSON(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

func securityChanged(a, b config.Profile) bool {
	if a.EngineName() != b.EngineName() {
		return true
	}
	if a.AllowWrites != b.AllowWrites {
		return true
	}
	if a.Credentials.Provider != b.Credentials.Provider || a.Credentials.Password != b.Credentials.Password ||
		a.Credentials.APIKey != b.Credentials.APIKey ||
		a.Credentials.SecretID != b.Credentials.SecretID || a.Credentials.Profile != b.Credentials.Profile ||
		a.Credentials.Region != b.Credentials.Region || a.Credentials.UsernameField != b.Credentials.UsernameField ||
		a.Credentials.PasswordField != b.Credentials.PasswordField || a.Credentials.VersionStage != b.Credentials.VersionStage {
		return true
	}
	ac, bc := a.Connection, b.Connection
	return ac.Host != bc.Host || ac.Port != bc.Port || ac.Database != bc.Database || ac.User != bc.User ||
		ac.SSLMode != bc.SSLMode || ac.SSLRootCert != bc.SSLRootCert || ac.SSLCert != bc.SSLCert || ac.SSLKey != bc.SSLKey ||
		ac.AllowInsecureTunnelTLS != bc.AllowInsecureTunnelTLS ||
		ac.Endpoint != bc.Endpoint || ac.DeploymentType != bc.DeploymentType || ac.AuthType != bc.AuthType ||
		ac.RequestTimeoutSeconds != bc.RequestTimeoutSeconds || ac.ConnectionTimeoutSeconds != bc.ConnectionTimeoutSeconds ||
		ac.TLSInsecureSkipVerify != bc.TLSInsecureSkipVerify || !sameJSON(a.AWS, b.AWS)
}

func PreflightEnv(cfg *config.Config) error {
	for _, p := range cfg.Profiles {
		for _, value := range []string{p.Credentials.Password, p.Credentials.APIKey} {
			for _, name := range envRefs(value) {
				if _, ok := os.LookupEnv(name); !ok {
					return apperrors.New(apperrors.KindCredentials, p.Name,
						fmt.Sprintf("environment variable %s is not set in the daemon launch environment; export it and restart querion", name))
				}
			}
		}
	}
	return nil
}

func envRefs(s string) []string {
	var out []string
	for {
		start := strings.Index(s, "${")
		if start < 0 {
			return out
		}
		s = s[start+2:]
		end := strings.IndexByte(s, '}')
		if end < 0 {
			return out
		}
		name := s[:end]
		if name != "" {
			out = append(out, name)
		}
		s = s[end+1:]
	}
}
