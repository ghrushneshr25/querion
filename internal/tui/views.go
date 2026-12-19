package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/config"
	"github.com/ghrushneshr25/querion/internal/store"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = bgColor()
	v.ForegroundColor = fgColor()
	v.WindowTitle = "querion"
	if !m.ready || m.width <= 0 || m.height <= 0 {
		v.SetContent("querion")
		return v
	}
	v.SetContent(m.render())
	return v
}

func (m *Model) render() string {
	headerH := 2
	if m.height < 18 {
		headerH = 1
	}
	footerH := 2
	if m.height < 14 {
		footerH = 1
	}
	bodyH := max(3, m.height-headerH-footerH)
	m.bodyY = headerH
	header := m.renderHeader(headerH)
	footer := m.renderFooter(footerH)
	body := ""
	if m.screen == screenMain {
		body = m.renderMainBody(bodyH)
	} else {
		body = m.renderModalBody(bodyH)
	}
	content := strings.Join([]string{header, body, footer}, "\n")
	return fit(content, m.width, m.height)
}

func (m *Model) renderHeader(height int) string {
	left := styleTitle.Render("querion") + styleMuted.Render("  v"+m.version)
	if m.version == "" {
		left = styleTitle.Render("querion")
	}
	right := m.headerStatus()
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		gap = 1
	}
	row := " " + left + strings.Repeat(" ", gap) + right + " "
	if lipgloss.Width(row) > m.width {
		row = truncate(row, m.width)
	}
	style := lipgloss.NewStyle().
		Background(lipgloss.Color(colPanel)).
		Foreground(lipgloss.Color(colText)).
		Width(m.width).
		MaxWidth(m.width).
		MaxHeight(1)
	out := style.Render(row)
	if height > 1 {
		divider := lipgloss.NewStyle().
			Background(lipgloss.Color(colPanel)).
			Foreground(lipgloss.Color(colBorder)).
			Width(m.width).
			MaxWidth(m.width).
			MaxHeight(1).
			Render(strings.Repeat("─", m.width))
		out += "\n" + divider
	}
	return fit(out, m.width, height)
}

func (m *Model) headerStatus() string {
	parts := []string{}
	dot := "●"
	daemon := "offline"
	daemonStyle := styleError
	if m.backend != nil {
		if m.status != nil {
			daemon = "online"
			daemonStyle = styleSuccess
		} else {
			daemon = "connecting"
			daemonStyle = styleWarning
		}
	}
	parts = append(parts, daemonStyle.Render(dot)+" "+styleMuted.Render("daemon ")+styleText.Render(daemon))
	if m.status != nil {
		parts = append(parts, styleMuted.Render("gen ")+styleText.Render(fmt.Sprint(m.status.Generation)))
	}
	state := m.storeState
	if state == "" {
		state = "unknown"
	}
	stateStyle := styleMuted
	switch state {
	case "ready":
		stateStyle = styleSuccess
	case "empty":
		stateStyle = styleMuted
	case "locked", "corrupt", "unavailable":
		stateStyle = styleError
	}
	parts = append(parts, styleMuted.Render("store ")+stateStyle.Render(state))
	enc := "off"
	encStyle := styleMuted
	if m.encrypted {
		enc = "aes-256-gcm"
		encStyle = styleAccent
	}
	parts = append(parts, styleMuted.Render("enc ")+encStyle.Render(enc))
	if m.pending {
		parts = append(parts, styleWarning.Render("● unapplied changes"))
	}
	if m.busy {
		frame := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		parts = append(parts, styleAccent.Render(frame+" "+m.busyLabel))
	}
	join := styleMuted.Render("  ·  ")
	return strings.Join(parts, join)
}

func (m *Model) renderFooter(height int) string {
	style := lipgloss.NewStyle().
		Background(lipgloss.Color(colPanel)).
		Foreground(lipgloss.Color(colText)).
		Width(m.width).
		MaxWidth(m.width).
		MaxHeight(1)
	hints := styleMuted.Render(m.footerHints())
	status := m.footerStatus()
	if height == 1 {
		row := " " + truncate(hints+"  "+status, m.width-2) + " "
		return fit(style.Render(row), m.width, 1)
	}
	row1 := " " + truncate(hints, m.width-2) + " "
	row2 := " " + truncate(status, m.width-2) + " "
	out := style.Render(row1) + "\n" + style.Render(row2)
	return fit(out, m.width, 2)
}

func (m *Model) footerHints() string {
	switch m.screen {
	case screenForm:
		if m.busy && m.dbCancel != nil {
			return "esc cancel database discovery"
		}
		return "↑↓ move  ←→ change  enter next  ctrl+s save  esc cancel"
	case screenRefresh:
		if m.refresh != nil && m.refresh.requireTyped {
			return "type apply  enter confirm  esc cancel"
		}
		return "enter apply  esc cancel"
	case screenConfirm:
		return "y / enter confirm  n / esc cancel"
	case screenEncryption:
		return "e enable  d disable  t rotate tokens  esc close"
	case screenHelp:
		return "esc close"
	case screenConflict:
		if m.conflict != nil && m.conflict.base == nil {
			return "c copy  esc cancel"
		}
		return "m merge  k keep mine  t take theirs  c copy  esc cancel"
	case screenMerge:
		return "m mine  t theirs  esc cancel"
	case screenCopy:
		return "enter save copy  esc cancel"
	case screenTest:
		return "enter / esc close"
	case screenDatabase:
		return "↑↓ move  type to filter  enter select  esc cancel"
	case screenError:
		return "↑↓ scroll  esc close"
	default:
		if m.filtering {
			return "type to filter  enter apply  esc clear  ctrl+u clear"
		}
		hints := "↑↓ move  enter pane  a add  e edit  d delete  t test  r refresh  x encryption  / filter  ? help  q quit"
		if m.compact {
			hints = "↑↓ move  enter open  tab pane  a add  e edit  r refresh  / filter  ? help  q quit"
		}
		if m.lastError != "" {
			hints += "  ! details"
		}
		return hints
	}
}

func (m *Model) footerStatus() string {
	if m.busy {
		frame := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		return styleAccent.Render(frame + " " + m.busyLabel)
	}
	if m.toast != "" {
		if m.toastIsError {
			return styleError.Render("✖ " + m.toast)
		}
		return styleSuccess.Render("✔ " + m.toast)
	}
	if m.pending {
		return styleWarning.Render("Store changed — press r to preview and apply.")
	}
	if m.storeErr != nil {
		return styleError.Render("Store unavailable: " + shortError(m.storeErr))
	}
	if m.daemonErr != nil {
		return styleWarning.Render("Daemon unavailable: " + shortError(m.daemonErr))
	}
	if m.filter != "" {
		return styleMuted.Render("filter: " + m.filter)
	}
	return styleMuted.Render("Ready.")
}

func (m *Model) renderMainBody(height int) string {
	if m.storeErr != nil {
		return m.recoveryView(height)
	}
	if len(m.profiles) == 0 {
		return m.emptyView(height)
	}
	if m.compact {
		if m.detailOpen {
			m.layout = layout{}
			return m.renderDetail(0, 0, m.width, height)
		}
		m.layout = layout{listX: 0, listY: headerHeight(m.height), listW: m.width, listH: height, listContentY: headerHeight(m.height) + 3}
		return m.renderSidebar(0, 0, m.width, height)
	}
	sidebarW := max(28, min(44, m.width/3))
	detailW := m.width - sidebarW - 1
	if detailW < 34 {
		sidebarW = m.width
		detailW = 0
	}
	list := m.renderSidebar(0, 0, sidebarW, height)
	if detailW == 0 {
		m.layout = layout{listX: 0, listY: headerHeight(m.height), listW: sidebarW, listH: height, listContentY: headerHeight(m.height) + 3}
		return list
	}
	detail := m.renderDetail(sidebarW+1, 0, detailW, height)
	m.layout = layout{
		listX: 0, listY: headerHeight(m.height), listW: sidebarW, listH: height,
		listContentY: headerHeight(m.height) + 3,
		detailX:      sidebarW + 1, detailY: headerHeight(m.height), detailW: detailW, detailH: height,
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, list, " ", detail)
}

func headerHeight(total int) int {
	if total < 18 {
		return 1
	}
	return 2
}

func (m *Model) renderSidebar(x, y, width, height int) string {
	innerW := width - 4
	innerH := height - 2
	active := m.focus == focusList && !m.compact || m.compact && !m.detailOpen
	title := styleTitle.Render("Connections") + " " + styleMuted.Render(fmt.Sprintf("%d", len(m.visibleProfiles())))
	if m.filter != "" {
		title += " " + styleMuted.Render("/"+truncate(m.filter, max(4, innerW-24)))
	}
	lines := []string{title, styleMuted.Render(strings.Repeat("─", max(1, innerW)))}
	visible := m.visibleProfiles()
	rows := max(1, (innerH-2)/2)
	if m.selected < m.listOffset {
		m.listOffset = m.selected
	}
	if m.selected >= m.listOffset+rows {
		m.listOffset = m.selected - rows + 1
	}
	if m.listOffset < 0 {
		m.listOffset = 0
	}
	if len(visible) == 0 {
		lines = append(lines, styleMuted.Render("No matches."))
	} else {
		end := min(len(visible), m.listOffset+rows)
		for i := m.listOffset; i < end; i++ {
			p := visible[i]
			name := p.Name
			if p.AllowWrites {
				name += "  " + styleWarning.Render("RW")
			}
			meta := p.EngineName() + " · " + p.Connection.Database
			if i == m.selected {
				lines = append(lines, styleSelected.Width(innerW).Render("▸ "+name))
				lines = append(lines, styleSelected.Width(innerW).Render("  "+meta))
			} else {
				lines = append(lines, styleText.Render("  "+truncate(name, innerW-2)))
				lines = append(lines, styleMuted.Render("  "+truncate(meta, innerW-2)))
			}
		}
	}
	content := fit(strings.Join(lines, "\n"), innerW, innerH)
	return panelStyle(width, height, active).Render(content)
}

func (m *Model) renderDetail(x, y, width, height int) string {
	p := m.selectedProfile()
	innerW := width - 4
	innerH := height - 2
	active := m.focus == focusDetail && !m.compact || m.compact && m.detailOpen
	if p == nil {
		body := center(innerW, innerH, styleMuted.Render("Select a connection to inspect it."))
		return panelStyle(width, height, active).Render(body)
	}
	title := styleTitle.Render(p.Name)
	engine := badge(p.EngineName(), colCyan, colPanelAlt)
	writes := badge("read-only", colGreen, colPanelAlt)
	if p.AllowWrites {
		writes = badge("writes", colYellow, colPanelAlt)
	}
	lines := []string{
		title + "  " + engine + "  " + writes,
		styleMuted.Render(strings.Repeat("─", max(1, innerW))),
	}
	if p.ID != "" {
		lines = append(lines, detailLine("ID", p.ID))
	}
	lines = append(lines, detailLine("Host", fmt.Sprintf("%s:%d", valueOr(p.Connection.Host, "127.0.0.1"), p.Connection.Port)))
	lines = append(lines, detailLine("Database", p.Connection.Database))
	lines = append(lines, detailLine("User", userLabel(*p)))
	lines = append(lines, detailLine("SSL mode", valueOr(p.Connection.SSLMode, "verify-full")))
	if !config.VerifiesTLS(valueOr(p.Connection.SSLMode, "verify-full")) {
		lines = append(lines, styleWarning.Render("⚠ certificate validation is off"))
	}
	lines = append(lines, detailLine("CA source", caSourceLabel(p.Connection.SSLRootCert)))
	if p.Connection.SSLCert != "" {
		lines = append(lines, detailLine("Client cert", p.Connection.SSLCert))
	}
	lines = append(lines, detailLine("Authentication", credentialLabel(*p)))
	lines = append(lines, detailLine("Writes", boolLabel(p.AllowWrites, "allowed", "read-only")))
	lines = append(lines, detailLine("Max rows", fmt.Sprint(p.MaxRows)))
	if p.AWS != nil && p.AWS.SSMTunnel != nil {
		t := p.AWS.SSMTunnel
		lines = append(lines, "", styleMuted.Bold(true).Render("SSM TUNNEL"))
		lines = append(lines, detailLine("AWS profile", valueOr(p.AWS.Profile, "—")))
		lines = append(lines, detailLine("Region", valueOr(p.AWS.Region, "—")))
		lines = append(lines, detailLine("Target", valueOr(t.Target, "—")))
		lines = append(lines, detailLine("Remote host", valueOr(ssmScalar(t.Parameters, "host"), "—")))
		lines = append(lines, detailLine("Remote port", valueOr(ssmScalar(t.Parameters, "portNumber"), "—")))
		lines = append(lines, detailLine("Local port", valueOr(ssmScalar(t.Parameters, "localPortNumber"), "ephemeral")))
		if p.Connection.AllowInsecureTunnelTLS {
			lines = append(lines, styleWarning.Render("⚠ insecure tunnel TLS is enabled"))
		}
	}
	if len(p.Credentials.Password) > 0 && !strings.Contains(p.Credentials.Password, "${") {
		lines = append(lines, "", styleWarning.Render("⚠ inline plaintext secret is stored for this profile"))
	}
	if m.pending {
		lines = append(lines, "", styleWarning.Render("● Store changed — press r to preview and apply."))
	}
	if m.daemonErr != nil {
		lines = append(lines, "", styleWarning.Render("● Daemon unavailable — start querion from a shell with the connection environment."))
	}
	content := fit(strings.Join(lines, "\n"), innerW, innerH)
	return panelStyle(width, height, active).Render(content)
}

func caSourceLabel(value string) string {
	switch certs.Classify(value) {
	case certs.SourceSystem:
		return caLabelSystem
	case certs.SourceEmbedded:
		return caLabelAWS
	default:
		return certs.Canonical(value)
	}
}

func detailLine(label, value string) string {
	return styleMuted.Render(padRight(label, 13)) + styleText.Render(truncate(value, 64))
}

func (m *Model) emptyView(height int) string {
	innerW := m.width - 4
	innerH := height - 2
	text := styleTitle.Render("No connections yet") + "\n\n" +
		styleMuted.Render("Press a to create your first connection.") + "\n" +
		styleMuted.Render("Press ? for keyboard shortcuts.")
	body := center(innerW, innerH, text)
	return panelStyle(m.width, height, false).Render(body)
}

func (m *Model) recoveryView(height int) string {
	innerW := m.width - 4
	innerH := height - 2
	state := m.storeState
	if state == "" {
		state = "unavailable"
	}
	text := styleError.Bold(true).Render("Store "+state) + "\n\n" +
		styleMuted.Render("Writes are disabled. The daemon never falls back to plaintext.") + "\n" +
		styleMuted.Render("Recovery:") + "\n" +
		styleMuted.Render("  1. Restore the missing local key file or decrypt the store.") + "\n" +
		styleMuted.Render("  2. Restore ~/.querion/connections.db from a backup.") + "\n\n" +
		styleMuted.Render("Press q to quit.")
	body := center(innerW, innerH, text)
	return panelStyle(m.width, height, false).Render(body)
}

func (m *Model) renderModalBody(bodyHeight int) string {
	switch m.screen {
	case screenForm:
		if m.form == nil {
			return ""
		}
		modal := modalStyle(m.form.modalW, m.form.modalH).Render(fit(m.form.view(), m.form.modalW-6, m.form.modalH-4))
		return center(m.width, bodyHeight, modal)
	case screenRefresh:
		return center(m.width, bodyHeight, m.refreshView())
	case screenConfirm:
		return center(m.width, bodyHeight, m.confirmView())
	case screenEncryption:
		return center(m.width, bodyHeight, m.encryptionView())
	case screenHelp:
		return center(m.width, bodyHeight, m.helpView())
	case screenConflict:
		return center(m.width, bodyHeight, m.conflictView())
	case screenMerge:
		return center(m.width, bodyHeight, m.mergeView())
	case screenCopy:
		return center(m.width, bodyHeight, m.copyView())
	case screenTest:
		return center(m.width, bodyHeight, m.testView())
	case screenDatabase:
		return center(m.width, bodyHeight, m.databaseView())
	case screenError:
		v := m.errorView()
		w, h := lipgloss.Width(v), lipgloss.Height(v)
		x, y := (m.width-w)/2, (bodyHeight-h)/2
		m.errorRect = rect{x: x, y: m.bodyY + y, w: w, h: h}
		m.errorClose = rect{x: x + w - 5, y: m.bodyY + y + 2, w: 3, h: 1}
		return center(m.width, bodyHeight, v)
	}
	return ""
}

func (m *Model) refreshView() string {
	if m.refresh == nil || m.refresh.preview == nil {
		return ""
	}
	p := m.refresh.preview
	width := min(92, max(56, m.width-8))
	innerW := width - 6
	var b strings.Builder
	b.WriteString(styleTitle.Render("Refresh preview"))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "%s %s\n", styleMuted.Render("Current generation"), styleText.Render(fmt.Sprint(p.Generation)))
	fmt.Fprintf(&b, "%s %s\n", styleMuted.Render("Store revision"), styleText.Render(shortID(p.StoreRevision)))
	b.WriteString("\n")
	if !hasDiff(p) {
		b.WriteString(styleSuccess.Render("No configuration changes."))
	} else {
		b.WriteString(diffLine("Added", p.Diff.Added, styleSuccess))
		b.WriteString(diffLine("Removed", p.Diff.Removed, styleError))
		b.WriteString(diffLine("Changed", p.Diff.Changed, styleWarning))
		if p.Diff.SecurityRelevant {
			b.WriteString("\n")
			b.WriteString(styleWarning.Bold(true).Render("Security-relevant change"))
			b.WriteString("\n")
			for _, d := range p.Diff.SecurityDetail {
				b.WriteString(styleWarning.Render("  • " + d))
				b.WriteString("\n")
			}
		}
	}
	if m.refresh.requireTyped {
		b.WriteString("\n")
		b.WriteString(styleMuted.Render("Type apply to confirm: "))
		b.WriteString(m.refresh.typed.View())
	} else {
		b.WriteString("\n")
		b.WriteString(styleMuted.Render("Enter apply · Esc cancel"))
	}
	if m.refresh.err != "" {
		b.WriteString("\n\n")
		b.WriteString(styleError.Render(m.refresh.err))
	}
	height := min(max(12, lipgloss.Height(b.String())+4), max(12, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), innerW), innerW, height-4))
}

func diffLine(label string, names []string, style lipgloss.Style) string {
	if len(names) == 0 {
		return ""
	}
	return styleMuted.Render(padRight(label, 10)) + style.Render(strings.Join(names, ", ")) + "\n"
}

func (m *Model) confirmView() string {
	if m.confirm == nil {
		return ""
	}
	width := min(76, max(44, m.width-10))
	body := styleTitle.Render(m.confirm.title) + "\n\n" + styleText.Render(m.confirm.body) + "\n\n"
	if m.confirm.destructive {
		body += styleError.Render("This cannot be undone.") + "\n\n"
	}
	body += styleMuted.Render("[ " + m.confirm.yes + " ]  y/enter      [ " + m.confirm.no + " ]  n/esc")
	height := min(max(10, lipgloss.Height(body)+4), max(10, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(body, width-6), width-6, height-4))
}

func (m *Model) encryptionView() string {
	width := min(72, max(46, m.width-10))
	state := styleMuted.Render("plaintext at 0600")
	if m.encrypted {
		state = styleSuccess.Render("enabled · aes-256-gcm")
	}
	var b strings.Builder
	b.WriteString(styleTitle.Render("Encryption") + "\n\n")
	b.WriteString(styleMuted.Render("Store: ") + state + "\n")
	b.WriteString(styleMuted.Render("The key lives in a local 0600 key file. Disabling writes plaintext SQLite at 0600.") + "\n\n")
	b.WriteString(styleText.Render("e  enable encryption") + "\n")
	b.WriteString(styleText.Render("d  disable encryption") + "\n")
	b.WriteString(styleText.Render("t  rotate daemon tokens") + "\n")
	b.WriteString(styleText.Render("esc  close") + "\n")
	if m.encryption != nil && m.encryption.err != "" {
		b.WriteString("\n" + styleError.Render(m.encryption.err))
	}
	height := min(max(12, lipgloss.Height(b.String())+4), max(12, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), width-6), width-6, height-4))
}

func (m *Model) conflictView() string {
	if m.conflict == nil {
		return ""
	}
	c := m.conflict.conflict
	width := min(94, max(58, m.width-8))
	innerW := width - 6
	var b strings.Builder
	b.WriteString(styleTitle.Render("Save conflict") + "\n\n")
	fmt.Fprintf(&b, "%s %s\n\n", styleMuted.Render("Profile"), styleText.Render(c.Profile))
	b.WriteString(styleMuted.Render("The store changed since this connection was loaded. Nothing was written.") + "\n\n")
	if len(c.Fields) > 0 {
		b.WriteString(styleMuted.Bold(true).Render("FIELD DIFF") + "\n")
		for _, key := range sortedKeys(c.Fields) {
			f := c.Fields[key]
			fmt.Fprintf(&b, "  %s\n", styleText.Render(key))
			fmt.Fprintf(&b, "    %s %v\n", styleMuted.Render("mine  "), f.Mine)
			fmt.Fprintf(&b, "    %s %v\n", styleMuted.Render("theirs"), f.Theirs)
		}
	}
	b.WriteString("\n")
	if m.conflict.base != nil {
		b.WriteString(styleText.Render("m") + styleMuted.Render(" merge non-overlapping fields") + "\n")
		b.WriteString(styleText.Render("k") + styleMuted.Render(" keep mine") + "\n")
		b.WriteString(styleText.Render("t") + styleMuted.Render(" take theirs") + "\n")
	}
	b.WriteString(styleText.Render("c") + styleMuted.Render(" save as copy") + "\n")
	b.WriteString(styleText.Render("esc") + styleMuted.Render(" cancel") + "\n")
	if m.conflict.err != "" {
		b.WriteString("\n" + styleError.Render(m.conflict.err))
	}
	height := min(max(16, lipgloss.Height(b.String())+4), max(16, m.height-6))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), innerW), innerW, height-4))
}

func (m *Model) mergeView() string {
	if m.merge == nil || m.merge.conflict == nil {
		return ""
	}
	width := min(80, max(50, m.width-10))
	innerW := width - 6
	var b strings.Builder
	b.WriteString(styleTitle.Render("Merge conflict") + "\n\n")
	if m.merge.index < len(m.merge.unresolved) {
		path := m.merge.unresolved[m.merge.index]
		fmt.Fprintf(&b, "%s %d/%d\n\n", styleMuted.Render("Resolve field"), m.merge.index+1, len(m.merge.unresolved))
		b.WriteString(styleAccent.Bold(true).Render(path) + "\n\n")
		if f, ok := m.merge.conflict.conflict.Fields[path]; ok {
			fmt.Fprintf(&b, "%s %v\n", styleMuted.Render("mine  "), f.Mine)
			fmt.Fprintf(&b, "%s %v\n", styleMuted.Render("theirs"), f.Theirs)
		}
		b.WriteString("\n")
		b.WriteString(styleText.Render("m") + styleMuted.Render(" use mine") + "    " + styleText.Render("t") + styleMuted.Render(" use theirs") + "    " + styleText.Render("esc") + styleMuted.Render(" cancel"))
	} else {
		b.WriteString(styleMuted.Render("All fields resolved."))
	}
	if m.merge.err != "" {
		b.WriteString("\n\n" + styleError.Render(m.merge.err))
	}
	height := min(max(12, lipgloss.Height(b.String())+4), max(12, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), innerW), innerW, height-4))
}

func (m *Model) copyView() string {
	if m.copyModal == nil {
		return ""
	}
	width := min(70, max(44, m.width-10))
	var b strings.Builder
	b.WriteString(styleTitle.Render("Save as copy") + "\n\n")
	b.WriteString(styleMuted.Render("New connection name") + "\n")
	b.WriteString(m.copyModal.input.View() + "\n\n")
	if m.copyModal.err != "" {
		b.WriteString(styleError.Render(m.copyModal.err) + "\n\n")
	}
	b.WriteString(styleMuted.Render("enter save · esc cancel"))
	height := min(max(11, lipgloss.Height(b.String())+4), max(11, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), width-6), width-6, height-4))
}

func (m *Model) testView() string {
	if m.testModal == nil {
		return ""
	}
	width := min(78, max(46, m.width-10))
	var b strings.Builder
	b.WriteString(styleTitle.Render("Connection test") + "\n\n")
	if m.testModal.res != nil {
		if m.testModal.res.OK {
			b.WriteString(styleSuccess.Bold(true).Render("PASSED") + "\n\n")
			fmt.Fprintf(&b, "%s %dms\n", styleMuted.Render("Latency"), m.testModal.res.LatencyMS)
		} else {
			b.WriteString(styleError.Bold(true).Render("FAILED") + "\n\n")
			if m.testModal.res.ErrorKind != "" {
				fmt.Fprintf(&b, "%s %s\n", styleMuted.Render("Kind"), m.testModal.res.ErrorKind)
			}
			if m.testModal.res.Error != "" {
				b.WriteString(styleError.Render(m.testModal.res.Error) + "\n")
			}
		}
	}
	if m.testModal.local {
		b.WriteString("\n" + styleWarning.Render("Local test (non-authoritative)."))
	}
	if m.testModal.err != nil {
		b.WriteString("\n" + styleError.Render(m.testModal.err.Error()))
	}
	b.WriteString("\n\n" + styleMuted.Render("enter / esc close"))
	height := min(max(11, lipgloss.Height(b.String())+4), max(11, m.height-8))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), width-6), width-6, height-4))
}

func (m *Model) errorView() string {
	if m.errorModal == nil {
		return ""
	}
	width := min(96, max(56, m.width-8))
	innerW := width - 6
	body := m.errorModal.text
	if m.book != nil && m.book.Path() != "" {
		body += "\n\nLog: " + m.book.Path()
	}
	wrapped := wrapModal(body, innerW)
	lines := strings.Split(wrapped, "\n")
	maxH := min(30, max(12, m.height-8))
	height := min(maxH, max(10, len(lines)+7))
	rows := max(1, height-7)
	if m.errorModal.offset > max(0, len(lines)-rows) {
		m.errorModal.offset = max(0, len(lines)-rows)
	}
	endLine := min(len(lines), m.errorModal.offset+rows)
	header := styleError.Bold(true).Render("Error · " + m.errorModal.title)
	cross := styleError.Bold(true).Render("✕")
	gap := max(1, innerW-lipgloss.Width(header)-lipgloss.Width(cross))
	var b strings.Builder
	b.WriteString(header + strings.Repeat(" ", gap) + cross + "\n\n")
	for _, line := range lines[m.errorModal.offset:endLine] {
		b.WriteString(line + "\n")
	}
	if m.errorModal.offset > 0 {
		b.WriteString(styleMuted.Render("↑ more"))
	}
	if endLine < len(lines) {
		b.WriteString(styleMuted.Render("  ↓ more"))
	}
	b.WriteString("\n\n" + styleMuted.Render("esc close · click ✕"))
	return modalStyle(width, height).Render(fit(b.String(), innerW, height-4))
}

func (m *Model) databaseView() string {
	if m.database == nil {
		return ""
	}
	width := min(78, max(50, m.width-10))
	innerW := width - 6
	height := min(28, max(14, m.height-8))
	var b strings.Builder
	b.WriteString(styleTitle.Render("Select database") + "\n\n")
	via := styleMuted.Render("Discovered via ") + styleText.Render(m.database.maintenance) + styleMuted.Render(" maintenance connection")
	if m.database.local {
		via += styleWarning.Render(" · local, non-authoritative")
	}
	b.WriteString(via + "\n\n")
	b.WriteString(styleMuted.Render("Filter: "))
	b.WriteString(m.database.filter.View())
	b.WriteString("\n")
	b.WriteString(styleMuted.Render(strings.Repeat("─", innerW)) + "\n")
	rows := max(1, height-12)
	if m.database.selected < m.database.offset {
		m.database.offset = m.database.selected
	}
	if m.database.selected >= m.database.offset+rows {
		m.database.offset = m.database.selected - rows + 1
	}
	end := min(len(m.database.filtered), m.database.offset+rows)
	if len(m.database.filtered) == 0 {
		b.WriteString(styleMuted.Render("No matching databases.") + "\n")
	}
	for i := m.database.offset; i < end; i++ {
		name := m.database.filtered[i]
		if i == m.database.selected {
			b.WriteString(styleSelected.Width(innerW).Render("▸ "+name) + "\n")
		} else {
			b.WriteString(styleText.Render("  "+name) + "\n")
		}
	}
	b.WriteString("\n" + styleMuted.Render("enter select · esc cancel"))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), innerW), innerW, height-4))
}

func (m *Model) helpView() string {
	width := min(88, max(56, m.width-10))
	innerW := width - 6
	rows := [][2]string{
		{"↑ / k, ↓ / j", "Move selection"},
		{"g / G", "Jump to top / bottom"},
		{"enter", "Open detail (compact mode)"},
		{"tab", "Switch panes"},
		{"/", "Filter connections"},
		{"a", "Add connection"},
		{"e", "Edit selected connection"},
		{"d", "Remove selected connection"},
		{"t", "Test selected connection"},
		{"r", "Preview and apply store changes"},
		{"x", "Encryption and token actions"},
		{"?", "Toggle this help"},
		{"q / ctrl+c", "Quit"},
	}
	var b strings.Builder
	b.WriteString(styleTitle.Render("Keyboard shortcuts") + "\n\n")
	for _, row := range rows {
		b.WriteString(styleCyan.Render(padRight(row[0], 14)) + styleText.Render(row[1]) + "\n")
	}
	b.WriteString("\n" + styleMuted.Render("esc close"))
	height := min(max(18, lipgloss.Height(b.String())+4), max(18, m.height-6))
	return modalStyle(width, height).Render(fit(wrapModal(b.String(), innerW), innerW, height-4))
}

func wrapModal(s string, width int) string {
	if width <= 0 {
		return s
	}
	return ansi.Wordwrap(s, width, "")
}

func userLabel(p config.Profile) string {
	if p.Credentials.Provider == "aws_secrets_manager" {
		return "from secret"
	}
	return valueOr(p.Connection.User, "—")
}

func credentialLabel(p config.Profile) string {
	if p.Credentials.Provider == "aws_iam" {
		return "AWS IAM database authentication"
	}
	if p.Credentials.Provider == "aws_secrets_manager" {
		return "AWS Secrets Manager · " + valueOr(p.Credentials.SecretID, "unset")
	}
	if strings.Contains(p.Credentials.Password, "${") {
		return "env reference · " + p.Credentials.Password
	}
	if p.Credentials.Password != "" {
		return "inline plaintext"
	}
	return "none"
}

func valueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func boolLabel(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}

func sortedKeys(m map[string]store.FieldConflict) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func shortError(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}
