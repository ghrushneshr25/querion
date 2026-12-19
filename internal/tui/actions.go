package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

func (m *Model) openAddForm() tea.Cmd {
	if !m.canWrite() {
		m.setToast("Writes are disabled while the store is locked or corrupt.", true)
		return nil
	}
	m.pendingSave = nil
	m.form = newFormModel(nil, false, m.width, m.height)
	m.screen = screenForm
	return nil
}

func (m *Model) openEditForm(p config.Profile) tea.Cmd {
	if !m.canWrite() {
		m.setToast("Writes are disabled while the store is locked or corrupt.", true)
		return nil
	}
	base := p
	m.pendingSave = nil
	m.form = newFormModel(&base, true, m.width, m.height)
	m.screen = screenForm
	return nil
}

func (m *Model) confirmDelete(p config.Profile) tea.Cmd {
	if !m.canWrite() {
		m.setToast("Writes are disabled while the store is locked or corrupt.", true)
		return nil
	}
	base := p
	m.screen = screenConfirm
	m.confirm = &confirmModel{
		title:       "Remove connection",
		body:        fmt.Sprintf("Remove %q? The running daemon will apply the removal immediately.", p.Name),
		yes:         "Remove",
		no:          "Cancel",
		destructive: true,
		onYes: func() tea.Cmd {
			fp, err := store.Fingerprint(&base)
			if err != nil {
				m.setToast(err.Error(), true)
				return nil
			}
			u := store.Update{
				ExpectedRevision: m.snap.Revision,
				Profile:          base.Name,
				BaseFingerprint:  fp,
				Base:             &base,
				Mutate: func(c *config.Config) error {
					var kept []config.Profile
					for _, x := range c.Profiles {
						if x.Name != base.Name {
							kept = append(kept, x)
						}
					}
					if len(kept) == len(c.Profiles) {
						return fmt.Errorf("unknown profile %q", base.Name)
					}
					c.Profiles = kept
					return nil
				},
			}
			return tea.Batch(m.beginBusy("Removing connection…"), m.saveCmd(u, base.Name, &base, nil))
		},
	}
	return nil
}

func (m *Model) saveConflictMine(c *conflictModel) tea.Cmd {
	spin := m.beginBusy("Keeping your version…")
	return tea.Batch(spin, m.saveResolvedCmd(c, c.draft))
}

func (m *Model) saveResolvedCmd(c *conflictModel, draft config.Profile) tea.Cmd {
	st := m.store
	name := c.conflict.Profile
	return func() tea.Msg {
		fresh, err := st.Load()
		if err != nil {
			return savedMsg{err: err, name: name, base: c.base, draft: &draft}
		}
		current, ok := fresh.Config.ProfileByName(name)
		if !ok {
			return savedMsg{err: fmt.Errorf("profile %q was removed by another writer", name), name: name, base: c.base, draft: &draft}
		}
		fp, err := store.Fingerprint(current)
		if err != nil {
			return savedMsg{err: err, name: name, base: current, draft: &draft}
		}
		base := *current
		u := store.Update{
			ExpectedRevision: fresh.Revision,
			Profile:          name,
			BaseFingerprint:  fp,
			Base:             &base,
			Draft:            &draft,
			Mutate: func(cfg *config.Config) error {
				for i := range cfg.Profiles {
					if cfg.Profiles[i].Name == name {
						cfg.Profiles[i] = draft
						return nil
					}
				}
				return fmt.Errorf("profile %q was removed by another writer", name)
			},
		}
		snap, err := st.Save(u)
		var conflict *store.Conflict
		if err != nil {
			conflict, _ = err.(*store.Conflict)
		}
		return savedMsg{snap: snap, conflict: conflict, err: err, name: draft.Name, base: &base, draft: &draft}
	}
}

type mergeReadyMsg struct {
	current    *config.Profile
	merged     *config.Profile
	unresolved []string
	err        error
}

func (m *Model) beginMerge(c *conflictModel) tea.Cmd {
	spin := m.beginBusy("Preparing merge…")
	st := m.store
	base := c.base
	draft := c.draft
	name := c.conflict.Profile
	return tea.Batch(spin, func() tea.Msg {
		fresh, err := st.Load()
		if err != nil {
			return mergeReadyMsg{err: err}
		}
		current, ok := fresh.Config.ProfileByName(name)
		if !ok {
			return mergeReadyMsg{err: fmt.Errorf("profile %q was removed by another writer", name)}
		}
		merged, unresolved, err := store.MergeProfiles(base, &draft, current, nil)
		if err != nil {
			return mergeReadyMsg{err: err}
		}
		cp := *current
		return mergeReadyMsg{current: &cp, merged: merged, unresolved: unresolved}
	})
}

func (m *Model) finishMerge() tea.Cmd {
	if m.merge == nil || m.merge.conflict == nil {
		m.screen = screenMain
		return nil
	}
	c := m.merge.conflict
	merged, unresolved, err := store.MergeProfiles(c.base, &c.draft, m.merge.current, m.merge.choices)
	if err != nil || len(unresolved) > 0 {
		if m.merge != nil {
			m.merge.err = fmt.Sprintf("Merge is incomplete: %s", strings.Join(unresolved, ", "))
			if err != nil {
				m.merge.err = err.Error()
			}
		}
		return nil
	}
	merged.Name = c.conflict.Profile
	m.screen = screenMain
	m.merge = nil
	spin := m.beginBusy("Saving merged connection…")
	return tea.Batch(spin, m.saveResolvedCmd(c, *merged))
}

func (m *Model) saveCopy(c *conflictModel, newName string) tea.Cmd {
	m.screen = screenMain
	m.copyModal = nil
	spin := m.beginBusy("Saving copy…")
	st := m.store
	draft := c.draft
	draft.Name = newName
	draft.ID = ""
	return tea.Batch(spin, func() tea.Msg {
		fresh, err := st.Load()
		if err != nil {
			return savedMsg{err: err, name: newName, draft: &draft}
		}
		if _, exists := fresh.Config.ProfileByName(newName); exists {
			return savedMsg{err: fmt.Errorf("connection %q already exists", newName), name: newName, draft: &draft}
		}
		u := store.Update{
			ExpectedRevision: fresh.Revision,
			Mutate: func(cfg *config.Config) error {
				cfg.Profiles = append(cfg.Profiles, draft)
				return nil
			},
		}
		snap, err := st.Save(u)
		var conflict *store.Conflict
		if err != nil {
			conflict, _ = err.(*store.Conflict)
		}
		return savedMsg{snap: snap, conflict: conflict, err: err, name: newName, draft: &draft}
	})
}
