package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ready = true
		m.compact = msg.Width < 78
		m.filterInput.SetWidth(max(10, msg.Width/4))
		if m.form != nil {
			m.form.setSize(msg.Width, msg.Height)
		}
		return m, nil

	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.handleKey(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)

	case tea.MouseClickMsg:
		m.handleMouseClick(msg.Mouse())
		return m, nil

	case tea.MouseWheelMsg:
		m.handleMouseWheel(msg.Mouse())
		return m, nil

	case loadedMsg:
		return m.handleLoaded(msg)

	case previewMsg:
		return m.handlePreview(msg)

	case appliedMsg:
		return m.handleApplied(msg)

	case mergeReadyMsg:
		m.endBusy()
		if msg.err != nil {
			m.recordError("merge", msg.err)
			if m.conflict != nil {
				m.screen = screenConflict
				m.conflict.err = msg.err.Error()
			}
			return m, nil
		}
		if len(msg.unresolved) == 0 && msg.merged != nil && m.conflict != nil {
			c := m.conflict
			c.err = ""
			m.screen = screenMain
			m.conflict = nil
			m.beginBusy("Saving merged connection…")
			return m, m.saveResolvedCmd(c, *msg.merged)
		}
		if m.conflict == nil {
			m.screen = screenMain
			return m, nil
		}
		m.screen = screenMerge
		m.merge = &mergeModel{
			conflict:   m.conflict,
			current:    msg.current,
			unresolved: msg.unresolved,
			choices:    map[string]bool{},
		}
		return m, nil

	case savedMsg:
		return m.handleSaved(msg)

	case testedMsg:
		return m.handleTested(msg)

	case databasesMsg:
		return m.handleDatabases(msg)

	case encryptionMsg:
		return m.handleEncryption(msg)

	case tokensMsg:
		m.endBusy()
		if msg.err != nil {
			m.logError("token rotate", msg.err)
		} else {
			if setter, ok := m.backend.(interface{ SetAdminToken(string) }); ok {
				if tk, err := tokens.Load(); err == nil {
					setter.SetAdminToken(tk.Admin)
				}
			}
			m.logInfo("token rotate", "generation=%s", msg.generation)
			m.setToast("Token generation rotated: "+shortID(msg.generation)+". New connections use the new token.", false)
		}
		return m, nil

	case tickMsg:
		cmds := []tea.Cmd{m.tickCmd()}
		if m.toast != "" && time.Since(m.toastAt) > 6*time.Second {
			m.toast = ""
		}
		if m.screen == screenMain && !m.busy {
			cmds = append(cmds, m.loadCmd())
		}
		return m, tea.Batch(cmds...)

	case spinMsg:
		if m.busy {
			m.spinFrame++
			return m, spinCmd()
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	switch m.screen {
	case screenForm:
		if m.form != nil && !m.busy {
			var cmd tea.Cmd
			m.form, cmd = m.form.update(msg)
			return m, cmd
		}
	case screenCopy:
		if m.copyModal != nil {
			var cmd tea.Cmd
			m.copyModal.input, cmd = m.copyModal.input.Update(msg)
			return m, cmd
		}
	case screenDatabase:
		if m.database != nil {
			var cmd tea.Cmd
			m.database.filter, cmd = m.database.filter.Update(msg)
			m.database.applyFilter()
			return m, cmd
		}
	case screenRefresh:
		if m.refresh != nil && m.refresh.requireTyped {
			var cmd tea.Cmd
			m.refresh.typed, cmd = m.refresh.typed.Update(msg)
			return m, cmd
		}
	default:
		if m.filtering {
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(msg)
			m.filter = m.filterInput.Value()
			m.selected = 0
			return m, cmd
		}
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch m.screen {
	case screenForm:
		return m.handleFormKey(msg)
	case screenRefresh:
		return m.handleRefreshKey(msg)
	case screenConfirm:
		return m.handleConfirmKey(msg)
	case screenEncryption:
		return m.handleEncryptionKey(msg)
	case screenHelp:
		switch msg.String() {
		case "esc", "?", "q":
			m.screen = screenMain
		}
		return m, nil
	case screenConflict:
		return m.handleConflictKey(msg)
	case screenMerge:
		return m.handleMergeKey(msg)
	case screenCopy:
		return m.handleCopyKey(msg)
	case screenDatabase:
		return m.handleDatabaseKey(msg)
	case screenError:
		return m.handleErrorKey(msg)
	case screenTest:
		switch msg.String() {
		case "enter", "esc", "q":
			m.screen = screenMain
			m.testModal = nil
		}
		return m, nil
	default:
		return m.handleMainKey(msg)
	}
}

func (m *Model) handleMainKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	if m.filtering {
		switch msg.String() {
		case "esc":
			m.filtering = false
			m.filter = ""
			m.filterInput.SetValue("")
			m.filterInput.Blur()
			m.selected = 0
			return m, nil
		case "enter":
			m.filtering = false
			m.filter = m.filterInput.Value()
			m.filterInput.Blur()
			m.selected = 0
			return m, nil
		case "up", "ctrl+p":
			m.moveSelection(-1)
			return m, nil
		case "down", "ctrl+n":
			m.moveSelection(1)
			return m, nil
		case "ctrl+u":
			m.filterInput.SetValue("")
			m.filter = ""
			m.selected = 0
			return m, nil
		}
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		m.filter = m.filterInput.Value()
		m.selected = 0
		return m, cmd
	}

	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "?":
		m.screen = screenHelp
		return m, nil
	case "!":
		if m.lastError == "" {
			m.setToast("No error recorded in this session.", true)
			return m, nil
		}
		m.openError(m.lastErrorTitle, m.lastError)
		return m, nil
	case "/":
		m.filtering = true
		m.filterInput.SetValue("")
		m.filterInput.Focus()
		return m, nil
	case "tab":
		if m.compact {
			m.detailOpen = !m.detailOpen
			if m.detailOpen {
				m.focus = focusDetail
			} else {
				m.focus = focusList
			}
		} else {
			if m.focus == focusList {
				m.focus = focusDetail
			} else {
				m.focus = focusList
			}
		}
		return m, nil
	case "enter":
		if m.compact {
			if m.selectedProfile() != nil {
				m.detailOpen = true
				m.focus = focusDetail
				return m, nil
			}
		}
		m.focus = focusDetail
		return m, nil
	case "esc":
		if m.compact && m.detailOpen {
			m.detailOpen = false
			m.focus = focusList
			return m, nil
		}
		if m.filter != "" {
			m.filter = ""
			m.filterInput.SetValue("")
			m.selected = 0
		}
		return m, nil
	case "up", "k", "ctrl+p":
		m.moveSelection(-1)
		return m, nil
	case "down", "j", "ctrl+n":
		m.moveSelection(1)
		return m, nil
	case "pgup":
		m.moveSelection(-max(1, m.listPageSize()))
		return m, nil
	case "pgdown":
		m.moveSelection(max(1, m.listPageSize()))
		return m, nil
	case "home", "g":
		m.selected = 0
		return m, nil
	case "end", "G":
		m.selected = max(0, len(m.visibleProfiles())-1)
		return m, nil
	case "a":
		return m, m.openAddForm()
	case "e":
		p := m.selectedProfile()
		if p == nil {
			return m, nil
		}
		return m, m.openEditForm(*p)
	case "d":
		p := m.selectedProfile()
		if p == nil {
			return m, nil
		}
		return m, m.confirmDelete(*p)
	case "t":
		p := m.selectedProfile()
		if p == nil {
			return m, nil
		}
		m.pendingSave = nil
		return m, tea.Batch(m.beginBusy("Testing connection "+p.Name+"…"), m.testCmd(*p))
	case "r":
		if m.backend == nil {
			m.setToast("Daemon is unavailable; start querion from a terminal with the required environment.", true)
			return m, nil
		}
		if m.storeErr != nil {
			m.setToast("The store is unavailable; fix access before refreshing.", true)
			return m, nil
		}
		return m, tea.Batch(m.beginBusy("Preparing refresh preview…"), m.previewCmd(true))
	case "x":
		m.screen = screenEncryption
		m.encryption = &encryptionModel{encrypted: m.encrypted}
		return m, nil
	case "ctrl+r":
		return m, m.loadCmd()
	}
	return m, nil
}

func (m *Model) handleFormKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		if msg.String() == "esc" && m.dbCancel != nil {
			m.dbCancel()
			m.dbCancel = nil
			m.dbRequest++
			m.databaseForSave = false
			m.endBusy()
			if m.form != nil {
				m.form.err = "Database discovery cancelled."
			}
			m.setToast("Database discovery cancelled.", false)
		}
		return m, nil
	}
	if m.form == nil {
		m.screen = screenMain
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.form = nil
		m.screen = screenMain
		m.setToast("Cancelled; no changes written.", false)
		return m, nil
	case "ctrl+s":
		return m, m.saveForm()
	case "enter":
		if m.form.focusLast() {
			return m, m.saveForm()
		}
		m.form.moveFocus(1)
		return m, nil
	case "tab", "down":
		m.form.moveFocus(1)
		return m, nil
	case "shift+tab", "up":
		m.form.moveFocus(-1)
		return m, nil
	case "left", "right", "space":
		if f := m.form.focusedField(); f != nil && f.kind != fieldText {
			return m, m.form.handleToggle(msg.String())
		}
	}
	var cmd tea.Cmd
	m.form, cmd = m.form.update(msg)
	return m, cmd
}

func (m *Model) saveForm() tea.Cmd {
	if m.form == nil {
		return nil
	}
	draft, empty, err := m.form.buildForSave()
	if err != nil {
		m.form.focusForError(err.Error())
		m.form.err = err.Error()
		m.logError("validation", err)
		return nil
	}
	if empty {
		m.form.err = ""
		m.databaseForSave = true
		m.dbRequest++
		request := m.dbRequest
		ctx, cancel := context.WithCancel(m.ctx)
		m.dbCancel = cancel
		m.logInfo("databases", "discovering profile=%s host=%s port=%d", draft.profile.Name, draft.profile.Connection.Host, draft.profile.Connection.Port)
		spin := m.beginBusy("Listing databases… (esc cancels)")
		return tea.Batch(spin, m.databasesCmd(ctx, draft.profile, request))
	}
	return m.submitForm(draft)
}

func (m *Model) handleDatabases(msg databasesMsg) (tea.Model, tea.Cmd) {
	if msg.request != 0 && msg.request != m.dbRequest {
		return m, nil
	}
	if m.dbCancel != nil {
		m.dbCancel = nil
	}
	m.endBusy()
	if m.form == nil {
		m.screen = screenMain
		return m, nil
	}
	m.screen = screenForm
	if msg.err != nil {
		m.logError("database discovery", msg.err)
		m.form.err = "Could not list databases: " + shortError(msg.err) + " (press ! after closing the form for details)"
		m.databaseForSave = false
		return m, nil
	}
	if len(msg.names) == 0 {
		m.form.err = "No connectable databases were returned by the server."
		m.databaseForSave = false
		return m, nil
	}
	if len(msg.names) == 1 {
		m.form.setValue("database", msg.names[0])
		if m.databaseForSave {
			m.databaseForSave = false
			return m, m.saveForm()
		}
		return m, nil
	}
	m.logInfo("databases", "discovered %d databases via %s", len(msg.names), msg.maintenance)
	m.database = newDatabaseModel(msg.names, msg.maintenance, msg.local)
	m.screen = screenDatabase
	return m, nil
}

func (m *Model) handleErrorKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.errorModal == nil {
		m.screen = screenMain
		return m, nil
	}
	switch msg.String() {
	case "esc", "q", "!":
		m.closeError()
	case "up", "k":
		if m.errorModal.offset > 0 {
			m.errorModal.offset--
		}
	case "down", "j":
		m.errorModal.offset++
	case "pgup":
		m.errorModal.offset = max(0, m.errorModal.offset-10)
	case "pgdown":
		m.errorModal.offset += 10
	}
	return m, nil
}

func (m *Model) handleDatabaseKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.database == nil {
		m.screen = screenForm
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.screen = screenForm
		m.database = nil
		m.databaseForSave = false
		m.setToast("Database selection cancelled.", false)
		return m, nil
	case "up", "k", "ctrl+p":
		if m.database.selected > 0 {
			m.database.selected--
		}
		return m, nil
	case "down", "j", "ctrl+n":
		if m.database.selected < len(m.database.filtered)-1 {
			m.database.selected++
		}
		return m, nil
	case "enter":
		if len(m.database.filtered) == 0 {
			return m, nil
		}
		name := m.database.filtered[m.database.selected]
		m.form.setValue("database", name)
		m.form.focusKey("database")
		m.screen = screenForm
		m.database = nil
		m.logInfo("databases", "selected database=%s", name)
		m.setToast("Selected database "+name+".", false)
		if m.databaseForSave {
			m.databaseForSave = false
			return m, m.saveForm()
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.database.filter, cmd = m.database.filter.Update(msg)
	m.database.applyFilter()
	return m, cmd
}

func (m *Model) submitForm(p profileDraft) tea.Cmd {
	m.pendingSave = &pendingSave{profile: p.profile, base: p.base, editing: p.editing}
	start := func() tea.Cmd {
		if p.testBeforeSave {
			return tea.Batch(m.beginBusy("Testing unsaved connection…"), m.testCmd(p.profile))
		}
		return m.savePending()
	}
	if store.HasInlineSecret(p.profile) {
		m.screen = screenConfirm
		m.confirm = &confirmModel{
			title:       "Store inline secret",
			body:        "This connection contains an inline plaintext password. It is written to the connection file at 0600, and is only encrypted at rest when store encryption is enabled. Continue?",
			yes:         "Store",
			no:          "Back",
			destructive: true,
			onYes: func() tea.Cmd {
				m.screen = screenForm
				return start()
			},
			onNo: func() tea.Cmd {
				m.screen = screenForm
				return nil
			},
		}
		return nil
	}
	return start()
}

func (m *Model) savePending() tea.Cmd {
	if m.pendingSave == nil {
		return nil
	}
	ps := *m.pendingSave
	if ps.editing && ps.base != nil {
		fp, err := store.Fingerprint(ps.base)
		if err != nil {
			m.form.err = err.Error()
			return nil
		}
		u := store.Update{
			ExpectedRevision: m.snap.Revision,
			Profile:          ps.base.Name,
			BaseFingerprint:  fp,
			Base:             ps.base,
			Draft:            &ps.profile,
			Mutate: func(c *config.Config) error {
				for i := range c.Profiles {
					if c.Profiles[i].Name == ps.base.Name {
						c.Profiles[i] = ps.profile
						return nil
					}
				}
				return fmt.Errorf("unknown profile %q", ps.base.Name)
			},
		}
		return tea.Batch(m.beginBusy("Saving connection…"), m.saveCmd(u, ps.profile.Name, ps.base, &ps.profile))
	}
	u := store.Update{
		ExpectedRevision: m.snap.Revision,
		Profile:          ps.profile.Name,
		Draft:            &ps.profile,
		Mutate: func(c *config.Config) error {
			if _, exists := c.ProfileByName(ps.profile.Name); exists {
				return fmt.Errorf("connection %q already exists", ps.profile.Name)
			}
			c.Profiles = append(c.Profiles, ps.profile)
			return nil
		},
	}
	return tea.Batch(m.beginBusy("Saving connection…"), m.saveCmd(u, ps.profile.Name, ps.base, &ps.profile))
}

func (m *Model) handleLoaded(msg loadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if msg.err.Error() != m.lastStoreErr {
			m.lastStoreErr = msg.err.Error()
			m.logError("store", msg.err)
		}
		m.storeErr = msg.err
		m.storeState = storeState(msg.err)
		m.snap = nil
		m.profiles = nil
		m.encrypted = false
	} else if msg.snap != nil {
		m.lastStoreErr = ""
		m.storeErr = nil
		m.snap = msg.snap
		m.storeState = msg.snap.State
		m.encrypted = msg.snap.Encrypted
		id, name := "", ""
		if p := m.selectedProfile(); p != nil {
			id, name = p.ID, p.Name
		}
		m.profiles = msg.snap.Config.Profiles
		if id != "" || name != "" {
			m.selectProfile(id, name)
		}
		if m.selected >= len(m.visibleProfiles()) {
			m.selected = max(0, len(m.visibleProfiles())-1)
		}
	}
	if msg.status != nil {
		m.status = msg.status
		m.daemonOK = true
		m.daemonErr = nil
		if m.storeErr == nil && m.storeState == "" && msg.snap != nil {
			m.storeState = msg.snap.State
		}
	} else if msg.statusErr != nil {
		if msg.statusErr.Error() != m.lastStatusErr {
			m.lastStatusErr = msg.statusErr.Error()
			m.logError("daemon status", msg.statusErr)
		}
		m.daemonOK = false
		m.status = nil
		m.daemonErr = msg.statusErr
	} else {
		m.lastStatusErr = ""
	}
	var cmds []tea.Cmd
	if msg.snap != nil && msg.err == nil {
		if !m.loadedOnce {
			m.loadedOnce = true
			m.lastSeen = msg.snap.Revision
			if m.backend != nil {
				cmds = append(cmds, m.previewCmd(false))
			}
		} else if msg.snap.Revision != m.lastSeen {
			m.lastSeen = msg.snap.Revision
			if m.backend != nil && m.screen == screenMain {
				cmds = append(cmds, m.previewCmd(false))
			} else {
				m.pending = true
			}
		}
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) handlePreview(msg previewMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if msg.open {
			m.endBusy()
			m.logError("refresh preview", msg.err)
		}
		return m, nil
	}
	p := msg.preview
	if p == nil {
		if msg.open {
			m.endBusy()
		}
		return m, nil
	}
	if msg.open {
		m.endBusy()
		m.logInfo("refresh", "preview generation=%d revision=%s", p.Generation, p.StoreRevision)
		if !hasDiff(p) {
			m.pending = false
		}
		m.refresh = newRefreshModel(p)
		m.screen = screenRefresh
		return m, nil
	}
	m.pending = hasDiff(p)
	return m, nil
}

func (m *Model) handleApplied(msg appliedMsg) (tea.Model, tea.Cmd) {
	m.endBusy()
	if msg.err != nil {
		m.pending = true
		m.logError("apply", msg.err)
		if m.screen == screenRefresh && m.refresh != nil {
			m.refresh.err = msg.err.Error()
			return m, nil
		}
		m.setToast("Apply failed: "+msg.err.Error(), true)
		return m, m.loadCmd()
	}
	m.pending = false
	m.screen = screenMain
	m.refresh = nil
	if msg.applied != nil {
		m.lastSeen = msg.applied.StoreRevision
		m.logInfo("apply", "applied generation=%d revision=%s", msg.applied.Generation, msg.applied.StoreRevision)
		m.setToast(fmt.Sprintf("Applied configuration generation %d.", msg.applied.Generation), false)
		if m.status != nil {
			m.status.Generation = msg.applied.Generation
			m.status.StoreRevision = msg.applied.StoreRevision
		}
		return m, nil
	}
	return m, m.loadCmd()
}

func (m *Model) handleSaved(msg savedMsg) (tea.Model, tea.Cmd) {
	m.endBusy()
	if msg.err != nil {
		if msg.conflict != nil {
			base := msg.base
			draft := config.Profile{}
			if msg.draft != nil {
				draft = *msg.draft
			} else if m.pendingSave != nil {
				draft = m.pendingSave.profile
				if base == nil {
					base = m.pendingSave.base
				}
			}
			if msg.draft != nil || draft.Name != "" {
				m.pendingSave = nil
				m.form = nil
				m.screen = screenConflict
				m.conflict = &conflictModel{
					conflict: msg.conflict,
					base:     base,
					draft:    draft,
				}
				return m, nil
			}
		}
		if m.form != nil {
			m.form.err = msg.err.Error()
		}
		m.logError("save", msg.err)
		return m, nil
	}
	m.pendingSave = nil
	m.form = nil
	m.screen = screenMain
	m.pending = true
	var savedID string
	if msg.snap != nil {
		m.snap = msg.snap
		m.profiles = msg.snap.Config.Profiles
		m.storeState = msg.snap.State
		m.encrypted = msg.snap.Encrypted
		m.lastSeen = msg.snap.Revision
		if p, ok := msg.snap.Config.ProfileByName(msg.name); ok {
			savedID = p.ID
			m.selectProfile(p.ID, p.Name)
		} else if msg.name != "" {
			m.selectByName(msg.name)
		}
	} else if msg.name != "" {
		m.selectByName(msg.name)
	}
	rev := ""
	if msg.snap != nil {
		rev = msg.snap.Revision
	}
	m.logInfo("save", "saved profile=%s id=%s revision=%s", msg.name, savedID, rev)
	if msg.snap == nil || m.backend == nil {
		m.setToast(fmt.Sprintf("Saved %s, but the daemon is unavailable; changes are not applied.", msg.name), true)
		return m, nil
	}
	m.setToast(fmt.Sprintf("Saved %s. Applying…", msg.name), false)
	spin := m.beginBusy("Applying configuration…")
	return m, tea.Batch(spin, m.applyRevisionCmd(msg.snap.Revision, msg.snap.ContentHash))
}

func (m *Model) handleTested(msg testedMsg) (tea.Model, tea.Cmd) {
	m.endBusy()
	if m.pendingSave != nil {
		if msg.res != nil && msg.res.OK {
			return m, m.savePending()
		}
		body := "The connection test failed."
		if msg.err != nil {
			m.recordError("test", msg.err)
			body = msg.err.Error()
		} else if msg.res != nil && msg.res.Error != "" {
			m.recordError("test", fmt.Errorf("profile %s: %s", msg.res.Name, msg.res.Error))
			body = msg.res.Error
		}
		m.screen = screenConfirm
		m.confirm = &confirmModel{
			title:       "Test failed",
			body:        body + "\n\nSave anyway?",
			yes:         "Save",
			no:          "Back",
			destructive: false,
			onYes: func() tea.Cmd {
				m.screen = screenForm
				return m.savePending()
			},
			onNo: func() tea.Cmd {
				m.screen = screenForm
				return nil
			},
		}
		return m, nil
	}
	if msg.err != nil {
		m.recordError("test", msg.err)
		m.openError("Connection test", msg.err.Error())
		return m, nil
	}
	if msg.res != nil && !msg.res.OK {
		text := msg.res.Error
		if text == "" {
			text = "connection test failed"
		}
		m.recordError("test", fmt.Errorf("profile %s: %s", msg.res.Name, text))
		m.openError("Connection test", text)
		return m, nil
	}
	m.screen = screenTest
	m.testModal = &testModel{res: msg.res, local: msg.local, err: msg.err}
	return m, nil
}

func (m *Model) handleEncryption(msg encryptionMsg) (tea.Model, tea.Cmd) {
	m.endBusy()
	if msg.err != nil {
		m.screen = screenMain
		m.encryption = nil
		m.logError("encryption", msg.err)
		return m, nil
	}
	m.screen = screenMain
	m.encryption = nil
	if msg.snap != nil {
		m.snap = msg.snap
		m.encrypted = msg.snap.Encrypted
		m.storeState = msg.snap.State
		m.lastSeen = msg.snap.Revision
	}
	if msg.enable {
		m.logInfo("encryption", "store encryption enabled")
		m.setToast("Store encrypted with an OS-keychain key.", false)
	} else {
		m.logInfo("encryption", "store encryption disabled")
		m.setToast("Store decrypted to 0600 plaintext.", false)
	}
	return m, nil
}

func (m *Model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.confirm == nil {
		m.screen = screenMain
		return m, nil
	}
	switch msg.String() {
	case "y", "enter":
		cmd := m.confirm.onYes
		m.screen = screenMain
		m.confirm = nil
		if cmd != nil {
			return m, cmd()
		}
		return m, nil
	case "n", "esc":
		cmd := m.confirm.onNo
		m.screen = screenMain
		m.confirm = nil
		if cmd != nil {
			return m, cmd()
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) handleEncryptionKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.screen = screenMain
		m.encryption = nil
	case "e":
		m.screen = screenMain
		m.encryption = nil
		return m, tea.Batch(m.beginBusy("Encrypting store…"), m.encryptCmd(true))
	case "d":
		if !m.encrypted {
			m.setToast("Store is already plaintext.", false)
			return m, nil
		}
		m.screen = screenConfirm
		m.confirm = &confirmModel{
			title:       "Disable encryption",
			body:        "This writes the connection store as plaintext JSON at 0600. Continue?",
			yes:         "Disable",
			no:          "Cancel",
			destructive: true,
			onYes: func() tea.Cmd {
				return tea.Batch(m.beginBusy("Decrypting store…"), m.encryptCmd(false))
			},
		}
	case "t":
		m.screen = screenMain
		m.encryption = nil
		return m, tea.Batch(m.beginBusy("Rotating daemon tokens…"), m.tokensCmd())
	}
	return m, nil
}

func (m *Model) handleRefreshKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.refresh == nil {
		m.screen = screenMain
		return m, nil
	}
	if m.refresh.preview == nil || !hasDiff(m.refresh.preview) {
		if msg.String() == "esc" || msg.String() == "enter" {
			m.screen = screenMain
			m.refresh = nil
		}
		return m, nil
	}
	if m.refresh.requireTyped {
		switch msg.String() {
		case "esc":
			m.screen = screenMain
			m.refresh = nil
			return m, nil
		case "enter":
			if strings.TrimSpace(m.refresh.typed.Value()) != "apply" {
				m.refresh.err = "Type apply exactly to confirm this security-relevant change."
				return m, nil
			}
			spin := m.beginBusy("Applying configuration…")
			m.screen = screenMain
			p := m.refresh.preview
			m.refresh = nil
			return m, tea.Batch(spin, m.applyCmd(p))
		}
		var cmd tea.Cmd
		m.refresh.typed, cmd = m.refresh.typed.Update(msg)
		return m, cmd
	}
	switch msg.String() {
	case "esc":
		m.screen = screenMain
		m.refresh = nil
	case "enter", "y":
		spin := m.beginBusy("Applying configuration…")
		m.screen = screenMain
		p := m.refresh.preview
		m.refresh = nil
		return m, tea.Batch(spin, m.applyCmd(p))
	}
	return m, nil
}

func (m *Model) handleConflictKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.conflict == nil {
		m.screen = screenMain
		return m, nil
	}
	switch msg.String() {
	case "k":
		if m.conflict.base == nil {
			m.setToast("Use copy or cancel for a new connection conflict.", true)
			return m, nil
		}
		m.screen = screenMain
		return m, m.saveConflictMine(m.conflict)
	case "t", "esc":
		m.screen = screenMain
		m.conflict = nil
		m.setToast("Kept the current store; no changes written.", false)
		return m, nil
	case "c":
		m.screen = screenCopy
		m.copyModal = newCopyModel(m.conflict)
		return m, nil
	case "m":
		if m.conflict.base == nil {
			m.setToast("Merge is available for edits, not for a new connection.", true)
			return m, nil
		}
		return m, m.beginMerge(m.conflict)
	}
	return m, nil
}

func (m *Model) handleMergeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.merge == nil {
		m.screen = screenConflict
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.screen = screenConflict
		m.merge = nil
		return m, nil
	case "m", "t":
		path := m.merge.unresolved[m.merge.index]
		m.merge.choices[path] = msg.String() == "m"
		m.merge.index++
		if m.merge.index >= len(m.merge.unresolved) {
			return m, m.finishMerge()
		}
	}
	return m, nil
}

func (m *Model) handleCopyKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.copyModal == nil {
		m.screen = screenConflict
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.screen = screenConflict
		m.copyModal = nil
		return m, nil
	case "enter":
		name := strings.TrimSpace(m.copyModal.input.Value())
		if name == "" {
			m.copyModal.err = "A copy name is required."
			return m, nil
		}
		m.copyModal.err = ""
		return m, m.saveCopy(m.copyModal.conflict, name)
	}
	var cmd tea.Cmd
	m.copyModal.input, cmd = m.copyModal.input.Update(msg)
	return m, cmd
}

func (m *Model) moveSelection(delta int) {
	n := len(m.visibleProfiles())
	if n == 0 {
		m.selected = 0
		return
	}
	m.selected += delta
	if m.selected < 0 {
		m.selected = 0
	}
	if m.selected >= n {
		m.selected = n - 1
	}
}

func (m *Model) listPageSize() int {
	h := m.height - 8
	if h < 1 {
		return 1
	}
	return max(1, h/2)
}

func (m *Model) handleMouseClick(mouse tea.Mouse) {
	if m.screen == screenError {
		if mouse.Button == tea.MouseLeft && m.errorClose.contains(mouse.X, mouse.Y) {
			m.closeError()
		}
		return
	}
	if m.screen != screenMain || mouse.Button != tea.MouseLeft {
		return
	}
	l := m.layout
	if mouse.X >= l.listX && mouse.X < l.listX+l.listW && mouse.Y >= l.listContentY && mouse.Y < l.listY+l.listH-1 {
		row := (mouse.Y - l.listContentY) / 2
		idx := m.listOffset + row
		if idx >= 0 && idx < len(m.visibleProfiles()) {
			m.selected = idx
			m.focus = focusList
			if m.compact {
				m.detailOpen = false
			}
		}
	}
}

func (m *Model) handleMouseWheel(mouse tea.Mouse) {
	if m.screen == screenError {
		if m.errorModal != nil {
			switch mouse.Button {
			case tea.MouseWheelUp:
				if m.errorModal.offset > 0 {
					m.errorModal.offset--
				}
			case tea.MouseWheelDown:
				m.errorModal.offset++
			}
		}
		return
	}
	if m.screen != screenMain {
		return
	}
	switch mouse.Button {
	case tea.MouseWheelUp:
		m.moveSelection(-1)
	case tea.MouseWheelDown:
		m.moveSelection(1)
	}
}

func hasDiff(p *control.ReloadPreview) bool {
	if p == nil {
		return false
	}
	return len(p.Diff.Added)+len(p.Diff.Removed)+len(p.Diff.Changed) > 0
}

func storeState(err error) string {
	if errors.Is(err, store.ErrLocked) {
		return "locked"
	}
	if errors.Is(err, store.ErrCorrupt) {
		return "corrupt"
	}
	return "unavailable"
}

func shortID(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}
