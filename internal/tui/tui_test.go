package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
)

type fakeBackend struct {
	status   *control.Status
	preview  *control.ReloadPreview
	applied  int
	applyErr error
	tested   int
	test     *control.TestResult
}

func (f *fakeBackend) Status(context.Context) (*control.Status, error) {
	if f.status != nil {
		return f.status, nil
	}
	return &control.Status{Generation: 1}, nil
}
func (f *fakeBackend) Preview(context.Context) (*control.ReloadPreview, error) {
	if f.preview != nil {
		return f.preview, nil
	}
	return &control.ReloadPreview{Generation: 1, StoreRevision: "rev", ContentHash: "hash"}, nil
}
func (f *fakeBackend) Apply(context.Context, string, string) (*control.ReloadApply, error) {
	f.applied++
	if f.applyErr != nil {
		return nil, f.applyErr
	}
	return &control.ReloadApply{Applied: true, Generation: 2, StoreRevision: "rev2"}, nil
}
func (f *fakeBackend) Test(context.Context, control.TestRequest) (*control.TestResult, error) {
	f.tested++
	if f.test != nil {
		return f.test, nil
	}
	return &control.TestResult{OK: true, LatencyMS: 4}, nil
}
func (f *fakeBackend) ListDatabases(context.Context, control.TestRequest) (*control.DatabaseList, error) {
	return &control.DatabaseList{Databases: []string{"app", "postgres"}, MaintenanceDatabase: "postgres"}, nil
}
func (f *fakeBackend) RotateTokens(context.Context) (*control.TokenRotateResult, error) {
	return &control.TokenRotateResult{TokenGeneration: "gen"}, nil
}
func (f *fakeBackend) Shutdown(context.Context) error { return nil }

func newTestModel(t *testing.T, n int) (*Model, *store.Store, *fakeBackend) {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir+"/connections.json", &store.MemoryKeyProvider{Keys: map[string][]byte{}})
	if _, err := st.Save(store.Update{Mutate: func(c *config.Config) error {
		for i := 0; i < n; i++ {
			c.Profiles = append(c.Profiles, config.Profile{
				Name: "local" + string(rune('a'+i)),
				Connection: config.Connection{
					Host: "127.0.0.1", Port: 5432, Database: "db" + string(rune('a'+i)),
					User: "u", SSLMode: "disable",
				},
				Credentials: config.Credentials{Provider: "inline", Password: "${PW}"},
				MaxRows:     1000,
			})
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	be := &fakeBackend{}
	m := New(Options{Store: st, Backend: be, Version: "test"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	m.Update(loadedMsg{snap: snap, status: &control.Status{Generation: 1}})
	return m, st, be
}

func press(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	default:
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	}
}

func TestPasteIntoFocusedInputs(t *testing.T) {
	m, _, _ := newTestModel(t, 1)
	m.openAddForm()
	m.Update(tea.PasteMsg{Content: "pasted-name"})
	if got := m.form.value("name"); got != "pasted-name" {
		t.Fatalf("form paste = %q", got)
	}
	m.Update(press("esc"))
	m.Update(press("/"))
	m.Update(tea.PasteMsg{Content: "loc"})
	if m.filter != "loc" {
		t.Fatalf("filter paste = %q", m.filter)
	}
}

func TestErrorDetailModalAndLogTrail(t *testing.T) {
	m, _, _ := newTestModel(t, 1)
	m.logError("refresh preview", errors.New("full failure detail that was too long for the footer"))
	if m.book == nil {
		t.Fatal("logbook not opened")
	}
	if _, err := os.Stat(m.book.Path()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(m.book.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "full failure detail") {
		t.Fatalf("log trail missing detail: %s", raw)
	}
	if m.screen != screenError || m.errorModal == nil {
		t.Fatal("error modal did not open automatically")
	}
	if !strings.Contains(m.View().Content, "full failure detail") {
		t.Fatal("error modal missing detail")
	}
	if m.errorClose.w == 0 {
		t.Fatal("close button was not laid out")
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.errorClose.x + 1, Y: m.errorClose.y})
	if m.screen != screenMain {
		t.Fatal("cross did not close the error modal")
	}
	m.Update(press("!"))
	if m.screen != screenError {
		t.Fatal("! did not reopen the last error")
	}
	m.Update(press("esc"))
	if m.screen != screenMain {
		t.Fatal("esc did not close the error modal")
	}
}

func TestViewExactDimensions(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 20}, {44, 12}} {
		m, _, _ := newTestModel(t, 2)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View()
		if got := lipgloss.Width(v.Content); got != size[0] {
			t.Fatalf("%dx%d width=%d", size[0], size[1], got)
		}
		if got := lipgloss.Height(v.Content); got != size[1] {
			t.Fatalf("%dx%d height=%d", size[0], size[1], got)
		}
		if !v.AltScreen {
			t.Fatal("TUI must use the alternate screen")
		}
	}
}

func TestMainNavigationAndFilter(t *testing.T) {
	m, _, _ := newTestModel(t, 3)
	if m.selected != 0 {
		t.Fatal("selection should start at 0")
	}
	m.Update(press("j"))
	if m.selected != 1 {
		t.Fatalf("j selected %d", m.selected)
	}
	m.Update(press("k"))
	if m.selected != 0 {
		t.Fatalf("k selected %d", m.selected)
	}
	m.Update(press("/"))
	for _, r := range "localc" {
		m.Update(press(string(r)))
	}
	m.Update(press("enter"))
	if len(m.visibleProfiles()) != 1 || m.visibleProfiles()[0].Name != "localc" {
		t.Fatalf("filtered: %+v", m.visibleProfiles())
	}
	m.Update(press("esc"))
	if m.filter != "" || len(m.visibleProfiles()) != 3 {
		t.Fatalf("filter did not clear: %q %d", m.filter, len(m.visibleProfiles()))
	}
}

func TestHelpAndCompactMode(t *testing.T) {
	m, _, _ := newTestModel(t, 2)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if !m.compact {
		t.Fatal("expected compact layout")
	}
	m.Update(press("?"))
	if m.screen != screenHelp {
		t.Fatal("help did not open")
	}
	if !strings.Contains(m.View().Content, "Keyboard shortcuts") {
		t.Fatal("help content missing")
	}
	m.Update(press("esc"))
	if m.screen != screenMain {
		t.Fatal("help did not close")
	}
	m.Update(press("enter"))
	if !m.detailOpen {
		t.Fatal("enter should open detail in compact mode")
	}
	m.Update(press("esc"))
	if m.detailOpen {
		t.Fatal("esc should return to the list")
	}
}

func TestAddFormBuild(t *testing.T) {
	m, _, _ := newTestModel(t, 0)
	m.openAddForm()
	if m.screen != screenForm || m.form == nil {
		t.Fatal("form did not open")
	}
	f := m.form
	f.field("name").input.SetValue("local")
	f.field("database").input.SetValue("app")
	f.field("user").input.SetValue("dev")
	f.field("sslmode").opt = 5 // verify-full
	f.field("env_ref").input.SetValue("PW")
	caPath := filepath.Join(t.TempDir(), "rds-ca.pem")
	if err := os.WriteFile(caPath, []byte("test CA"), 0600); err != nil {
		t.Fatal(err)
	}
	f.field("ssl_ca").opt = 2 // Custom file
	f.setValue("ca_path", caPath)
	f.setValue("sslcert", "/home/me/client.pem")
	f.setValue("sslkey", "/home/me/client.key")
	p, err := f.build()
	if err != nil {
		t.Fatal(err)
	}
	if p.profile.Name != "local" || p.profile.Connection.Database != "app" || p.profile.Credentials.Password != "${PW}" {
		t.Fatalf("profile: %+v", p.profile)
	}
	if p.profile.Connection.SSLMode != "verify-full" {
		t.Fatalf("sslmode: %q", p.profile.Connection.SSLMode)
	}
	if p.profile.Connection.SSLRootCert != caPath ||
		p.profile.Connection.SSLCert != "/home/me/client.pem" ||
		p.profile.Connection.SSLKey != "/home/me/client.key" {
		t.Fatalf("certificate fields: %+v", p.profile.Connection)
	}
	if !strings.Contains(m.View().Content, "New connection") {
		t.Fatal("form view missing")
	}
}

func TestCASourceDefaults(t *testing.T) {
	if got := caChoiceValue(nil); got != caLabelSystem {
		t.Fatalf("new profile CA source = %q", got)
	}
	aws := &config.Profile{AWS: &config.AWSConfig{Profile: "prod"}}
	if got := caChoiceValue(aws); got != caLabelAWS {
		t.Fatalf("AWS profile CA source = %q", got)
	}
	awsPlain := &config.Profile{AWS: &config.AWSConfig{Profile: "prod"}, Connection: config.Connection{SSLMode: "disable"}}
	if got := caChoiceValue(awsPlain); got != caLabelSystem {
		t.Fatalf("TLS-disabled AWS profile CA source = %q", got)
	}
	embedded := &config.Profile{Connection: config.Connection{SSLRootCert: certs.AWSRDS}}
	if got := caChoiceValue(embedded); got != caLabelAWS {
		t.Fatalf("embedded CA source = %q", got)
	}
	custom := &config.Profile{Connection: config.Connection{SSLRootCert: "/tmp/ca.pem"}}
	if got := caChoiceValue(custom); got != caLabelCustom {
		t.Fatalf("custom CA source = %q", got)
	}
	if got := caPathValue(custom); got != "/tmp/ca.pem" {
		t.Fatalf("custom CA path = %q", got)
	}
	if got := caPathValue(embedded); got != "" {
		t.Fatalf("embedded CA path = %q", got)
	}
}

func TestSaveWithEmptyDatabasePromptsForSelection(t *testing.T) {
	m, st, _ := newTestModel(t, 0)
	m.openAddForm()
	f := m.form
	f.setValue("name", "newdb")
	f.setValue("engine", "postgres")
	f.setValue("host", "127.0.0.1")
	f.setValue("port", "5432")
	f.setValue("user", "u")
	f.setValue("sslmode", "disable")
	f.setValue("env_ref", "PW")
	f.setValue("max_rows", "1000")
	f.field("test_before_save").boolVal = false
	if cmd := m.saveForm(); cmd == nil {
		t.Fatal("expected discovery command")
	} else {
		runCmd(m, cmd)
	}
	if m.screen != screenDatabase || m.database == nil {
		t.Fatalf("expected database picker, screen=%v", m.screen)
	}
	if len(m.database.names) != 2 {
		t.Fatalf("databases: %+v", m.database.names)
	}
	if !strings.Contains(m.View().Content, "Select database") {
		t.Fatal("database picker not rendered")
	}
	m.Update(press("down"))
	if m.database.selected != 1 {
		t.Fatalf("database selection = %d", m.database.selected)
	}
	m.Update(press("up"))
	_, cmd := m.handleDatabaseKey(press("enter"))
	// Selecting the first database continues the save flow.
	runCmd(m, cmd)
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range snap.Config.Profiles {
		if p.Name == "newdb" {
			found = true
			if p.Connection.Database != "app" {
				t.Fatalf("database = %q", p.Connection.Database)
			}
		}
	}
	if !found {
		t.Fatalf("profile not saved: %+v", snap.Config.Profiles)
	}
}

func TestTunnelTLSValidationFocusesOptIn(t *testing.T) {
	m, _, _ := newTestModel(t, 0)
	m.openAddForm()
	f := m.form
	f.setValue("name", "prod-apac")
	f.setValue("database", "app")
	f.setValue("user", "u")
	f.setValue("env_ref", "PW")
	f.field("use_tunnel").boolVal = true
	f.field("sslmode").opt = 1 // allow
	f.setValue("aws_profile", "prod")
	f.setValue("target", "i-123")
	f.setValue("remote_host", "db.example")
	f.setValue("remote_port", "5432")
	if cmd := m.saveForm(); cmd != nil {
		t.Fatal("validation should fail before discovery/save")
	}
	if m.screen != screenError {
		t.Fatal("validation error popup did not open")
	}
	if got := f.focusedField(); got == nil || got.key != "insecure_tls" {
		t.Fatalf("focused field = %+v, want insecure_tls", got)
	}
	m.closeError()
	if m.screen != screenForm {
		t.Fatal("closing error should return to the form")
	}
}

func TestDatabaseDiscoveryCanBeCancelled(t *testing.T) {
	m, _, _ := newTestModel(t, 0)
	m.openAddForm()
	f := m.form
	f.setValue("name", "slow")
	f.setValue("database", "")
	f.setValue("user", "u")
	f.setValue("env_ref", "PW")
	cmd := m.saveForm()
	if cmd == nil || !m.busy || m.dbCancel == nil {
		t.Fatal("expected a cancellable discovery operation")
	}
	m.Update(press("esc"))
	if m.busy || m.dbCancel != nil {
		t.Fatal("esc did not cancel discovery")
	}
	if f.err != "Database discovery cancelled." {
		t.Fatalf("form error = %q", f.err)
	}
	// A late result from the cancelled request must be ignored.
	runCmd(m, cmd)
	if m.screen != screenForm || m.database != nil {
		t.Fatalf("late discovery result changed screen=%v", m.screen)
	}
}

func TestRefreshRequiresTypedConfirmation(t *testing.T) {
	m, _, be := newTestModel(t, 1)
	m.screen = screenRefresh
	m.refresh = newRefreshModel(&control.ReloadPreview{
		Generation: 1, StoreRevision: "rev", ContentHash: "hash",
		Diff: control.Diff{SecurityRelevant: true, Changed: []string{"local"}, SecurityDetail: []string{"local (changed)"}},
	})
	if !m.refresh.requireTyped {
		t.Fatal("security-relevant preview must require typing apply")
	}
	m.refresh.typed.SetValue("nope")
	m.Update(press("enter"))
	if m.refresh == nil || m.refresh.err == "" {
		t.Fatal("expected typed confirmation error")
	}
	m.refresh.typed.SetValue("apply")
	_, cmd := m.Update(press("enter"))
	if cmd == nil {
		t.Fatal("expected apply command")
	}
	runCmd(m, cmd)
	if be.applied != 1 {
		t.Fatalf("apply count %d", be.applied)
	}
	if m.pending {
		t.Fatal("pending should clear after apply")
	}
}

func TestSaveAppliesImmediately(t *testing.T) {
	m, st, be := newTestModel(t, 1)
	snap, err := st.Save(store.Update{ExpectedRevision: m.snap.Revision, Mutate: func(c *config.Config) error {
		c.Profiles[0].Name = "renamed"
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(savedMsg{snap: snap, name: "renamed"})
	runCmd(m, cmd)
	if be.applied != 1 {
		t.Fatalf("apply count = %d, want 1", be.applied)
	}
	if m.pending {
		t.Fatal("pending should clear after a successful apply")
	}
	p := m.selectedProfile()
	if p == nil || p.Name != "renamed" || p.ID == "" {
		t.Fatalf("selection after save = %+v", p)
	}
}

func TestSaveApplyFailureKeepsPending(t *testing.T) {
	m, st, be := newTestModel(t, 1)
	be.applyErr = errors.New("daemon unavailable")
	snap, err := st.Save(store.Update{ExpectedRevision: m.snap.Revision, Mutate: func(c *config.Config) error {
		c.Profiles[0].Name = "renamed"
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(savedMsg{snap: snap, name: "renamed"})
	runCmd(m, cmd)
	if be.applied != 1 {
		t.Fatalf("apply count = %d, want 1", be.applied)
	}
	if !m.pending {
		t.Fatal("pending must remain when apply fails")
	}
	if !m.toastIsError || !strings.Contains(m.toast, "Apply failed") {
		t.Fatalf("toast = %q (error=%v)", m.toast, m.toastIsError)
	}
}

func TestSelectionFollowsProfileID(t *testing.T) {
	m, _, _ := newTestModel(t, 2)
	a, b := m.profiles[0], m.profiles[1]
	m.selected = 1 // b
	snap := &store.Snapshot{
		Config: &config.Config{Profiles: []config.Profile{
			{ID: b.ID, Name: "renamed-b"},
			{ID: a.ID, Name: a.Name},
		}},
		Revision: "r2",
	}
	m.Update(loadedMsg{snap: snap, status: &control.Status{Generation: 1}})
	p := m.selectedProfile()
	if p == nil || p.ID != b.ID || p.Name != "renamed-b" {
		t.Fatalf("selection did not follow id: %+v", p)
	}
}

func fillValidAddForm(m *Model, name string) *formModel {
	m.openAddForm()
	f := m.form
	f.setValue("name", name)
	f.setValue("database", "app")
	f.setValue("user", "u")
	f.setValue("sslmode", "disable")
	f.setValue("env_ref", "PW")
	return f
}

func TestAddTestsByDefault(t *testing.T) {
	m, st, be := newTestModel(t, 0)
	f := fillValidAddForm(m, "validated")
	if !f.bool("test_before_save") {
		t.Fatal("test-before-save must default to true")
	}
	runCmd(m, m.saveForm())
	if be.tested != 1 {
		t.Fatalf("validation count = %d, want 1", be.tested)
	}
	runCmd(m, m.savePending())
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Config.ProfileByName("validated"); !ok {
		t.Fatal("validated profile was not saved")
	}
}

func TestAddCanSkipValidation(t *testing.T) {
	m, st, be := newTestModel(t, 0)
	f := fillValidAddForm(m, "skipped")
	f.field("test_before_save").boolVal = false
	runCmd(m, m.saveForm())
	if be.tested != 0 {
		t.Fatalf("validation count = %d, want 0", be.tested)
	}
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Config.ProfileByName("skipped"); !ok {
		t.Fatal("profile was not saved when validation was skipped")
	}
}

func TestDetailWarnsWhenCertificateValidationOff(t *testing.T) {
	m, _, _ := newTestModel(t, 1)
	if !strings.Contains(m.View().Content, "certificate validation is off") {
		t.Fatal("detail pane does not warn about disabled certificate validation")
	}
}

func TestNewTunnelDefaultsToEmbeddedCA(t *testing.T) {
	m, _, _ := newTestModel(t, 0)
	m.openAddForm()
	f := m.form
	f.focusKey("use_tunnel")
	f.handleToggle("right")
	if got := f.value("ssl_ca"); got != caLabelAWS {
		t.Fatalf("new tunnel CA source = %q", got)
	}
}

func TestSaveCopyAssignsFreshID(t *testing.T) {
	m, st, _ := newTestModel(t, 1)
	src := m.profiles[0]
	runCmd(m, m.saveCopy(&conflictModel{
		conflict: &store.Conflict{Profile: src.Name},
		draft:    src,
	}, "copy"))
	snap, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	copied, ok := snap.Config.ProfileByName("copy")
	if !ok {
		t.Fatal("copy was not saved")
	}
	if copied.ID == "" || copied.ID == src.ID {
		t.Fatalf("copy id = %q, source id = %q", copied.ID, src.ID)
	}
}

func TestNoDiffPreviewClearsPending(t *testing.T) {
	m, _, _ := newTestModel(t, 1)
	m.pending = true
	m.handlePreview(previewMsg{
		preview: &control.ReloadPreview{Generation: 1, StoreRevision: "rev", ContentHash: "hash"},
		open:    true,
	})
	if m.pending {
		t.Fatal("a no-diff preview must clear pending")
	}
}

func runCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmd(m, c)
		}
		return
	}
	m.Update(msg)
}

func TestMouseClickSelectsRow(t *testing.T) {
	m, _, _ := newTestModel(t, 3)
	_ = m.View() // populate layout
	x := 2
	y := m.layout.listContentY + 2 // second row (two lines per item)
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	if m.selected != 1 {
		t.Fatalf("mouse selected %d", m.selected)
	}
}
