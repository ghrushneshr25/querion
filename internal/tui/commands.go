package tui

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/db"
	"github.com/ghrushneshr25/querion/internal/store"
)

type loadedMsg struct {
	snap      *store.Snapshot
	status    *control.Status
	err       error
	statusErr error
}

type previewMsg struct {
	preview *control.ReloadPreview
	open    bool
	err     error
}

type appliedMsg struct {
	applied *control.ReloadApply
	err     error
}

type savedMsg struct {
	snap     *store.Snapshot
	conflict *store.Conflict
	err      error
	name     string
	base     *config.Profile
	draft    *config.Profile
}

type testedMsg struct {
	res   *control.TestResult
	local bool
	err   error
}

type databasesMsg struct {
	names       []string
	maintenance string
	local       bool
	err         error
	request     uint64
}

type encryptionMsg struct {
	snap   *store.Snapshot
	enable bool
	err    error
}

type tokensMsg struct {
	generation string
	err        error
}

type tickMsg struct{}
type spinMsg struct{}

func (m *Model) loadCmd() tea.Cmd {
	st := m.store
	be := m.backend
	ctx := m.ctx
	return func() tea.Msg {
		snap, err := st.Load()
		var status *control.Status
		var statusErr error
		if be != nil {
			status, statusErr = be.Status(ctx)
		}
		return loadedMsg{snap: snap, status: status, err: err, statusErr: statusErr}
	}
}

func (m *Model) previewCmd(open bool) tea.Cmd {
	be := m.backend
	ctx := m.ctx
	return func() tea.Msg {
		if be == nil {
			return previewMsg{open: open, err: fmt.Errorf("daemon is unavailable")}
		}
		p, err := be.Preview(ctx)
		return previewMsg{preview: p, open: open, err: err}
	}
}

func (m *Model) applyCmd(p *control.ReloadPreview) tea.Cmd {
	return m.applyRevisionCmd(p.StoreRevision, p.ContentHash)
}

func (m *Model) applyRevisionCmd(revision, contentHash string) tea.Cmd {
	be := m.backend
	ctx := m.ctx
	return func() tea.Msg {
		if be == nil {
			return appliedMsg{err: fmt.Errorf("daemon is unavailable")}
		}
		a, err := be.Apply(ctx, revision, contentHash)
		return appliedMsg{applied: a, err: err}
	}
}

func (m *Model) saveCmd(u store.Update, name string, base *config.Profile, draft *config.Profile) tea.Cmd {
	st := m.store
	return func() tea.Msg {
		snap, err := st.Save(u)
		var c *store.Conflict
		if err != nil {
			c, _ = err.(*store.Conflict)
		}
		return savedMsg{snap: snap, conflict: c, err: err, name: name, base: base, draft: draft}
	}
}

func (m *Model) testCmd(p config.Profile) tea.Cmd {
	be := m.backend
	ctx := m.ctx
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		if be != nil {
			res, err := be.Test(tctx, control.TestRequest{Name: p.Name, Draft: &p})
			if err == nil {
				return testedMsg{res: res}
			}
			// The daemon may have stopped; fall back to a local,
			// clearly non-authoritative test.
			if lerr := db.TestProfile(tctx, p, nil, nil); lerr == nil {
				return testedMsg{
					res:   &control.TestResult{Name: p.Name, Draft: true, OK: true, LatencyMS: 0},
					local: true,
				}
			} else {
				return testedMsg{
					res:   &control.TestResult{Name: p.Name, Draft: true, OK: false, Error: lerr.Error()},
					local: true,
					err:   fmt.Errorf("daemon test failed: %v; local test failed: %v", err, lerr),
				}
			}
		}
		start := time.Now()
		lerr := db.TestProfile(tctx, p, nil, nil)
		res := &control.TestResult{Name: p.Name, Draft: true, OK: lerr == nil, LatencyMS: time.Since(start).Milliseconds()}
		if lerr != nil {
			res.Error = lerr.Error()
			return testedMsg{res: res, local: true, err: lerr}
		}
		return testedMsg{res: res, local: true}
	}
}

func (m *Model) databasesCmd(ctx context.Context, p config.Profile, request uint64) tea.Cmd {
	be := m.backend
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		if be != nil {
			// The daemon owns tunnels and credentials. Do not race it with a
			// second local tunnel when discovery is slow; surface the error.
			res, err := be.ListDatabases(tctx, control.TestRequest{Name: p.Name, Draft: &p})
			if err != nil {
				return databasesMsg{err: err, request: request}
			}
			return databasesMsg{names: res.Databases, maintenance: res.MaintenanceDatabase, request: request}
		}
		res, err := db.ListDatabases(tctx, p, nil, nil)
		if err != nil {
			return databasesMsg{err: err, request: request}
		}
		return databasesMsg{names: res.Databases, maintenance: res.MaintenanceDatabase, local: true, request: request}
	}
}

func (m *Model) encryptCmd(enable bool) tea.Cmd {
	st := m.store
	return func() tea.Msg {
		var snap *store.Snapshot
		var err error
		if enable {
			snap, err = st.EnableEncryption()
		} else {
			snap, err = st.DisableEncryption()
		}
		return encryptionMsg{snap: snap, enable: enable, err: err}
	}
}

func (m *Model) tokensCmd() tea.Cmd {
	be := m.backend
	ctx := m.ctx
	return func() tea.Msg {
		if be == nil {
			return tokensMsg{err: fmt.Errorf("daemon is unavailable")}
		}
		res, err := be.RotateTokens(ctx)
		if err != nil {
			return tokensMsg{err: err}
		}
		return tokensMsg{generation: res.TokenGeneration}
	}
}

func (m *Model) tickCmd() tea.Cmd {
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func spinCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}
