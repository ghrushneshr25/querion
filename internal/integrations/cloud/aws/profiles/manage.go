package profiles

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ErrProfileNotFound reports that no AWS shared profile with the requested
// name exists in credentials or config.
var ErrProfileNotFound = errors.New("AWS profile not found")

// ErrProfileExists reports that a profile with the requested name already
// exists in credentials or config.
var ErrProfileExists = errors.New("AWS profile already exists")

// Profile is the redacted view of a named AWS shared profile returned by the
// dashboard API. Secret material is never included.
type Profile struct {
	Name                 string `json:"name"`
	AccessKeyID          string `json:"access_key_id,omitempty"`
	HasSecretAccessKey   bool   `json:"has_secret_access_key"`
	HasSessionToken      bool   `json:"has_session_token"`
	Region               string `json:"region,omitempty"`
	Output               string `json:"output,omitempty"`
	STSRegionalEndpoints string `json:"sts_regional_endpoints,omitempty"`
}

// ProfileInput describes a create or update request for an AWS shared
// profile. Pointer fields distinguish an omitted update field (nil, keep the
// existing value) from an explicit empty string (remove the value).
type ProfileInput struct {
	Name                 string  `json:"name"`
	AccessKeyID          *string `json:"access_key_id,omitempty"`
	SecretAccessKey      *string `json:"secret_access_key,omitempty"`
	SessionToken         *string `json:"session_token,omitempty"`
	Region               *string `json:"region,omitempty"`
	Output               *string `json:"output,omitempty"`
	STSRegionalEndpoints *string `json:"sts_regional_endpoints,omitempty"`
	ClearSessionToken    bool    `json:"clear_session_token,omitempty"`
}

// CredentialsBlock is one profile parsed from pasted AWS shared-credentials
// INI text:
//
//	[profile-name]
//	aws_access_key_id=...
//	aws_secret_access_key=...
//	aws_session_token=...
type CredentialsBlock struct {
	Name                 string
	AccessKeyID          string
	SecretAccessKey      string
	SessionToken         string
	Region               string
	Output               string
	STSRegionalEndpoints string
}

type iniSection struct {
	header string
	lines  []string
}

type iniDoc struct {
	preamble []string
	sections []*iniSection
}

var manageMu sync.Mutex

func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("profile name is required")
	}
	if len(name) > 256 {
		return "", fmt.Errorf("profile name is too long")
	}
	if strings.ContainsAny(name, "[]=/\\\x00\r\n\t") {
		return "", fmt.Errorf("profile name contains invalid characters")
	}
	return name, nil
}

func trimTrailingBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func parseINI(data []byte) *iniDoc {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	doc := &iniDoc{}
	var cur *iniSection
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			cur = &iniSection{header: name}
			doc.sections = append(doc.sections, cur)
			continue
		}
		if cur == nil {
			doc.preamble = append(doc.preamble, line)
			continue
		}
		cur.lines = append(cur.lines, line)
	}
	doc.preamble = trimTrailingBlank(doc.preamble)
	for _, section := range doc.sections {
		section.lines = trimTrailingBlank(section.lines)
	}
	return doc
}

func (d *iniDoc) render() []byte {
	if d == nil {
		return nil
	}
	var b strings.Builder
	if len(d.preamble) > 0 {
		// Drop trailing empty lines from the preamble before the first section.
		preamble := trimTrailingBlank(d.preamble)
		b.WriteString(strings.Join(preamble, "\n"))
		b.WriteString("\n")
		if len(d.sections) > 0 {
			b.WriteString("\n")
		}
	}
	for i, section := range d.sections {
		b.WriteString("[")
		b.WriteString(section.header)
		b.WriteString("]\n")
		for _, line := range section.lines {
			b.WriteString(line)
			b.WriteString("\n")
		}
		if i < len(d.sections)-1 {
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

func (d *iniDoc) find(header string) *iniSection {
	if d == nil {
		return nil
	}
	for _, section := range d.sections {
		if section.header == header {
			return section
		}
	}
	return nil
}

func (d *iniDoc) removeSection(header string) bool {
	if d == nil {
		return false
	}
	for i, section := range d.sections {
		if section.header == header {
			d.sections = append(d.sections[:i], d.sections[i+1:]...)
			return true
		}
	}
	return false
}

func (d *iniDoc) findConfigProfile(name string) *iniSection {
	if d == nil {
		return nil
	}
	for _, section := range d.sections {
		if n, ok := configProfileName(section.header); ok && n == name {
			return section
		}
	}
	return nil
}

func (d *iniDoc) removeConfigProfile(name string) bool {
	if d == nil {
		return false
	}
	for i, section := range d.sections {
		if n, ok := configProfileName(section.header); ok && n == name {
			d.sections = append(d.sections[:i], d.sections[i+1:]...)
			return true
		}
	}
	return false
}

func configProfileHeader(name string) string {
	if name == "default" {
		return "default"
	}
	return "profile " + name
}

func configProfileName(header string) (string, bool) {
	if header == "default" {
		return "default", true
	}
	if len(header) > len("profile ") && strings.EqualFold(header[:len("profile ")], "profile ") {
		name := strings.TrimSpace(header[len("profile "):])
		if name != "" {
			return name, true
		}
	}
	return "", false
}

func splitKeyValue(line string) (key, value string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	k, v, found := strings.Cut(trimmed, "=")
	if !found {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

func (s *iniSection) get(key string) string {
	if s == nil {
		return ""
	}
	for _, line := range s.lines {
		if k, v, ok := splitKeyValue(line); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func (s *iniSection) set(key, value string) {
	if s == nil || value == "" {
		return
	}
	for i, line := range s.lines {
		if k, _, ok := splitKeyValue(line); ok && strings.EqualFold(k, key) {
			s.lines[i] = key + " = " + value
			return
		}
	}
	s.lines = append(s.lines, key+" = "+value)
}

func (s *iniSection) remove(key string) {
	if s == nil {
		return
	}
	kept := s.lines[:0]
	for _, line := range s.lines {
		if k, _, ok := splitKeyValue(line); ok && strings.EqualFold(k, key) {
			continue
		}
		kept = append(kept, line)
	}
	s.lines = kept
}

func (s *iniSection) empty() bool {
	if s == nil {
		return true
	}
	for _, line := range s.lines {
		if strings.TrimSpace(line) != "" {
			return false
		}
	}
	return true
}

func readDoc(path string) (*iniDoc, []byte, error) {
	if path == "" {
		return &iniDoc{}, nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &iniDoc{}, nil, nil
		}
		return nil, nil, err
	}
	return parseINI(data), data, nil
}

func writeDoc(path string, original []byte, doc *iniDoc) error {
	if path == "" {
		return fmt.Errorf("AWS profile path is not configured")
	}
	rendered := doc.render()
	if bytes.Equal(rendered, original) {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".querion-aws-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(rendered); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func stringValue(in *string) string {
	if in == nil {
		return ""
	}
	return strings.TrimSpace(*in)
}

func profileViewFromDocs(credDoc, cfgDoc *iniDoc, name string) Profile {
	view := Profile{Name: name}
	if cred := credDoc.find(name); cred != nil {
		view.AccessKeyID = cred.get("aws_access_key_id")
		view.HasSecretAccessKey = cred.get("aws_secret_access_key") != ""
		view.HasSessionToken = cred.get("aws_session_token") != ""
	}
	if cfg := cfgDoc.findConfigProfile(name); cfg != nil {
		view.Region = cfg.get("region")
		view.Output = cfg.get("output")
		view.STSRegionalEndpoints = cfg.get("sts_regional_endpoints")
	}
	return view
}

func profileExists(credDoc, cfgDoc *iniDoc, name string) bool {
	return credDoc.find(name) != nil || cfgDoc.findConfigProfile(name) != nil
}

// List returns all named AWS shared profiles from the credentials and config
// files, sorted by name. Secret values are omitted.
func List() ([]Profile, error) {
	manageMu.Lock()
	defer manageMu.Unlock()
	credPath, cfgPath, _ := Paths()
	credDoc, _, err := readDoc(credPath)
	if err != nil {
		return nil, err
	}
	cfgDoc, _, err := readDoc(cfgPath)
	if err != nil {
		return nil, err
	}
	names := map[string]struct{}{}
	for _, section := range credDoc.sections {
		if section.header != "" {
			names[section.header] = struct{}{}
		}
	}
	for _, section := range cfgDoc.sections {
		if name, ok := configProfileName(section.header); ok {
			names[name] = struct{}{}
		}
	}
	out := make([]Profile, 0, len(names))
	for name := range names {
		out = append(out, profileViewFromDocs(credDoc, cfgDoc, name))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Get returns the redacted view of one named AWS shared profile.
func Get(name string) (Profile, error) {
	manageMu.Lock()
	defer manageMu.Unlock()
	name, err := normalizeName(name)
	if err != nil {
		return Profile{}, err
	}
	credPath, cfgPath, _ := Paths()
	credDoc, _, err := readDoc(credPath)
	if err != nil {
		return Profile{}, err
	}
	cfgDoc, _, err := readDoc(cfgPath)
	if err != nil {
		return Profile{}, err
	}
	if !profileExists(credDoc, cfgDoc, name) {
		return Profile{}, ErrProfileNotFound
	}
	return profileViewFromDocs(credDoc, cfgDoc, name), nil
}

// Create adds a named AWS shared profile to the credentials and config files.
func Create(in ProfileInput) (Profile, error) {
	name, err := normalizeName(in.Name)
	if err != nil {
		return Profile{}, err
	}
	accessKey := stringValue(in.AccessKeyID)
	secret := stringValue(in.SecretAccessKey)
	if accessKey == "" || secret == "" {
		return Profile{}, fmt.Errorf("access key ID and secret access key are required")
	}

	manageMu.Lock()
	defer manageMu.Unlock()
	credPath, cfgPath, _ := Paths()
	credDoc, credOriginal, err := readDoc(credPath)
	if err != nil {
		return Profile{}, err
	}
	cfgDoc, cfgOriginal, err := readDoc(cfgPath)
	if err != nil {
		return Profile{}, err
	}
	if profileExists(credDoc, cfgDoc, name) {
		return Profile{}, ErrProfileExists
	}

	cred := &iniSection{header: name}
	cred.set("aws_access_key_id", accessKey)
	cred.set("aws_secret_access_key", secret)
	if in.SessionToken != nil {
		cred.set("aws_session_token", stringValue(in.SessionToken))
	}
	credDoc.sections = append(credDoc.sections, cred)

	region := stringValue(in.Region)
	output := stringValue(in.Output)
	sts := stringValue(in.STSRegionalEndpoints)
	if region != "" || output != "" || sts != "" {
		cfg := &iniSection{header: configProfileHeader(name)}
		cfg.set("region", region)
		cfg.set("output", output)
		cfg.set("sts_regional_endpoints", sts)
		cfgDoc.sections = append(cfgDoc.sections, cfg)
	}

	if err := writeDoc(credPath, credOriginal, credDoc); err != nil {
		return Profile{}, err
	}
	if err := writeDoc(cfgPath, cfgOriginal, cfgDoc); err != nil {
		return Profile{}, err
	}
	return profileViewFromDocs(credDoc, cfgDoc, name), nil
}

// Update edits a named AWS shared profile in place. Omitted fields are left
// unchanged; explicit empty strings remove values. The profile name itself is
// immutable.
func Update(name string, in ProfileInput) (Profile, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Profile{}, err
	}
	if strings.TrimSpace(in.Name) != "" && strings.TrimSpace(in.Name) != name {
		return Profile{}, fmt.Errorf("profile name cannot be changed")
	}

	manageMu.Lock()
	defer manageMu.Unlock()
	credPath, cfgPath, _ := Paths()
	credDoc, credOriginal, err := readDoc(credPath)
	if err != nil {
		return Profile{}, err
	}
	cfgDoc, cfgOriginal, err := readDoc(cfgPath)
	if err != nil {
		return Profile{}, err
	}
	cred := credDoc.find(name)
	cfg := cfgDoc.findConfigProfile(name)
	if cred == nil && cfg == nil {
		return Profile{}, ErrProfileNotFound
	}

	// Credentials.
	needCred := false
	if in.AccessKeyID != nil {
		accessKey := stringValue(in.AccessKeyID)
		if cred == nil {
			cred = &iniSection{header: name}
			credDoc.sections = append(credDoc.sections, cred)
		}
		if accessKey == "" {
			cred.remove("aws_access_key_id")
		} else {
			cred.set("aws_access_key_id", accessKey)
		}
		needCred = true
	}
	if in.SecretAccessKey != nil {
		secret := stringValue(in.SecretAccessKey)
		if cred == nil {
			cred = &iniSection{header: name}
			credDoc.sections = append(credDoc.sections, cred)
		}
		if secret == "" {
			cred.remove("aws_secret_access_key")
		} else {
			cred.set("aws_secret_access_key", secret)
		}
		needCred = true
	}
	if in.ClearSessionToken || in.SessionToken != nil {
		if cred == nil {
			cred = &iniSection{header: name}
			credDoc.sections = append(credDoc.sections, cred)
		}
		if in.ClearSessionToken || stringValue(in.SessionToken) == "" {
			cred.remove("aws_session_token")
		} else {
			cred.set("aws_session_token", stringValue(in.SessionToken))
		}
		needCred = true
	}

	// Config.
	if in.Region != nil || in.Output != nil || in.STSRegionalEndpoints != nil {
		if cfg == nil {
			cfg = &iniSection{header: configProfileHeader(name)}
			cfgDoc.sections = append(cfgDoc.sections, cfg)
		}
		applyCfg := func(key string, value *string) {
			if value == nil {
				return
			}
			v := stringValue(value)
			if v == "" {
				cfg.remove(key)
			} else {
				cfg.set(key, v)
			}
		}
		applyCfg("region", in.Region)
		applyCfg("output", in.Output)
		applyCfg("sts_regional_endpoints", in.STSRegionalEndpoints)
	}

	if cred != nil {
		if needCred {
			hasAccess := cred.get("aws_access_key_id") != ""
			hasSecret := cred.get("aws_secret_access_key") != ""
			if hasAccess != hasSecret {
				return Profile{}, fmt.Errorf("access key ID and secret access key must be set together")
			}
		}
		if cred.empty() {
			credDoc.removeSection(name)
		}
	}
	if cfg != nil && cfg.empty() {
		cfgDoc.removeConfigProfile(name)
	}
	if !profileExists(credDoc, cfgDoc, name) {
		return Profile{}, ErrProfileNotFound
	}

	if err := writeDoc(credPath, credOriginal, credDoc); err != nil {
		return Profile{}, err
	}
	if err := writeDoc(cfgPath, cfgOriginal, cfgDoc); err != nil {
		return Profile{}, err
	}
	return profileViewFromDocs(credDoc, cfgDoc, name), nil
}

// ParseCredentialsINI parses pasted AWS shared-credentials INI text. A section
// header ([name]) names the profile; if no header is present, the returned
// block has an empty Name so callers can supply one from the current context.
func ParseCredentialsINI(text string) ([]CredentialsBlock, error) {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return nil, fmt.Errorf("credentials block is empty")
	}
	doc := parseINI([]byte(cleaned))
	var sections []*iniSection
	sections = append(sections, doc.sections...)
	if len(doc.sections) == 0 {
		if strings.TrimSpace(strings.Join(doc.preamble, "\n")) != "" {
			sections = append(sections, &iniSection{lines: doc.preamble})
		}
	}
	if len(sections) == 0 {
		return nil, fmt.Errorf("no AWS credentials found")
	}
	blocks := make([]CredentialsBlock, 0, len(sections))
	for _, section := range sections {
		name := strings.TrimSpace(section.header)
		accessKey := section.get("aws_access_key_id")
		secret := section.get("aws_secret_access_key")
		token := section.get("aws_session_token")
		if accessKey == "" && secret == "" && token == "" {
			if name != "" {
				return nil, fmt.Errorf("profile %q: aws_access_key_id and aws_secret_access_key are required", name)
			}
			continue
		}
		if accessKey == "" || secret == "" {
			if name == "" {
				return nil, fmt.Errorf("aws_access_key_id and aws_secret_access_key are required")
			}
			return nil, fmt.Errorf("profile %q: aws_access_key_id and aws_secret_access_key are required", name)
		}
		if name != "" {
			normalized, err := normalizeName(name)
			if err != nil {
				return nil, err
			}
			name = normalized
		}
		blocks = append(blocks, CredentialsBlock{
			Name:                 name,
			AccessKeyID:          accessKey,
			SecretAccessKey:      secret,
			SessionToken:         token,
			Region:               section.get("region"),
			Output:               section.get("output"),
			STSRegionalEndpoints: section.get("sts_regional_endpoints"),
		})
	}
	if len(blocks) == 0 {
		return nil, fmt.Errorf("no AWS credentials found")
	}
	return blocks, nil
}

// ImportCredentials parses pasted AWS shared-credentials INI text and
// upserts every section into the credentials and config files. When
// fallbackName is set (editing one profile), headerless input uses it and a
// different section name is rejected.
func ImportCredentials(text, fallbackName string) ([]Profile, error) {
	blocks, err := ParseCredentialsINI(text)
	if err != nil {
		return nil, err
	}
	fallbackName = strings.TrimSpace(fallbackName)
	if fallbackName != "" {
		normalized, err := normalizeName(fallbackName)
		if err != nil {
			return nil, err
		}
		fallbackName = normalized
		if len(blocks) != 1 {
			return nil, fmt.Errorf("paste a single profile block when updating %q", fallbackName)
		}
		if blocks[0].Name == "" {
			blocks[0].Name = fallbackName
		} else if blocks[0].Name != fallbackName {
			return nil, fmt.Errorf("section [%s] does not match profile %q", blocks[0].Name, fallbackName)
		}
	}
	for i := range blocks {
		if blocks[i].Name == "" {
			return nil, fmt.Errorf("profile section name is required")
		}
		normalized, err := normalizeName(blocks[i].Name)
		if err != nil {
			return nil, err
		}
		blocks[i].Name = normalized
	}

	manageMu.Lock()
	defer manageMu.Unlock()
	credPath, cfgPath, _ := Paths()
	credDoc, credOriginal, err := readDoc(credPath)
	if err != nil {
		return nil, err
	}
	cfgDoc, cfgOriginal, err := readDoc(cfgPath)
	if err != nil {
		return nil, err
	}
	imported := make([]Profile, 0, len(blocks))
	seen := map[string]bool{}
	for _, block := range blocks {
		name := block.Name
		if !seen[name] {
			imported = append(imported, Profile{Name: name})
			seen[name] = true
		}
		cred := credDoc.find(name)
		if cred == nil {
			cred = &iniSection{header: name}
			credDoc.sections = append(credDoc.sections, cred)
		}
		cred.set("aws_access_key_id", block.AccessKeyID)
		cred.set("aws_secret_access_key", block.SecretAccessKey)
		if block.SessionToken != "" {
			cred.set("aws_session_token", block.SessionToken)
		} else {
			cred.remove("aws_session_token")
		}
		if block.Region != "" || block.Output != "" || block.STSRegionalEndpoints != "" {
			cfg := cfgDoc.findConfigProfile(name)
			if cfg == nil {
				cfg = &iniSection{header: configProfileHeader(name)}
				cfgDoc.sections = append(cfgDoc.sections, cfg)
			}
			cfg.set("region", block.Region)
			cfg.set("output", block.Output)
			cfg.set("sts_regional_endpoints", block.STSRegionalEndpoints)
		}
	}
	if err := writeDoc(credPath, credOriginal, credDoc); err != nil {
		return nil, err
	}
	if err := writeDoc(cfgPath, cfgOriginal, cfgDoc); err != nil {
		return nil, err
	}
	for i := range imported {
		imported[i] = profileViewFromDocs(credDoc, cfgDoc, imported[i].Name)
	}
	return imported, nil
}

// Delete removes a named AWS shared profile from both the credentials and
// config files.
func Delete(name string) error {
	name, err := normalizeName(name)
	if err != nil {
		return err
	}
	manageMu.Lock()
	defer manageMu.Unlock()
	credPath, cfgPath, _ := Paths()
	credDoc, credOriginal, err := readDoc(credPath)
	if err != nil {
		return err
	}
	cfgDoc, cfgOriginal, err := readDoc(cfgPath)
	if err != nil {
		return err
	}
	existed := credDoc.removeSection(name)
	if cfgDoc.removeConfigProfile(name) {
		existed = true
	}
	if !existed {
		return ErrProfileNotFound
	}
	if err := writeDoc(credPath, credOriginal, credDoc); err != nil {
		return err
	}
	if err := writeDoc(cfgPath, cfgOriginal, cfgDoc); err != nil {
		return err
	}
	return nil
}
