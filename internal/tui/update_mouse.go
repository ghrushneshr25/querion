package tui

import (
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
)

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
