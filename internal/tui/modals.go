package tui

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
)

type refreshModel struct {
	preview      *control.ReloadPreview
	typed        textinput.Model
	requireTyped bool
	err          string
}

func newRefreshModel(p *control.ReloadPreview) *refreshModel {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "type apply"
	ti.CharLimit = 16
	ti.Focus()
	return &refreshModel{preview: p, typed: ti, requireTyped: p != nil && p.Diff.SecurityRelevant}
}

type confirmModel struct {
	title       string
	body        string
	yes         string
	no          string
	destructive bool
	onYes       func() tea.Cmd
	onNo        func() tea.Cmd
}

type encryptionModel struct {
	encrypted bool
	err       string
}

type conflictModel struct {
	conflict *store.Conflict
	base     *config.Profile
	draft    config.Profile
	err      string
}

type mergeModel struct {
	conflict   *conflictModel
	current    *config.Profile
	unresolved []string
	choices    map[string]bool
	index      int
	err        string
}

type copyModel struct {
	conflict *conflictModel
	input    textinput.Model
	err      string
}

func newCopyModel(c *conflictModel) *copyModel {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = c.conflict.Profile + "-copy"
	ti.CharLimit = 80
	ti.Focus()
	return &copyModel{conflict: c, input: ti}
}

type testModel struct {
	res   *control.TestResult
	local bool
	err   error
}

type errorModel struct {
	title  string
	text   string
	offset int
}

type databaseModel struct {
	names       []string
	filtered    []string
	selected    int
	offset      int
	filter      textinput.Model
	maintenance string
	local       bool
}

func newDatabaseModel(names []string, maintenance string, local bool) *databaseModel {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "filter databases"
	ti.CharLimit = 80
	ti.Focus()
	d := &databaseModel{names: names, maintenance: maintenance, local: local, filter: ti}
	d.applyFilter()
	return d
}

func (d *databaseModel) applyFilter() {
	q := normalizeFilter(d.filter.Value())
	if q == "" {
		d.filtered = append([]string(nil), d.names...)
	} else {
		d.filtered = d.filtered[:0]
		for _, name := range d.names {
			if containsFilter(normalizeFilter(name), q) {
				d.filtered = append(d.filtered, name)
			}
		}
	}
	if d.selected >= len(d.filtered) {
		d.selected = max(0, len(d.filtered)-1)
	}
	if d.selected < 0 {
		d.selected = 0
	}
}
