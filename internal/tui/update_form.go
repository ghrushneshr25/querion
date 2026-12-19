package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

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
