package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/ghrushneshr25/querion/internal/config"
)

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
