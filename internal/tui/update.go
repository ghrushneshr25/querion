package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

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
