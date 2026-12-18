package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
)

const snippetAddChoiceID = "__snippet_add__"

type snippetFormField struct {
	key       string
	label     string
	hint      string
	multiline bool
	isAction  bool
	readOnly  bool
}

type snippetFormState struct {
	editingName string // immutable slug when editing an existing snippet
	name        string
	title       string
	description string
	tags        string
	body        string
	focus       int
	errMsg      string
}

func (f *snippetFormState) fields() []snippetFormField {
	return []snippetFormField{
		{key: "name", label: "Slug (/name)", hint: "e.g. review-pr", readOnly: f.editingName != ""},
		{key: "title", label: "Title", hint: "Optional short title"},
		{key: "description", label: "Description", hint: "Optional purpose hint"},
		{key: "tags", label: "Tags", hint: "comma, separated"},
		{key: "body", label: "Body (Ctrl+J newline)", hint: "Prompt text ({{input}} for args)", multiline: true},
		{key: "__save__", label: "Save Snippet", isAction: true},
	}
}

func (f *snippetFormState) clampFocus() []snippetFormField {
	fields := f.fields()
	if f.focus < 0 {
		f.focus = 0
	}
	if f.focus >= len(fields) {
		f.focus = len(fields) - 1
	}
	return fields
}

func (f *snippetFormState) valuePtr(key string) *string {
	switch key {
	case "name":
		if f.editingName != "" {
			return nil
		}
		return &f.name
	case "title":
		return &f.title
	case "description":
		return &f.description
	case "tags":
		return &f.tags
	case "body":
		return &f.body
	default:
		return nil
	}
}

func parseSnippetTagsCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (m *Model) reloadSnippets() {
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		m.snippets = m.cfgStore.LoadSnippets().Snippets
	}
}

func (m *Model) upsertSnippet(in clientconfig.Snippet) (clientconfig.Snippet, error) {
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		saved, file, err := m.cfgStore.UpsertSnippet(in)
		if err != nil {
			return clientconfig.Snippet{}, err
		}
		m.snippets = file.Snippets
		return saved, nil
	}
	norm, err := clientconfig.NormalizeSnippet(in)
	if err != nil {
		return clientconfig.Snippet{}, err
	}
	cur := append([]clientconfig.Snippet(nil), m.snippets...)
	updated := false
	for i := range cur {
		if cur[i].Name == norm.Name {
			cur[i] = norm
			updated = true
			break
		}
	}
	if !updated {
		if len(cur) >= clientconfig.MaxSnippets {
			return clientconfig.Snippet{}, fmt.Errorf("maximum of %d snippets reached", clientconfig.MaxSnippets)
		}
		cur = append(cur, norm)
	}
	file := (clientconfig.SnippetsFile{Version: 1, Snippets: cur}).Normalize()
	m.snippets = file.Snippets
	return norm, nil
}

func (m *Model) removeSnippetByName(name string) (bool, error) {
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		deleted, file, err := m.cfgStore.DeleteSnippet(name)
		if err != nil {
			return false, err
		}
		m.snippets = file.Snippets
		return deleted, nil
	}
	clean, err := clientconfig.NormalizeSnippetName(name)
	if err != nil {
		return false, err
	}
	filtered := make([]clientconfig.Snippet, 0, len(m.snippets))
	deleted := false
	for _, s := range m.snippets {
		if s.Name == clean {
			deleted = true
			continue
		}
		filtered = append(filtered, s)
	}
	if !deleted {
		return false, nil
	}
	m.snippets = (clientconfig.SnippetsFile{Version: 1, Snippets: filtered}).Normalize().Snippets
	return true, nil
}

func (m *Model) findSnippetByName(rawName string) (clientconfig.Snippet, bool) {
	slug, err := clientconfig.NormalizeSnippetName(rawName)
	if err != nil {
		return clientconfig.Snippet{}, false
	}
	for _, s := range m.snippets {
		if s.Name == slug {
			return s, true
		}
	}
	return clientconfig.Snippet{}, false
}

func splitFirstTokenAndRest(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	for i, r := range trimmed {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return trimmed[:i], strings.TrimSpace(trimmed[i+1:])
		}
	}
	return trimmed, ""
}

func (m *Model) insertSnippetIntoComposer(snip clientconfig.Snippet, arg string) {
	expanded := clientconfig.ExpandSnippet(snip.Body, arg)
	m.comp.SetText(expanded)
	m.refreshSlashMatches()
	m.atFiles = nil
	m.overlay = OverlayNone
	m.setToast("Inserted snippet /" + hubclient.SanitizeTerminalText(snip.Name))
}

func (m *Model) openSnippetPickerOverlay(filter string) {
	m.reloadSnippets()
	m.overlay = OverlaySnippetPicker
	m.ovFilter = filter
	m.ovSelected = 0
}

func (m *Model) openSnippetFormNew(prefillName string) {
	cleanName := strings.TrimPrefix(strings.TrimSpace(prefillName), "/")
	focus := 0
	if cleanName != "" {
		focus = 4 // jump straight to Body when user ran `/snip add <name>`
	}
	m.snippetForm = &snippetFormState{
		name:  cleanName,
		focus: focus,
	}
	m.overlay = OverlaySnippetForm
}

func (m *Model) openSnippetFormEdit(name string) {
	m.reloadSnippets()
	snip, ok := m.findSnippetByName(name)
	if !ok {
		m.setErrorToast("Snippet not found: " + hubclient.SanitizeTerminalText(name))
		return
	}
	m.snippetForm = &snippetFormState{
		editingName: snip.Name,
		name:        snip.Name,
		title:       snip.Title,
		description: snip.Description,
		tags:        strings.Join(snip.Tags, ", "),
		body:        snip.Body,
		focus:       4,
	}
	m.overlay = OverlaySnippetForm
}

func (m *Model) confirmDeleteSnippet(name string) (tea.Model, tea.Cmd) {
	m.reloadSnippets()
	snip, ok := m.findSnippetByName(name)
	if !ok {
		return m, m.showNotice("Snippet not found: "+hubclient.SanitizeTerminalText(name), true)
	}
	m.confirmAction = &PendingConfirmAction{
		Kind:     "snippet_delete",
		Title:    "Delete snippet /" + hubclient.SanitizeTerminalText(snip.Name) + "?",
		Subtitle: hubclient.SanitizeTerminalText(firstNonEmpty(snip.Title, snip.Description, singleLinePreview(snip.Body, 64))),
		Target:   snip.Name,
	}
	m.overlay = OverlayConfirmAction
	m.ovFilter = ""
	m.ovSelected = 0
	return m, nil
}

func (m *Model) handleSnipSlash(arg string) (tea.Model, tea.Cmd) {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		m.openSnippetPickerOverlay("")
		return m, nil
	}
	firstTok, rest := splitFirstTokenAndRest(trimmed)
	verb := strings.ToLower(firstTok)

	switch verb {
	case "add", "new":
		m.openSnippetFormNew(rest)
		return m, nil
	case "save":
		slug, bodyRest := splitFirstTokenAndRest(rest)
		if slug == "" {
			m.openSnippetFormNew("")
			return m, nil
		}
		if bodyRest == "" {
			m.openSnippetFormNew(slug)
			return m, nil
		}
		saved, err := m.upsertSnippet(clientconfig.Snippet{
			Name: slug,
			Body: bodyRest,
		})
		if err != nil {
			return m, m.showNotice(err.Error(), true)
		}
		m.setToast("Saved snippet /" + hubclient.SanitizeTerminalText(saved.Name))
		return m, nil
	case "edit":
		target, _ := splitFirstTokenAndRest(rest)
		if target == "" {
			return m, m.showNotice("Usage: /snip edit <name>", true)
		}
		m.reloadSnippets()
		if _, ok := m.findSnippetByName(target); !ok {
			return m, m.showNotice("Snippet not found: "+hubclient.SanitizeTerminalText(target), true)
		}
		m.openSnippetFormEdit(target)
		return m, nil
	case "rm", "del", "delete":
		target, _ := splitFirstTokenAndRest(rest)
		if target == "" {
			return m, m.showNotice("Usage: /snip rm <name>", true)
		}
		return m.confirmDeleteSnippet(target)
	case "use":
		target, expandArg := splitFirstTokenAndRest(rest)
		if target == "" {
			m.openSnippetPickerOverlay("")
			return m, nil
		}
		m.reloadSnippets()
		snip, ok := m.findSnippetByName(target)
		if !ok {
			return m, m.showNotice("Snippet not found: "+hubclient.SanitizeTerminalText(target), true)
		}
		m.insertSnippetIntoComposer(snip, expandArg)
		return m, nil
	default:
		m.reloadSnippets()
		if snip, ok := m.findSnippetByName(firstTok); ok {
			m.insertSnippetIntoComposer(snip, rest)
			return m, nil
		}
		m.openSnippetPickerOverlay(trimmed)
		return m, nil
	}
}

func (m *Model) snippetPickerOptions() []PickerOption {
	opts := make([]PickerOption, 0, len(m.snippets)+1)
	for _, s := range m.snippets {
		safeName := hubclient.SanitizeTerminalText(s.Name)
		safeTitle := hubclient.SanitizeTerminalText(firstNonEmpty(s.Title, s.Name))
		safeDesc := hubclient.SanitizeTerminalText(firstNonEmpty(s.Description, singleLinePreview(s.Body, 72)))
		if len(s.Tags) > 0 {
			safeTags := make([]string, 0, len(s.Tags))
			for _, tg := range s.Tags {
				if cleanTag := hubclient.SanitizeTerminalText(tg); cleanTag != "" {
					safeTags = append(safeTags, cleanTag)
				}
			}
			if len(safeTags) > 0 {
				tagStr := "[" + strings.Join(safeTags, ", ") + "]"
				if safeDesc != "" {
					safeDesc = tagStr + " · " + safeDesc
				} else {
					safeDesc = tagStr
				}
			}
		}
		opts = append(opts, PickerOption{
			ID:       "snip:" + s.Name,
			Title:    "/" + safeName + func() string {
				if s.Title != "" && !strings.EqualFold(safeTitle, safeName) {
					return " · " + safeTitle
				}
				return ""
			}(),
			Subtitle: safeDesc,
			Badge:    "snippet",
		})
	}
	filtered := filterPickerOptions(opts, m.ovFilter)
	if strings.TrimSpace(m.ovFilter) == "" {
		filtered = append(filtered, PickerOption{
			ID:       snippetAddChoiceID,
			Title:    "+ Create new prompt snippet",
			Subtitle: "Synced via ~/.config/modex/snippets.json · or /snip save <name> <body>",
			Badge:    "Ctrl+A",
		})
	}
	return filtered
}

func (m *Model) clampSnippetOverlaySelection() {
	opts := m.snippetPickerOptions()
	if m.ovSelected >= len(opts) {
		m.ovSelected = max(0, len(opts)-1)
	}
}

func (m *Model) saveSnippetForm() (tea.Model, tea.Cmd) {
	f := m.snippetForm
	if f == nil {
		m.overlay = OverlaySnippetPicker
		return m, nil
	}
	name := f.name
	if f.editingName != "" {
		name = f.editingName
	}
	saved, err := m.upsertSnippet(clientconfig.Snippet{
		Name:        name,
		Title:       f.title,
		Description: f.description,
		Tags:        parseSnippetTagsCSV(f.tags),
		Body:        f.body,
	})
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}
	m.snippetForm = nil
	m.openSnippetPickerOverlay("")
	for i, s := range m.snippets {
		if s.Name == saved.Name {
			m.ovSelected = i
			break
		}
	}
	m.setToast("Saved snippet /" + hubclient.SanitizeTerminalText(saved.Name))
	return m, nil
}

func (m *Model) handleSnippetFormKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.snippetForm
	if f == nil {
		m.openSnippetPickerOverlay("")
		return m, nil
	}
	fields := f.clampFocus()
	cur := fields[f.focus]

	if cur.multiline && (msg.Type == tea.KeyCtrlJ || (msg.Type == tea.KeyEnter && msg.Alt) || m.keyMatches(msg, "newline")) {
		f.body += "\n"
		f.errMsg = ""
		return m, nil
	}

	switch msg.Type {
	case tea.KeyEsc:
		m.snippetForm = nil
		m.openSnippetPickerOverlay("")
		m.clampSnippetOverlaySelection()
		return m, nil
	case tea.KeyCtrlS:
		return m.saveSnippetForm()
	case tea.KeyTab, tea.KeyDown:
		f.focus = (f.focus + 1) % len(fields)
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		f.focus = (f.focus - 1 + len(fields)) % len(fields)
		return m, nil
	case tea.KeyEnter:
		if cur.isAction {
			return m.saveSnippetForm()
		}
		f.focus = (f.focus + 1) % len(fields)
		return m, nil
	case tea.KeyCtrlU:
		if ptr := f.valuePtr(cur.key); ptr != nil {
			*ptr = ""
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyCtrlW:
		if ptr := f.valuePtr(cur.key); ptr != nil {
			r := []rune(strings.TrimRight(*ptr, " "))
			for len(r) > 0 && r[len(r)-1] != ' ' && r[len(r)-1] != '\n' {
				r = r[:len(r)-1]
			}
			*ptr = string(r)
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyBackspace:
		if ptr := f.valuePtr(cur.key); ptr != nil {
			r := []rune(*ptr)
			if len(r) > 0 {
				*ptr = string(r[:len(r)-1])
				f.errMsg = ""
			}
		}
		return m, nil
	case tea.KeySpace:
		if cur.isAction {
			return m.saveSnippetForm()
		}
		if ptr := f.valuePtr(cur.key); ptr != nil {
			*ptr += " "
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyRunes:
		if cur.isAction {
			return m, nil
		}
		if ptr := f.valuePtr(cur.key); ptr != nil {
			txt := strings.ReplaceAll(string(msg.Runes), "\r\n", "\n")
			if cur.multiline {
				txt = strings.ReplaceAll(txt, "\r", "\n")
			} else {
				txt = strings.ReplaceAll(strings.ReplaceAll(txt, "\r", ""), "\n", "")
			}
			*ptr += txt
			f.errMsg = ""
		}
		return m, nil
	}
	return m, nil
}

func renderSnippetFormModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	f := m.snippetForm
	if f == nil {
		return ""
	}
	transparent := pal.Transparent
	optBg := func(st lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
		if bg == "" {
			return st
		}
		return st.Background(bg)
	}
	modalW := min(78, max(44, termWidth-8))
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	if transparent {
		boxW = max(24, modalW-2)
		innerW = max(20, boxW-4)
		bg = ""
	}

	title := "New Prompt Snippet"
	if f.editingName != "" {
		title = "Edit Snippet · /" + hubclient.SanitizeTerminalText(f.editingName)
	}
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render(title)
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("Tab next · Ctrl+S save · Esc back")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	var titleBar string
	if gap >= 1 {
		spc := strings.Repeat(" ", gap)
		if bg != "" {
			spc = lipgloss.NewStyle().Background(bg).Render(spc)
		}
		titleBar = titleLeft + spc + titleRight
	} else {
		titleBar = ansi.Truncate(titleLeft, innerW, "…")
	}

	sep := ""
	if transparent {
		sep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	} else if bg != "" {
		sep = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	}

	fields := f.clampFocus()
	labelW := min(26, max(16, innerW/3))
	valW := max(12, innerW-labelW-5)
	var rows []string
	for i, fld := range fields {
		focused := i == f.focus
		rowBg := bg
		if focused && !transparent {
			rowBg = pal.Surface1
		}
		if fld.isAction {
			lbl := "  [ " + fld.label + " ]"
			st := optBg(lipgloss.NewStyle().Foreground(pal.Text).Bold(true), rowBg).Width(innerW).Padding(0, 1)
			if focused {
				st = optBg(lipgloss.NewStyle().Foreground(pal.contrastInk(accent, false)).Background(accent).Bold(true), accent).Width(innerW).Padding(0, 1)
				lbl = "▸ [ " + fld.label + " ]"
			}
			rows = append(rows, st.Render(ansi.Truncate(lbl, innerW-2, "…")))
			continue
		}

		valStr := ""
		switch fld.key {
		case "name":
			valStr = f.name
		case "title":
			valStr = f.title
		case "description":
			valStr = f.description
		case "tags":
			valStr = f.tags
		case "body":
			valStr = f.body
		}
		mark := "  "
		lblFg := pal.Subtext
		if focused {
			mark = "▸ "
			lblFg = accent
		}
		lblSpan := optBg(lipgloss.NewStyle().Foreground(lblFg).Bold(focused), rowBg).Render(
			fmt.Sprintf("%s%-*s", mark, labelW, ansi.Truncate(fld.label, labelW, "…")),
		)

		if fld.multiline {
			bodyLines := strings.Split(strings.ReplaceAll(valStr, "\r\n", "\n"), "\n")
			maxPreview := max(2, min(5, maxHeight-16))
			lineCount := len(bodyLines)
			summary := fmt.Sprintf(" (%d lines)", lineCount)
			if valStr == "" {
				summary = " " + fld.hint
			}
			headSpan := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), rowBg).Render(ansi.Truncate(hubclient.SanitizeTerminalText(summary), valW, "…"))
			rows = append(rows, optBg(lipgloss.NewStyle(), rowBg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(lblSpan+headSpan, innerW-2, "…")))

			start := 0
			if lineCount > maxPreview {
				start = lineCount - maxPreview
			}
			for li := start; li < lineCount; li++ {
				lineTxt := strings.ReplaceAll(hubclient.SanitizeTerminalText(bodyLines[li]), "\t", " ")
				if focused && li == lineCount-1 {
					lineTxt += "_"
				}
				if valStr == "" && lineCount == 1 && !focused {
					lineTxt = fld.hint
				}
				fg := pal.Text
				if valStr == "" && !focused {
					fg = pal.Overlay0
				}
				codeLine := optBg(lipgloss.NewStyle().Foreground(fg), rowBg).Width(innerW).Padding(0, 1).Render(
					ansi.Truncate("    "+lineTxt, innerW-2, "…"),
				)
				rows = append(rows, codeLine)
			}
			continue
		}

		isPlaceholder := valStr == ""
		displayVal := valStr
		if isPlaceholder {
			displayVal = fld.hint
		}
		if fld.readOnly {
			displayVal += " (locked)"
		} else if focused {
			if isPlaceholder {
				displayVal = "_ " + displayVal
			} else {
				displayVal += "_"
			}
		}
		valFg := pal.Text
		if fld.readOnly || (isPlaceholder && !focused) {
			valFg = pal.Overlay0
		}
		valSpan := optBg(lipgloss.NewStyle().Foreground(valFg), rowBg).Render(" " + ansi.Truncate(hubclient.SanitizeTerminalText(displayVal), valW, "…"))
		rows = append(rows, optBg(lipgloss.NewStyle(), rowBg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(lblSpan+valSpan, innerW-2, "…")))
	}

	footerMsg := "Synced via ~/.config/modex/snippets.json with Modex Desktop"
	footerFg := pal.Overlay0
	if f.errMsg != "" {
		footerMsg = "Error: " + hubclient.SanitizeTerminalText(f.errMsg)
		footerFg = pal.Red
	}
	hint := optBg(lipgloss.NewStyle().Foreground(footerFg), bg).Width(innerW).Render(ansi.Truncate(footerMsg, innerW, "…"))

	content := titleBar + "\n" + sep + "\n" + strings.Join(rows, "\n") + "\n" + sep + "\n" + hint
	if transparent {
		return lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Foreground(pal.Text).
			Padding(1, 2).
			Width(boxW).
			Render(content)
	}
	topRule := lipgloss.NewStyle().Foreground(accent).Background(bg).Render(strings.Repeat("━", modalW))
	box := lipgloss.NewStyle().
		Background(bg).
		Foreground(pal.Text).
		Padding(1, 2).
		Width(modalW)
	return lipgloss.JoinVertical(lipgloss.Left, topRule, box.Render(content))
}

func singleLinePreview(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.ReplaceAll(s, "\r\n", "\n")), " ")
	r := []rune(clean)
	if len(r) <= maxRunes {
		return clean
	}
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-1]) + "…"
}
