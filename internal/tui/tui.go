package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/logbook"
	"github.com/ghrushneshr25/querion/internal/store"
)

// Backend is the admin control surface the TUI uses. *control.Client
// implements it; tests can inject a fake.
type Backend interface {
	Status(context.Context) (*control.Status, error)
	Preview(context.Context) (*control.ReloadPreview, error)
	Apply(context.Context, string, string) (*control.ReloadApply, error)
	Test(context.Context, control.TestRequest) (*control.TestResult, error)
	ListDatabases(context.Context, control.TestRequest) (*control.DatabaseList, error)
	RotateTokens(context.Context) (*control.TokenRotateResult, error)
	Shutdown(context.Context) error
}

type Options struct {
	Store     store.ConfigStore
	Backend   Backend
	Version   string
	DaemonErr error
}

type screen int

const (
	screenMain screen = iota
	screenForm
	screenRefresh
	screenConfirm
	screenEncryption
	screenHelp
	screenConflict
	screenMerge
	screenCopy
	screenTest
	screenDatabase
	screenError
)

type focusPane int

const (
	focusList focusPane = iota
	focusDetail
)

type Model struct {
	ctx     context.Context
	store   store.ConfigStore
	backend Backend
	version string

	width, height int
	ready         bool
	compact       bool
	focus         focusPane
	detailOpen    bool

	snap        *store.Snapshot
	storeErr    error
	storeState  string
	encrypted   bool
	profiles    []config.Profile
	selected    int
	listOffset  int
	filter      string
	filterInput textinput.Model
	filtering   bool
	lastSeen    string
	pending     bool
	daemonOK    bool
	daemonErr   error
	status      *control.Status
	loadedOnce  bool
	spinFrame   int

	screen      screen
	form        *formModel
	refresh     *refreshModel
	confirm     *confirmModel
	encryption  *encryptionModel
	conflict    *conflictModel
	merge       *mergeModel
	copyModal   *copyModel
	testModal   *testModel
	database    *databaseModel
	errorModal  *errorModel
	errorReturn screen
	errorRect   rect
	errorClose  rect
	bodyY       int

	pendingSave     *pendingSave
	databaseForSave bool
	dbRequest       uint64
	dbCancel        context.CancelFunc
	book            *logbook.Logger
	lastError       string
	lastErrorTitle  string
	lastStoreErr    string
	lastStatusErr   string

	busy         bool
	busyLabel    string
	toast        string
	toastIsError bool
	toastAt      time.Time

	layout layout
}

type layout struct {
	listX, listY, listW, listH int
	listContentY               int
	detailX, detailY           int
	detailW, detailH           int
}

type rect struct {
	x, y, w, h int
}

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

type pendingSave struct {
	profile config.Profile
	base    *config.Profile
	editing bool
}

func New(opts Options) *Model {
	ctx := context.Background()
	fi := textinput.New()
	fi.Prompt = ""
	fi.Placeholder = "name, database, or host"
	fi.CharLimit = 80
	m := &Model{
		ctx:         ctx,
		store:       opts.Store,
		backend:     opts.Backend,
		version:     opts.Version,
		filterInput: fi,
		screen:      screenMain,
	}
	if opts.Store != nil {
		dir := ""
		if p := opts.Store.Path(); p != "" {
			dir = filepath.Dir(p)
		} else if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".querion")
		}
		if dir != "" {
			if book, err := logbook.Open(dir); err == nil {
				m.book = book
			}
		}
	}
	if opts.DaemonErr != nil {
		m.daemonErr = opts.DaemonErr
		m.logError("daemon", opts.DaemonErr)
	}
	return m
}

func Run(ctx context.Context, opts Options) error {
	if opts.Store == nil {
		return errors.New("tui: store is required")
	}
	m := New(opts)
	m.ctx = ctx
	defer func() { _ = m.book.Close() }()
	m.logInfo("app", "started version=%s", opts.Version)
	p := tea.NewProgram(m, tea.WithContext(ctx))
	_, err := p.Run()
	if err != nil {
		m.logError("app", err)
	} else {
		m.logInfo("app", "stopped")
	}
	return err
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.loadCmd(), m.tickCmd())
}

func (m *Model) logInfo(component, format string, args ...any) {
	if m.book != nil {
		m.book.Infof(component, format, args...)
	}
}

func (m *Model) recordError(component string, err error) {
	if err == nil {
		return
	}
	if m.book != nil {
		m.book.Error(component, err)
	}
	m.lastErrorTitle = component
	m.lastError = err.Error()
	m.setToast(component+": "+shortError(err), true)
}

func (m *Model) logError(component string, err error) {
	if err == nil {
		return
	}
	m.recordError(component, err)
	m.openError(component, err.Error())
}

func (m *Model) openError(component, text string) {
	if m.screen != screenError {
		m.errorReturn = m.screen
	}
	m.screen = screenError
	m.errorModal = &errorModel{title: component, text: text}
}

func (m *Model) closeError() {
	m.screen = m.errorReturn
	if m.screen == screenForm && m.form == nil {
		m.screen = screenMain
	}
	if m.screen == screenDatabase && m.database == nil {
		m.screen = screenMain
	}
	m.errorModal = nil
	m.errorRect = rect{}
	m.errorClose = rect{}
}

func (m *Model) setToast(s string, isErr bool) {
	m.toast = s
	m.toastIsError = isErr
	m.toastAt = time.Now()
}

func (m *Model) beginBusy(label string) tea.Cmd {
	m.busy = true
	m.busyLabel = label
	m.spinFrame = 0
	return spinCmd()
}

func (m *Model) endBusy() {
	m.busy = false
	m.busyLabel = ""
}

func (m *Model) selectedProfile() *config.Profile {
	v := m.visibleProfiles()
	if len(v) == 0 {
		return nil
	}
	if m.selected < 0 {
		m.selected = 0
	}
	if m.selected >= len(v) {
		m.selected = len(v) - 1
	}
	p := v[m.selected]
	return &p
}

func (m *Model) visibleProfiles() []config.Profile {
	q := normalizeFilter(m.filter)
	if q == "" {
		return m.profiles
	}
	out := make([]config.Profile, 0, len(m.profiles))
	for _, p := range m.profiles {
		hay := normalizeFilter(p.Name + " " + p.EngineName() + " " + p.Connection.Database + " " + p.Connection.Host)
		if containsFilter(hay, q) {
			out = append(out, p)
		}
	}
	return out
}

func (m *Model) selectByName(name string) {
	v := m.visibleProfiles()
	for i := range v {
		if v[i].Name == name {
			m.selected = i
			return
		}
	}
	if m.selected >= len(v) {
		m.selected = max(0, len(v)-1)
	}
}

func (m *Model) selectProfile(id, name string) {
	if id != "" {
		v := m.visibleProfiles()
		for i := range v {
			if v[i].ID == id {
				m.selected = i
				return
			}
		}
	}
	m.selectByName(name)
}

func (m *Model) canWrite() bool {
	return m.store != nil && m.storeErr == nil && m.snap != nil && m.storeState != "locked" && m.storeState != "corrupt"
}
