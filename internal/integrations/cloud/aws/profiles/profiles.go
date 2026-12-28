// Package profiles reads and fingerprints AWS shared profile files so callers
// can detect when named AWS profiles are updated and refresh dependent sessions.
package profiles

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultPollInterval is how often AWS shared profile files are checked.
const DefaultPollInterval = 5 * time.Second

// Snapshot is a content fingerprint of the AWS shared credentials/config
// sections and SSO token cache.
type Snapshot struct {
	Profiles          map[string]string
	SSOSessions       map[string]string
	ProfileSSOSession map[string]string
	SSOProfiles       map[string]bool
	SSOCache          string
}

type section struct {
	name  string
	lines []string
}

func hashParts(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func parseSections(data []byte) []section {
	var out []section
	var name string
	var lines []string
	flush := func() {
		if name != "" {
			out = append(out, section{name: name, lines: append([]string(nil), lines...)})
		}
		lines = nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()
			name = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if name != "" && line != "" {
			lines = append(lines, line)
		}
	}
	flush()
	return out
}

func iniValue(lines []string, key string) string {
	for _, line := range lines {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func hasSSOSettings(lines []string) bool {
	return iniValue(lines, "sso_session") != "" || iniValue(lines, "sso_start_url") != ""
}

func readOptional(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

func ssoCacheFingerprint(dir string) string {
	if dir == "" {
		return hashParts()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return hashParts()
		}
		return hashParts()
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names)*2)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		parts = append(parts, name, string(data))
	}
	return hashParts(parts...)
}

// Paths returns the active AWS shared credentials file, config file, and SSO
// token cache directory.
func Paths() (credentialsPath, configPath, ssoCacheDir string) {
	home, _ := os.UserHomeDir()
	credentialsPath = strings.TrimSpace(os.Getenv("AWS_SHARED_CREDENTIALS_FILE"))
	if credentialsPath == "" && home != "" {
		credentialsPath = filepath.Join(home, ".aws", "credentials")
	}
	configPath = strings.TrimSpace(os.Getenv("AWS_CONFIG_FILE"))
	if configPath == "" && home != "" {
		configPath = filepath.Join(home, ".aws", "config")
	}
	if home != "" {
		ssoCacheDir = filepath.Join(home, ".aws", "sso", "cache")
	}
	return credentialsPath, configPath, ssoCacheDir
}

// Read builds a Snapshot of the current AWS shared profile files.
func Read() (Snapshot, error) {
	credPath, cfgPath, ssoDir := Paths()
	credData, err := readOptional(credPath)
	if err != nil {
		return Snapshot{}, err
	}
	cfgData, err := readOptional(cfgPath)
	if err != nil {
		return Snapshot{}, err
	}

	credParts := map[string]string{}
	for _, sec := range parseSections(credData) {
		credParts[sec.name] = strings.Join(sec.lines, "\n")
	}
	cfgParts := map[string]string{}
	ssoParts := map[string]string{}
	profileSSO := map[string]string{}
	ssoProfiles := map[string]bool{}
	for _, sec := range parseSections(cfgData) {
		body := strings.Join(sec.lines, "\n")
		lower := strings.ToLower(sec.name)
		switch {
		case sec.name == "default":
			cfgParts["default"] = body
			if hasSSOSettings(sec.lines) {
				ssoProfiles["default"] = true
			}
			if v := iniValue(sec.lines, "sso_session"); v != "" {
				profileSSO["default"] = v
			}
		case strings.HasPrefix(lower, "profile "):
			name := strings.TrimSpace(sec.name[len("profile "):])
			if name == "" {
				continue
			}
			cfgParts[name] = body
			if hasSSOSettings(sec.lines) {
				ssoProfiles[name] = true
			}
			if v := iniValue(sec.lines, "sso_session"); v != "" {
				profileSSO[name] = v
			}
		case strings.HasPrefix(lower, "sso-session "):
			name := strings.TrimSpace(sec.name[len("sso-session "):])
			if name == "" {
				continue
			}
			ssoParts[name] = body
		}
	}

	names := map[string]struct{}{}
	for name := range credParts {
		names[name] = struct{}{}
	}
	for name := range cfgParts {
		names[name] = struct{}{}
	}
	profiles := make(map[string]string, len(names))
	for name := range names {
		profiles[name] = hashParts(credParts[name], cfgParts[name])
	}
	return Snapshot{
		Profiles:          profiles,
		SSOSessions:       ssoParts,
		ProfileSSOSession: profileSSO,
		SSOProfiles:       ssoProfiles,
		SSOCache:          ssoCacheFingerprint(ssoDir),
	}, nil
}

// ChangedProfiles returns sorted AWS profile names whose configuration or
// credentials changed between prev and s.
func (s Snapshot) ChangedProfiles(prev Snapshot) []string {
	changed := map[string]bool{}

	profileNames := map[string]struct{}{}
	for name := range prev.Profiles {
		profileNames[name] = struct{}{}
	}
	for name := range s.Profiles {
		profileNames[name] = struct{}{}
	}
	for name := range profileNames {
		if prev.Profiles[name] != s.Profiles[name] {
			changed[name] = true
		}
	}

	changedSSO := map[string]bool{}
	ssoNames := map[string]struct{}{}
	for name := range prev.SSOSessions {
		ssoNames[name] = struct{}{}
	}
	for name := range s.SSOSessions {
		ssoNames[name] = struct{}{}
	}
	for name := range ssoNames {
		if prev.SSOSessions[name] != s.SSOSessions[name] {
			changedSSO[name] = true
		}
	}
	if len(changedSSO) > 0 {
		for name, sess := range s.ProfileSSOSession {
			if changedSSO[sess] {
				changed[name] = true
			}
		}
		for name, sess := range prev.ProfileSSOSession {
			if changedSSO[sess] {
				changed[name] = true
			}
		}
	}

	if prev.SSOCache != s.SSOCache {
		for name := range s.SSOProfiles {
			changed[name] = true
		}
		for name := range prev.SSOProfiles {
			changed[name] = true
		}
	}

	out := make([]string, 0, len(changed))
	for name := range changed {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
