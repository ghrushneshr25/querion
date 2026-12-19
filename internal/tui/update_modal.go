package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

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
		m.setToast("Store encrypted with a local key file.", false)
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
