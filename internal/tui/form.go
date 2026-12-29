package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
	"github.com/ghrushneshr25/querion/internal/store"
)

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldBool
	fieldSelect
)

type formField struct {
	key     string
	label   string
	help    string
	section string
	kind    fieldKind
	input   textinput.Model
	options []string
	opt     int
	boolVal bool
	secret  bool
	hidden  func(*formModel) bool
}

type formModel struct {
	base      *config.Profile
	editing   bool
	title     string
	fields    []*formField
	focus     int
	offset    int
	err       string
	width     int
	height    int
	modalW    int
	modalH    int
	maxH      int
	innerW    int
	innerH    int
	rawStored bool
}

type profileDraft struct {
	profile        config.Profile
	base           *config.Profile
	editing        bool
	testBeforeSave bool
}

func newFormModel(base *config.Profile, editing bool, width, height int) *formModel {
	f := &formModel{base: base, editing: editing, width: width, height: height}
	if editing && base != nil {
		f.title = "Edit connection · " + base.Name
		f.rawStored = store.HasInlineSecret(*base)
	} else {
		f.title = "New connection"
	}
	f.fields = []*formField{
		textField("name", "Name", "A unique profile name.", stringValue(base, func(p *config.Profile) string { return p.Name })),
		textField("engine", "Engine", "Database engine: postgres (default), mysql, clickhouse, or opensearch.", stringValueDefault(base, func(p *config.Profile) string { return p.EngineName() }, "postgres")),
		textField("host", "Host", "Database host. For SSM tunnels this is set to loopback automatically.", stringValueDefault(base, func(p *config.Profile) string { return p.Connection.Host }, "127.0.0.1")),
		textField("port", "Port", "Database port. Postgres 5432, MySQL 3306, ClickHouse 9000 (9440 TLS). For SSM tunnels use the remote port and set a local port below.", intValue(base, func(p *config.Profile) int { return p.Connection.Port }, 5432)),
		textField("database", "Database", "Leave blank to list databases from the server when you save.", stringValue(base, func(p *config.Profile) string { return p.Connection.Database })),
		selectField("sslmode", "SSL mode", "verify-full is the default. Choose require or disable explicitly to skip certificate validation.", []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}, stringValueDefault(base, func(p *config.Profile) string { return p.Connection.SSLMode }, "verify-full")),
		selectField("ssl_ca", "CA source", "Choose the server CA trust source. AWS RDS is embedded and needs no file.", caOptions, caChoiceValue(base)),
		textField("ca_path", "CA bundle path", "Path to a custom CA bundle (PEM).", caPathValue(base)),
		textField("sslcert", "Client cert", "Optional client certificate path (PEM) for mutual TLS authentication.", stringValue(base, func(p *config.Profile) string { return p.Connection.SSLCert })),
		textField("sslkey", "Client key", "Optional client private key path (PEM) matching the client certificate.", stringValue(base, func(p *config.Profile) string { return p.Connection.SSLKey })),
		boolField("allow_writes", "Allow writes", "Allow INSERT, UPDATE, and DELETE. DDL remains blocked on every profile.", boolValue(base, func(p *config.Profile) bool { return p.AllowWrites })),
		textField("max_rows", "Max rows", "Read result row cap. A 12 MiB serialized-byte budget is enforced as well.", intValue(base, func(p *config.Profile) int { return p.MaxRows }, 1000)),

		selectField("provider", "Credential source", "Password, AWS IAM database auth, or AWS Secrets Manager credentials.", []string{"inline", "aws_iam", "aws_secrets_manager"}, stringValueDefault(base, func(p *config.Profile) string { return p.Credentials.Provider }, "inline")),
		textField("user", "User", "Database user. Secrets Manager supplies this from the secret.", stringValue(base, func(p *config.Profile) string { return p.Connection.User })),
		textField("env_ref", "Env reference", "Environment variable name or ${ENV} reference. Enter - to clear a stored secret.", envRefValue(base)),
		passwordField("raw_password", "Raw password", "Stored inline in plaintext unless the store is encrypted. Leave blank to keep an existing secret.", ""),
		textField("secret_id", "Secret ID", "AWS Secrets Manager secret ID or ARN.", stringValue(base, func(p *config.Profile) string { return p.Credentials.SecretID })),
		textField("cred_profile", "AWS profile", "Optional AWS profile for Secrets Manager.", stringValue(base, func(p *config.Profile) string { return p.Credentials.Profile })),
		textField("cred_region", "AWS region", "Optional Secrets Manager region.", stringValue(base, func(p *config.Profile) string { return p.Credentials.Region })),
		textField("username_field", "User field", "JSON key in the secret that holds the database username.", stringValueDefault(base, func(p *config.Profile) string { return p.Credentials.UsernameField }, "username")),
		textField("password_field", "Password field", "JSON field containing the password.", stringValueDefault(base, func(p *config.Profile) string { return p.Credentials.PasswordField }, "password")),
		textField("version_stage", "Version stage", "Secrets Manager version stage.", stringValueDefault(base, func(p *config.Profile) string { return p.Credentials.VersionStage }, "AWSCURRENT")),

		boolField("use_tunnel", "Use SSM tunnel", "Forward through AWS Systems Manager before connecting.", tunnelValue(base)),
		textField("aws_profile", "AWS profile", "AWS profile used to start the SSM session.", awsStringValue(base, func(a *config.AWSConfig) string { return a.Profile })),
		textField("aws_region", "AWS region", "Optional SSM region.", awsStringValue(base, func(a *config.AWSConfig) string { return a.Region })),
		textField("target", "SSM target", "Instance ID or managed node target.", tunnelStringValue(base, func(t *config.SSMTunnel) string { return t.Target })),
		textField("document", "SSM document", "SSM document name.", tunnelStringValueDefault(base, func(t *config.SSMTunnel) string { return t.DocumentName }, "AWS-StartPortForwardingSessionToRemoteHost")),
		textField("remote_host", "Remote host", "Database host reachable from the SSM target.", tunnelParamValue(base, ssmparams.RemoteHostParameter)),
		textField("remote_port", "Remote port", "Database port on the remote host.", tunnelParamValueDefault(base, ssmparams.RemotePortParameter, "5432")),
		textField("local_port", "Local port", "Fixed local port. Leave blank to allocate an ephemeral loopback port.", tunnelParamValue(base, ssmparams.LocalPortParameter)),
		boolField("insecure_tls", "Insecure tunnel TLS", "Required only when a tunneled profile cannot verify the database certificate.", insecureTLSValue(base)),

		boolField("test_before_save", "Test before save", "Validate the draft before writing the store. Uncheck to save without testing.", true),
	}

	if f.rawStored {
		if rf := f.field("raw_password"); rf != nil {
			rf.input.Placeholder = "[stored — blank keeps]"
			rf.help = "A secret is already stored. Leave blank to keep it, or enter - to clear it."
		}
	}
	f.bindVisibility()
	f.setSize(width, height)
	if f.focus >= len(f.fields) {
		f.focus = 0
	}
	f.focusField()
	return f
}

func (f *formModel) bindVisibility() {
	byKey := map[string]*formField{}
	for _, field := range f.fields {
		byKey[field.key] = field
		field.section = formSection(field.key)
	}
	byKey["user"].hidden = func(m *formModel) bool { return m.value("provider") == "aws_secrets_manager" }
	byKey["env_ref"].hidden = func(m *formModel) bool { return m.value("provider") != "inline" }
	byKey["raw_password"].hidden = func(m *formModel) bool { return m.value("provider") != "inline" }
	for _, key := range []string{"secret_id", "username_field", "password_field", "version_stage"} {
		byKey[key].hidden = func(m *formModel) bool { return m.value("provider") != "aws_secrets_manager" }
	}
	for _, key := range []string{"cred_profile", "cred_region"} {
		byKey[key].hidden = func(m *formModel) bool {
			p := m.value("provider")
			return p != "aws_secrets_manager" && p != "aws_iam"
		}
	}
	byKey["ca_path"].hidden = func(m *formModel) bool { return m.value("ssl_ca") != "Custom file" }
	for _, key := range []string{"aws_profile", "aws_region", "target", "document", "remote_host", "remote_port", "local_port"} {
		byKey[key].hidden = func(m *formModel) bool { return !m.bool("use_tunnel") }
	}
	byKey["insecure_tls"].hidden = func(m *formModel) bool {
		return !m.bool("use_tunnel") || m.verifyTLS()
	}
}

func formSection(key string) string {
	switch key {
	case "name", "engine", "host", "port", "database", "sslmode":
		return "Connection"
	case "ssl_ca", "ca_path", "sslcert", "sslkey":
		return "TLS certificates"
	case "allow_writes", "max_rows":
		return "Behavior"
	case "provider", "user", "env_ref", "raw_password", "secret_id", "cred_profile", "cred_region", "username_field", "password_field", "version_stage":
		return "Authentication"
	case "use_tunnel", "aws_profile", "aws_region", "target", "document", "remote_host", "remote_port", "local_port", "insecure_tls":
		return "SSM tunnel"
	default:
		return "Before saving"
	}
}

func (f *formModel) setSize(width, height int) {
	f.width, f.height = width, height
	f.modalW = min(94, max(52, width-6))
	f.maxH = min(34, max(14, height-4))
	f.modalH = f.maxH
	f.innerW = f.modalW - 6
	f.innerH = f.modalH - 6
	for _, field := range f.fields {
		field.input.SetWidth(max(12, f.innerW-24))
	}
}

func (f *formModel) value(key string) string {
	field := f.field(key)
	if field == nil {
		return ""
	}
	if field.kind == fieldSelect {
		if len(field.options) == 0 {
			return ""
		}
		return field.options[field.opt]
	}
	return field.input.Value()
}

func (f *formModel) bool(key string) bool {
	field := f.field(key)
	return field != nil && field.boolVal
}

func (f *formModel) verifyTLS() bool {
	return config.VerifiesTLS(f.value("sslmode"))
}

func (f *formModel) field(key string) *formField {
	for _, field := range f.fields {
		if field.key == key {
			return field
		}
	}
	return nil
}

func (f *formModel) focusedField() *formField {
	if f.focus < 0 || f.focus >= len(f.fields) {
		return nil
	}
	return f.fields[f.focus]
}

func (f *formModel) visible() []*formField {
	out := make([]*formField, 0, len(f.fields))
	for _, field := range f.fields {
		if field.hidden == nil || !field.hidden(f) {
			out = append(out, field)
		}
	}
	return out
}

func (f *formModel) focusField() {
	for i, field := range f.fields {
		if i == f.focus {
			if field.kind == fieldText {
				field.input.Focus()
			}
			continue
		}
		field.input.Blur()
	}
}

func (f *formModel) moveFocus(delta int) {
	if len(f.fields) == 0 {
		return
	}
	for attempts := 0; attempts < len(f.fields); attempts++ {
		f.focus = (f.focus + delta + len(f.fields)) % len(f.fields)
		field := f.fields[f.focus]
		if field.hidden == nil || !field.hidden(f) {
			break
		}
	}
	f.focusField()
}

func (f *formModel) setValue(key, value string) {
	if field := f.field(key); field != nil {
		field.input.SetValue(value)
	}
}

func (f *formModel) focusKey(key string) {
	for i, field := range f.fields {
		if field.key == key {
			if field.hidden != nil && field.hidden(f) {
				return
			}
			f.focus = i
			f.focusField()
			return
		}
	}
}

// focusForError points the form at the field most likely responsible for a
// validation failure, so closing the error popup lands on the fix.
func (f *formModel) focusForError(message string) {
	switch {
	case strings.Contains(message, "allow_insecure_tunnel_tls"):
		f.focusKey("insecure_tls")
	case strings.Contains(message, "database is required"):
		f.focusKey("database")
	case strings.Contains(message, "name is required"):
		f.focusKey("name")
	case strings.Contains(message, "secret ID"):
		f.focusKey("secret_id")
	case strings.Contains(message, "aws.profile"):
		f.focusKey("aws_profile")
	case strings.Contains(message, "ssm_tunnel.target"):
		f.focusKey("target")
	case strings.Contains(message, "localPortNumber") || strings.Contains(message, "connection.port"):
		f.focusKey("local_port")
	case strings.Contains(message, "remote host"):
		f.focusKey("remote_host")
	case strings.Contains(message, "unknown engine"):
		f.focusKey("engine")
	case strings.Contains(message, "port must"):
		f.focusKey("port")
	case strings.Contains(message, "max rows"):
		f.focusKey("max_rows")
	case strings.Contains(message, "CA bundle path") || strings.Contains(message, "read CA bundle"):
		f.focusKey("ca_path")
	case strings.Contains(message, "credentials"):
		f.focusKey("provider")
	}
}

func (f *formModel) focusLast() bool {
	visible := f.visible()
	return len(visible) > 0 && f.fields[f.focus] == visible[len(visible)-1]
}

func (f *formModel) handleToggle(key string) tea.Cmd {
	if f.focus < 0 || f.focus >= len(f.fields) {
		return nil
	}
	field := f.fields[f.focus]
	switch field.kind {
	case fieldBool:
		if key == "space" || key == "left" || key == "right" {
			field.boolVal = !field.boolVal
			if field.key == "use_tunnel" && field.boolVal && f.base == nil && f.value("ssl_ca") == caLabelSystem {
				f.field("ssl_ca").opt = caOptionIndex(caLabelAWS)
			}
			if field.key == "use_tunnel" || field.key == "provider" || field.key == "sslmode" {
				f.ensureVisibleFocus()
			}
		}
	case fieldSelect:
		if len(field.options) == 0 {
			return nil
		}
		switch key {
		case "left":
			field.opt = (field.opt - 1 + len(field.options)) % len(field.options)
		case "right":
			field.opt = (field.opt + 1) % len(field.options)
		case "space":
			field.opt = (field.opt + 1) % len(field.options)
		}
		f.ensureVisibleFocus()
	}
	return nil
}

func (f *formModel) ensureVisibleFocus() {
	if f.focus < 0 || f.focus >= len(f.fields) {
		f.focus = 0
	}
	field := f.fields[f.focus]
	if field.hidden != nil && field.hidden(f) {
		f.moveFocus(1)
	}
}

func (f *formModel) update(msg tea.Msg) (*formModel, tea.Cmd) {
	if f.focus < 0 || f.focus >= len(f.fields) {
		return f, nil
	}
	field := f.fields[f.focus]
	if field.kind != fieldText {
		return f, nil
	}
	var cmd tea.Cmd
	field.input, cmd = field.input.Update(msg)
	return f, cmd
}

func (f *formModel) buildForSave() (profileDraft, bool, error) {
	p := config.Profile{}
	if f.base != nil {
		p = *f.base
		if f.base.AWS != nil {
			aws := *f.base.AWS
			p.AWS = &aws
		}
	}
	p.Name = strings.TrimSpace(f.value("name"))
	p.Connection.Engine = strings.TrimSpace(f.value("engine"))
	if p.Connection.Engine == "" {
		p.Connection.Engine = "postgres"
	}
	p.Connection.Host = strings.TrimSpace(f.value("host"))
	if p.Connection.Host == "" {
		p.Connection.Host = "127.0.0.1"
	}
	database := strings.TrimSpace(f.value("database"))
	databaseEmpty := database == ""
	if databaseEmpty {
		database = "postgres"
	}
	p.Connection.Database = database
	p.Connection.User = strings.TrimSpace(f.value("user"))
	if p.Name == "" {
		return profileDraft{}, false, fmt.Errorf("name is required")
	}
	p.Connection.SSLMode = strings.TrimSpace(f.value("sslmode"))
	if p.Connection.SSLMode == "" {
		p.Connection.SSLMode = "verify-full"
	}
	source, ok := caChoiceSource(f.value("ssl_ca"))
	if !ok {
		return profileDraft{}, false, fmt.Errorf("choose a CA source")
	}
	switch source {
	case certs.AWSRDS:
		p.Connection.SSLRootCert = certs.AWSRDS
	case certs.System:
		p.Connection.SSLRootCert = certs.System
	default:
		path := strings.TrimSpace(f.value("ca_path"))
		if path == "" {
			return profileDraft{}, false, fmt.Errorf("CA bundle path is required for Custom file")
		}
		if _, err := certs.Resolve(path); err != nil {
			return profileDraft{}, false, err
		}
		p.Connection.SSLRootCert = path
	}
	p.Connection.SSLCert = strings.TrimSpace(f.value("sslcert"))
	p.Connection.SSLKey = strings.TrimSpace(f.value("sslkey"))
	port, err := strconv.Atoi(strings.TrimSpace(f.value("port")))
	if err != nil || port < 0 || port > 65535 {
		return profileDraft{}, false, fmt.Errorf("port must be a number between 0 and 65535")
	}
	p.Connection.Port = port
	maxRows, err := strconv.Atoi(strings.TrimSpace(f.value("max_rows")))
	if err != nil || maxRows <= 0 {
		return profileDraft{}, false, fmt.Errorf("max rows must be a positive number")
	}
	p.MaxRows = maxRows
	p.AllowWrites = f.bool("allow_writes")
	p.Connection.AllowInsecureTunnelTLS = false

	p.Credentials.Provider = f.value("provider")
	switch p.Credentials.Provider {
	case "aws_iam":
		p.Credentials.Password = ""
		p.Credentials.SecretID = ""
		p.Credentials.Profile = strings.TrimSpace(f.value("cred_profile"))
		p.Credentials.Region = strings.TrimSpace(f.value("cred_region"))
		p.Credentials.UsernameField = ""
		p.Credentials.PasswordField = ""
		p.Credentials.VersionStage = ""
	case "aws_secrets_manager":
		p.Credentials.Password = ""
		p.Connection.User = ""
		p.Credentials.SecretID = strings.TrimSpace(f.value("secret_id"))
		p.Credentials.Profile = strings.TrimSpace(f.value("cred_profile"))
		p.Credentials.Region = strings.TrimSpace(f.value("cred_region"))
		p.Credentials.UsernameField = strings.TrimSpace(f.value("username_field"))
		p.Credentials.PasswordField = strings.TrimSpace(f.value("password_field"))
		p.Credentials.VersionStage = strings.TrimSpace(f.value("version_stage"))
		if p.Credentials.SecretID == "" {
			return profileDraft{}, false, fmt.Errorf("secret ID is required for AWS Secrets Manager")
		}
	default:
		p.Credentials.Provider = "inline"
		raw := strings.TrimSpace(f.value("raw_password"))
		env := strings.TrimSpace(f.value("env_ref"))
		switch {
		case raw == "-" || env == "-":
			p.Credentials.Password = ""
			raw = ""
			env = ""
		case raw != "":
			p.Credentials.Password = raw
			env = ""
		case env != "":
			if !strings.Contains(env, "${") {
				env = "${" + env + "}"
			}
			p.Credentials.Password = env
		}
		if raw == "" && env == "" && f.base != nil {
			p.Credentials.Password = f.base.Credentials.Password
		}
	}

	if f.bool("use_tunnel") {
		if p.AWS == nil {
			p.AWS = &config.AWSConfig{}
		}
		p.AWS.Profile = strings.TrimSpace(f.value("aws_profile"))
		p.AWS.Region = strings.TrimSpace(f.value("aws_region"))
		t := &config.SSMTunnel{
			Target:       strings.TrimSpace(f.value("target")),
			DocumentName: strings.TrimSpace(f.value("document")),
			Parameters:   map[string]interface{}{},
		}
		remoteHost := strings.TrimSpace(f.value("remote_host"))
		remotePort := strings.TrimSpace(f.value("remote_port"))
		localPort := strings.TrimSpace(f.value("local_port"))
		if remoteHost == "" {
			return profileDraft{}, false, fmt.Errorf("remote host is required for an SSM tunnel")
		}
		if remotePort == "" {
			remotePort = "5432"
		}
		ssmparams.SetScalar(t.Parameters, ssmparams.RemoteHostParameter, remoteHost)
		ssmparams.SetScalar(t.Parameters, ssmparams.RemotePortParameter, remotePort)
		if localPort != "" {
			ssmparams.SetScalar(t.Parameters, ssmparams.LocalPortParameter, localPort)
			lp, err := strconv.Atoi(localPort)
			if err != nil || lp <= 0 || lp > 65535 {
				return profileDraft{}, false, fmt.Errorf("local port must be between 1 and 65535")
			}
			p.Connection.Port = lp
		} else {
			p.Connection.Port = 0
		}
		p.Connection.Host = "127.0.0.1"
		p.AWS.SSMTunnel = t
		p.Connection.AllowInsecureTunnelTLS = f.bool("insecure_tls")
	} else {
		p.AWS = nil
	}

	cfg := &config.Config{Profiles: []config.Profile{p}}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return profileDraft{}, false, err
	}
	return profileDraft{profile: p, base: f.base, editing: f.editing, testBeforeSave: f.bool("test_before_save")}, databaseEmpty, nil
}

// build is the normal save path. buildForSave allows an empty database so the
// caller can discover databases before the profile is persisted.
func (f *formModel) build() (profileDraft, error) {
	draft, empty, err := f.buildForSave()
	if err != nil {
		return draft, err
	}
	if empty {
		return draft, fmt.Errorf("database is required")
	}
	return draft, nil
}

func (f *formModel) view() string {
	var rows []string
	lastSection := ""
	focusStart, focusEnd := 0, 0
	for _, field := range f.fields {
		if field.hidden != nil && field.hidden(f) {
			continue
		}
		if field.section != lastSection {
			if lastSection != "" {
				rows = append(rows, "")
			}
			rows = append(rows, styleMuted.Bold(true).Render(strings.ToUpper(field.section)))
			lastSection = field.section
		}
		start := len(rows)
		rendered := strings.Split(f.renderField(field), "\n")
		rows = append(rows, rendered...)
		if f.fields[f.focus] == field {
			focusStart = start
			focusEnd = len(rows)
		}
	}
	needed := len(rows) + 10
	if needed < f.maxH {
		f.modalH = max(12, needed)
		f.innerH = f.modalH - 6
	} else {
		f.modalH = f.maxH
		f.innerH = f.modalH - 6
	}
	innerH := max(3, f.innerH-4)
	if focusStart < f.offset {
		f.offset = focusStart
	}
	if focusEnd > f.offset+innerH {
		f.offset = focusEnd - innerH
	}
	if f.offset < 0 {
		f.offset = 0
	}
	end := min(len(rows), f.offset+innerH)
	visibleRows := rows[f.offset:end]

	var b strings.Builder
	b.WriteString(styleTitle.Render(f.title))
	b.WriteString("\n")
	b.WriteString(styleMuted.Render("esc cancel  ↑↓ move  ←→ change  enter next  ctrl+s save"))
	b.WriteString("\n\n")
	for _, row := range visibleRows {
		b.WriteString(row)
		b.WriteString("\n")
	}
	if f.offset > 0 {
		b.WriteString(styleMuted.Render("↑ more"))
	}
	if end < len(rows) {
		b.WriteString(styleMuted.Render("  ↓ more"))
	}
	if f.err != "" {
		b.WriteString("\n")
		b.WriteString(styleError.Render(f.err))
	}
	return b.String()
}

func (f *formModel) renderField(field *formField) string {
	labelStyle := styleMuted
	prefix := "  "
	if f.fields[f.focus] == field {
		labelStyle = styleAccent.Bold(true)
		prefix = styleAccent.Render("▌ ")
	}
	label := labelStyle.Render(padRight(field.label, 18))
	var value string
	switch field.kind {
	case fieldBool:
		box := "[ ]"
		if field.boolVal {
			box = styleSuccess.Render("[x]")
		}
		value = box
	case fieldSelect:
		if len(field.options) > 0 {
			opt := field.options[field.opt]
			value = styleCyan.Render("‹ " + opt + " ›")
			if f.fields[f.focus] == field {
				value = styleCyan.Bold(true).Render("‹ " + opt + " ›")
			}
		}
	default:
		if f.fields[f.focus] == field {
			value = field.input.View()
		} else {
			v := field.input.Value()
			if field.secret && v != "" {
				v = "••••••••"
			}
			if v == "" {
				v = styleMuted.Render("—")
			} else {
				v = truncate(v, max(10, f.innerW-22))
			}
			value = v
		}
	}
	line := prefix + label + value
	if f.fields[f.focus] == field && field.kind == fieldText {
		line += "\n" + "  " + styleMuted.Render(field.help)
	} else if f.fields[f.focus] == field {
		line += "  " + styleMuted.Render(field.help)
	}
	return line
}

const (
	caLabelAWS    = "AWS RDS (embedded)"
	caLabelSystem = "System roots"
	caLabelCustom = "Custom file"
)

var caOptions = []string{caLabelAWS, caLabelSystem, caLabelCustom}

func caChoiceValue(base *config.Profile) string {
	if base == nil {
		return caLabelSystem
	}
	switch certs.Classify(base.Connection.SSLRootCert) {
	case certs.SourceEmbedded:
		return caLabelAWS
	case certs.SourceSystem:
		if base.AWS != nil && tlsUsesCertificate(base.Connection.SSLMode) {
			return caLabelAWS
		}
		return caLabelSystem
	default:
		return caLabelCustom
	}
}

func caChoiceSource(label string) (string, bool) {
	switch label {
	case caLabelAWS:
		return certs.AWSRDS, true
	case caLabelSystem:
		return certs.System, true
	case caLabelCustom:
		return "", true
	default:
		return "", false
	}
}

func caOptionIndex(label string) int {
	for i, option := range caOptions {
		if option == label {
			return i
		}
	}
	return 0
}

func tlsUsesCertificate(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "require", "verify-ca", "verify-full":
		return true
	default:
		return false
	}
}

func caPathValue(base *config.Profile) string {
	if base == nil || certs.Classify(base.Connection.SSLRootCert) != certs.SourceFile {
		return ""
	}
	return certs.Canonical(base.Connection.SSLRootCert)
}

func textField(key, label, help, value string) *formField {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetValue(value)
	ti.CharLimit = 512
	return &formField{key: key, label: label, help: help, kind: fieldText, input: ti}
}

func passwordField(key, label, help, value string) *formField {
	field := textField(key, label, help, value)
	field.secret = true
	field.input.EchoMode = textinput.EchoPassword
	return field
}

func boolField(key, label, help string, value bool) *formField {
	return &formField{key: key, label: label, help: help, kind: fieldBool, boolVal: value}
}

func selectField(key, label, help string, options []string, value string) *formField {
	opt := 0
	for i, o := range options {
		if o == value {
			opt = i
			break
		}
	}
	return &formField{key: key, label: label, help: help, kind: fieldSelect, options: options, opt: opt}
}

func stringValue(base *config.Profile, fn func(*config.Profile) string) string {
	if base == nil {
		return ""
	}
	return fn(base)
}

func stringValueDefault(base *config.Profile, fn func(*config.Profile) string, def string) string {
	if base == nil {
		return def
	}
	v := fn(base)
	if v == "" {
		return def
	}
	return v
}

func intValue(base *config.Profile, fn func(*config.Profile) int, def int) string {
	if base == nil {
		return strconv.Itoa(def)
	}
	v := fn(base)
	if v == 0 {
		v = def
	}
	return strconv.Itoa(v)
}

func boolValue(base *config.Profile, fn func(*config.Profile) bool) bool {
	return base != nil && fn(base)
}

func envRefValue(base *config.Profile) string {
	if base == nil {
		return ""
	}
	if strings.Contains(base.Credentials.Password, "${") {
		return base.Credentials.Password
	}
	return ""
}

func tunnelValue(base *config.Profile) bool {
	return base != nil && base.AWS != nil && base.AWS.SSMTunnel != nil
}

func awsStringValue(base *config.Profile, fn func(*config.AWSConfig) string) string {
	if base == nil || base.AWS == nil {
		return ""
	}
	return fn(base.AWS)
}

func tunnelStringValue(base *config.Profile, fn func(*config.SSMTunnel) string) string {
	if base == nil || base.AWS == nil || base.AWS.SSMTunnel == nil {
		return ""
	}
	return fn(base.AWS.SSMTunnel)
}

func tunnelStringValueDefault(base *config.Profile, fn func(*config.SSMTunnel) string, def string) string {
	v := tunnelStringValue(base, fn)
	if v == "" {
		return def
	}
	return v
}

func tunnelParamValue(base *config.Profile, key string) string {
	return tunnelParamValueDefault(base, key, "")
}

func tunnelParamValueDefault(base *config.Profile, key, def string) string {
	if base == nil || base.AWS == nil || base.AWS.SSMTunnel == nil {
		return def
	}
	v := ssmparams.Scalar(base.AWS.SSMTunnel.Parameters, key)
	if v == "" {
		return def
	}
	return v
}

func insecureTLSValue(base *config.Profile) bool {
	return base != nil && base.Connection.AllowInsecureTunnelTLS
}
