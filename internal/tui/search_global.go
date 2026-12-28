package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

const (
	maxGlobalSearchHits       = 60
	maxGlobalHitsPerThread    = 3
	maxGlobalSearchSnippet    = 140
	maxCachedSearchThreads    = 40
	maxCachedMessagesPerThrd  = 200
)

type searchMatchRange struct {
	Start int
	End   int
}

// GlobalSearchHit represents one ranked match across loaded threads or cached messages.
type GlobalSearchHit struct {
	ID        string
	ThreadID  string
	Agent     string
	Workspace string
	Title     string
	MessageID string
	Role      string
	Source    string // "title" or "message"
	Snippet   string
	Score     int
	UpdatedAt int64
}

var viToneMarks = map[rune]bool{
	'\u0300': true, // grave
	'\u0301': true, // acute
	'\u0309': true, // hook above
	'\u0303': true, // tilde
	'\u0323': true, // dot below
}

// Precomposed Vietnamese lowercase letters -> canonical NFD sequence.
var viDecompose = map[rune][]rune{
	'à': {'a', '\u0300'}, 'á': {'a', '\u0301'}, 'ả': {'a', '\u0309'}, 'ã': {'a', '\u0303'}, 'ạ': {'a', '\u0323'},
	'ă': {'a', '\u0306'}, 'ằ': {'a', '\u0306', '\u0300'}, 'ắ': {'a', '\u0306', '\u0301'}, 'ẳ': {'a', '\u0306', '\u0309'}, 'ẵ': {'a', '\u0306', '\u0303'}, 'ặ': {'a', '\u0306', '\u0323'},
	'â': {'a', '\u0302'}, 'ầ': {'a', '\u0302', '\u0300'}, 'ấ': {'a', '\u0302', '\u0301'}, 'ẩ': {'a', '\u0302', '\u0309'}, 'ẫ': {'a', '\u0302', '\u0303'}, 'ậ': {'a', '\u0302', '\u0323'},
	'è': {'e', '\u0300'}, 'é': {'e', '\u0301'}, 'ẻ': {'e', '\u0309'}, 'ẽ': {'e', '\u0303'}, 'ẹ': {'e', '\u0323'},
	'ê': {'e', '\u0302'}, 'ề': {'e', '\u0302', '\u0300'}, 'ế': {'e', '\u0302', '\u0301'}, 'ể': {'e', '\u0302', '\u0309'}, 'ễ': {'e', '\u0302', '\u0303'}, 'ệ': {'e', '\u0302', '\u0323'},
	'ì': {'i', '\u0300'}, 'í': {'i', '\u0301'}, 'ỉ': {'i', '\u0309'}, 'ĩ': {'i', '\u0303'}, 'ị': {'i', '\u0323'},
	'ò': {'o', '\u0300'}, 'ó': {'o', '\u0301'}, 'ỏ': {'o', '\u0309'}, 'õ': {'o', '\u0303'}, 'ọ': {'o', '\u0323'},
	'ô': {'o', '\u0302'}, 'ồ': {'o', '\u0302', '\u0300'}, 'ố': {'o', '\u0302', '\u0301'}, 'ổ': {'o', '\u0302', '\u0309'}, 'ỗ': {'o', '\u0302', '\u0303'}, 'ộ': {'o', '\u0302', '\u0323'},
	'ơ': {'o', '\u031b'}, 'ờ': {'o', '\u031b', '\u0300'}, 'ớ': {'o', '\u031b', '\u0301'}, 'ở': {'o', '\u031b', '\u0309'}, 'ỡ': {'o', '\u031b', '\u0303'}, 'ợ': {'o', '\u031b', '\u0323'},
	'ù': {'u', '\u0300'}, 'ú': {'u', '\u0301'}, 'ủ': {'u', '\u0309'}, 'ũ': {'u', '\u0303'}, 'ụ': {'u', '\u0323'},
	'ư': {'u', '\u031b'}, 'ừ': {'u', '\u031b', '\u0300'}, 'ứ': {'u', '\u031b', '\u0301'}, 'ử': {'u', '\u031b', '\u0309'}, 'ữ': {'u', '\u031b', '\u0303'}, 'ự': {'u', '\u031b', '\u0323'},
	'ỳ': {'y', '\u0300'}, 'ý': {'y', '\u0301'}, 'ỷ': {'y', '\u0309'}, 'ỹ': {'y', '\u0303'}, 'ỵ': {'y', '\u0323'},
}

var viCompose map[string]rune

func init() {
	viCompose = make(map[string]rune, len(viDecompose))
	for pre, seq := range viDecompose {
		sorted := slices.Clone(seq)
		sortCombiningMarks(sorted[1:])
		viCompose[string(sorted)] = pre
	}
}

func isCombiningMark(r rune) bool {
	return r >= 0x0300 && r <= 0x036f
}

func combiningClass(r rune) int {
	switch r {
	case '\u031b':
		return 216
	case '\u0323':
		return 220
	case '\u0300', '\u0301', '\u0302', '\u0303', '\u0306', '\u0309':
		return 230
	default:
		return 230
	}
}

func sortCombiningMarks(marks []rune) {
	if len(marks) <= 1 {
		return
	}
	sort.SliceStable(marks, func(i, j int) bool {
		return combiningClass(marks[i]) < combiningClass(marks[j])
	})
}

func isASCIIOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

type searchCluster struct {
	origStart int
	origEnd   int
	nfd       []rune
}

type normalizedSearchText struct {
	text   string
	starts []int
	ends   []int
}

func decomposeClusterLower(raw string) []rune {
	var out []rune
	for _, r := range raw {
		lr := unicode.ToLower(r)
		if seq, ok := viDecompose[lr]; ok {
			out = append(out, seq...)
		} else {
			out = append(out, lr)
		}
	}
	if len(out) > 2 {
		sortCombiningMarks(out[1:])
	}
	return out
}

func normalizeSearchClusters(raw string) normalizedSearchText {
	var clusters []searchCluster
	for i := 0; i < len(raw); {
		origStart := i
		_, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		for i < len(raw) {
			mr, msize := utf8.DecodeRuneInString(raw[i:])
			if !isCombiningMark(mr) {
				break
			}
			i += msize
		}
		clusters = append(clusters, searchCluster{
			origStart: origStart,
			origEnd:   i,
			nfd:       decomposeClusterLower(raw[origStart:i]),
		})
	}

	// Canonicalize all 15 Vietnamese tone-order pairs: oa/oe/uy x 5 tone marks.
	for k := 0; k < len(clusters)-1; k++ {
		cur := &clusters[k]
		next := &clusters[k+1]
		if len(cur.nfd) != 2 || len(next.nfd) != 1 {
			continue
		}
		base, tone := cur.nfd[0], cur.nfd[1]
		if !viToneMarks[tone] {
			continue
		}
		isOaOe := base == 'o' && (next.nfd[0] == 'a' || next.nfd[0] == 'e')
		isUy := base == 'u' && next.nfd[0] == 'y'
		if !isOaOe && !isUy {
			continue
		}
		cur.nfd = []rune{base}
		next.nfd = []rune{next.nfd[0], tone}
		spanStart := cur.origStart
		spanEnd := next.origEnd
		cur.origStart = spanStart
		cur.origEnd = spanEnd
		next.origStart = spanStart
		next.origEnd = spanEnd
	}

	var b strings.Builder
	b.Grow(len(raw))
	starts := make([]int, 0, len(raw))
	ends := make([]int, 0, len(raw))
	for _, cl := range clusters {
		key := string(cl.nfd)
		if pre, ok := viCompose[key]; ok {
			key = string(pre)
		}
		for i := 0; i < len(key); i++ {
			b.WriteByte(key[i])
			starts = append(starts, cl.origStart)
			ends = append(ends, cl.origEnd)
		}
	}
	return normalizedSearchText{
		text:   b.String(),
		starts: starts,
		ends:   ends,
	}
}

// normalizeSearchText lowercases text and normalizes Vietnamese NFC/NFD sequences
// and all 15 tone-order pairs (hoà/hòa, hoè/hòe, thuỷ/thủy, etc.) to match Desktop/Android.
func normalizeSearchText(raw string) string {
	if raw == "" {
		return ""
	}
	if isASCIIOnly(raw) {
		return strings.ToLower(raw)
	}
	return normalizeSearchClusters(raw).text
}

// findNormalizedMatchRanges returns non-overlapping UTF-8 byte ranges in text matching query.
func findNormalizedMatchRanges(text, query string) []searchMatchRange {
	needle := normalizeSearchText(strings.TrimSpace(query))
	if text == "" || needle == "" {
		return nil
	}
	if isASCIIOnly(text) && isASCIIOnly(query) {
		lowerText := strings.ToLower(text)
		var ranges []searchMatchRange
		for cursor := 0; cursor <= len(lowerText)-len(needle); {
			idx := strings.Index(lowerText[cursor:], needle)
			if idx < 0 {
				break
			}
			start := cursor + idx
			end := start + len(needle)
			ranges = append(ranges, searchMatchRange{Start: start, End: end})
			cursor = end
		}
		return ranges
	}

	norm := normalizeSearchClusters(text)
	var ranges []searchMatchRange
	for cursor := 0; cursor <= len(norm.text)-len(needle); {
		idx := strings.Index(norm.text[cursor:], needle)
		if idx < 0 {
			break
		}
		normStart := cursor + idx
		normEnd := normStart + len(needle)
		origStart := norm.starts[normStart]
		origEnd := norm.ends[normEnd-1]
		if len(ranges) > 0 && origStart < ranges[len(ranges)-1].End {
			if origEnd > ranges[len(ranges)-1].End {
				ranges[len(ranges)-1].End = origEnd
			}
		} else {
			ranges = append(ranges, searchMatchRange{Start: origStart, End: origEnd})
		}
		cursor = normEnd
	}
	return ranges
}

func includesNormalizedSearch(text, query string) bool {
	needle := normalizeSearchText(strings.TrimSpace(query))
	if needle == "" {
		return true
	}
	if text == "" {
		return false
	}
	return strings.Contains(normalizeSearchText(text), needle)
}

func snapRuneClusterStart(s string, byteIdx int) int {
	i := max(0, min(len(s), byteIdx))
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	for i > 0 {
		r, _ := utf8.DecodeRuneInString(s[i:])
		if !isCombiningMark(r) {
			break
		}
		i--
		for i > 0 && !utf8.RuneStart(s[i]) {
			i--
		}
	}
	return i
}

func snapRuneClusterEnd(s string, byteIdx int) int {
	i := max(0, min(len(s), byteIdx))
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isCombiningMark(r) {
			break
		}
		i += size
	}
	return i
}

func extractGlobalSearchSnippet(text, query string, maxBytes int) string {
	collapsed := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(text)), " ")
	if collapsed == "" {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = maxGlobalSearchSnippet
	}
	if len(collapsed) <= maxBytes {
		return collapsed
	}
	ranges := findNormalizedMatchRanges(collapsed, query)
	if len(ranges) == 0 || ranges[0].Start <= maxBytes-40 {
		end := snapRuneClusterEnd(collapsed, maxBytes)
		return collapsed[:end] + "…"
	}
	first := ranges[0]
	matchLen := first.End - first.Start
	half := max(0, (maxBytes-matchLen)/2)
	rawStart := max(0, min(len(collapsed)-maxBytes, first.Start-half))
	start := snapRuneClusterStart(collapsed, rawStart)
	end := snapRuneClusterEnd(collapsed, min(len(collapsed), start+maxBytes))
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(collapsed) {
		suffix = "…"
	}
	return prefix + collapsed[start:end] + suffix
}

func searchAcrossSessions(
	query string,
	threads []SessionItem,
	messagesByThread map[string][]ChatMessage,
	maxHitsPerThread int,
	limit int,
) []GlobalSearchHit {
	rawQuery := strings.TrimSpace(query)
	needle := normalizeSearchText(rawQuery)
	if needle == "" || len(threads) == 0 || limit <= 0 {
		return nil
	}
	if maxHitsPerThread <= 0 {
		maxHitsPerThread = maxGlobalHitsPerThread
	}

	var hits []GlobalSearchHit
	for _, thread := range threads {
		title := firstNonEmpty(strings.TrimSpace(thread.Title), "Untitled session")
		normTitle := normalizeSearchText(title)
		titleMatched := strings.Contains(normTitle, needle)
		if titleMatched {
			score := 80
			if normTitle == needle {
				score = 120
			} else if strings.HasPrefix(normTitle, needle) {
				score = 100
			}
			hits = append(hits, GlobalSearchHit{
				ID:        thread.ID + ":title",
				ThreadID:  thread.ID,
				Agent:     thread.Agent,
				Workspace: thread.Workspace,
				Title:     title,
				Source:    "title",
				Snippet:   title,
				Score:     score,
				UpdatedAt: thread.UpdatedAt,
			})
		}

		msgs := messagesByThread[thread.ID]
		if len(msgs) == 0 {
			continue
		}
		msgHits := 0
		for j := len(msgs) - 1; j >= 0 && msgHits < maxHitsPerThread; j-- {
			msg := msgs[j]
			matchSource := ""
			var ranges []searchMatchRange
			if msg.Text != "" {
				if r := findNormalizedMatchRanges(msg.Text, rawQuery); len(r) > 0 {
					matchSource = msg.Text
					ranges = r
				}
			}
			if matchSource == "" && len(msg.Tools) > 0 {
				for _, tl := range msg.Tools {
					if tl.Title != "" {
						if r := findNormalizedMatchRanges(tl.Title, rawQuery); len(r) > 0 {
							matchSource = tl.Title
							ranges = r
							break
						}
					}
					if tl.Detail != "" {
						if r := findNormalizedMatchRanges(tl.Detail, rawQuery); len(r) > 0 {
							matchSource = tl.Detail
							ranges = r
							break
						}
					}
				}
			}
			if matchSource == "" {
				continue
			}
			msgHits++
			baseScore := 40
			if msg.Role == "user" {
				baseScore = 44
			}
			densityBonus := min(10, len(ranges)*2)
			contextBonus := 0
			if titleMatched {
				contextBonus = 8
			}
			updated := thread.UpdatedAt
			if !msg.CreatedAt.IsZero() && msg.CreatedAt.UnixMilli() > updated {
				updated = msg.CreatedAt.UnixMilli()
			}
			hits = append(hits, GlobalSearchHit{
				ID:        thread.ID + ":msg:" + firstNonEmpty(msg.ID, string(rune('0'+msgHits))),
				ThreadID:  thread.ID,
				Agent:     thread.Agent,
				Workspace: thread.Workspace,
				Title:     title,
				MessageID: msg.ID,
				Role:      msg.Role,
				Source:    "message",
				Snippet:   extractGlobalSearchSnippet(matchSource, rawQuery, maxGlobalSearchSnippet),
				Score:     baseScore + densityBonus + contextBonus,
				UpdatedAt: updated,
			})
		}
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].UpdatedAt != hits[j].UpdatedAt {
			return hits[i].UpdatedAt > hits[j].UpdatedAt
		}
		return strings.ToLower(hits[i].Title) < strings.ToLower(hits[j].Title)
	})
	if len(hits) > limit {
		return hits[:limit]
	}
	return hits
}

func (m *Model) cacheThreadMessages(threadID string, msgs []ChatMessage) {
	tid := strings.TrimSpace(threadID)
	if m == nil || tid == "" || len(msgs) == 0 {
		return
	}
	if m.threadMessagesCache == nil {
		m.threadMessagesCache = make(map[string][]ChatMessage)
	}
	if len(m.threadMessagesCache) >= maxCachedSearchThreads {
		if _, exists := m.threadMessagesCache[tid]; !exists {
			// Evict an arbitrary non-active entry to stay bounded without extra tracking state.
			for k := range m.threadMessagesCache {
				if k != m.threadID {
					delete(m.threadMessagesCache, k)
					break
				}
			}
		}
	}
	start := 0
	if len(msgs) > maxCachedMessagesPerThrd {
		start = len(msgs) - maxCachedMessagesPerThrd
	}
	const (
		maxCachedMessageBytes    = 16 * 1024
		maxCachedToolDetailBytes = 4 * 1024
	)
	clampUTF8 := func(s string, maxBytes int) string {
		if len(s) <= maxBytes {
			return s
		}
		cut := maxBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		return s[:cut]
	}
	snap := make([]ChatMessage, len(msgs)-start)
	for i, cm := range msgs[start:] {
		cp := cm
		cp.Text = clampUTF8(cm.Text, maxCachedMessageBytes)
		if len(cm.Tools) > 0 {
			toolsCopy := slices.Clone(cm.Tools)
			for j := range toolsCopy {
				toolsCopy[j].Detail = clampUTF8(toolsCopy[j].Detail, maxCachedToolDetailBytes)
			}
			cp.Tools = toolsCopy
		}
		if len(cm.Attachments) > 0 {
			cp.Attachments = slices.Clone(cm.Attachments)
		}
		snap[i] = cp
	}
	m.threadMessagesCache[tid] = snap
}

func (m *Model) effectiveSearchMessages() map[string][]ChatMessage {
	merged := make(map[string][]ChatMessage, len(m.threadMessagesCache)+1)
	for k, v := range m.threadMessagesCache {
		merged[k] = v
	}
	if tid := strings.TrimSpace(m.threadID); tid != "" && len(m.messages) > 0 {
		merged[tid] = m.messages
	}
	return merged
}

func (m *Model) openGlobalSearch(initialQuery string) {
	m.pendingResume = false
	m.overlay = OverlayGlobalSearch
	m.globalSearchQuery = initialQuery
	m.globalSearchSelected = 0
	m.recomputeGlobalSearchHits()
}

func (m *Model) recomputeGlobalSearchHits() {
	m.globalSearchHits = searchAcrossSessions(
		m.globalSearchQuery,
		m.sessions,
		m.effectiveSearchMessages(),
		maxGlobalHitsPerThread,
		maxGlobalSearchHits,
	)
	if m.globalSearchSelected >= len(m.globalSearchHits) {
		m.globalSearchSelected = max(0, len(m.globalSearchHits)-1)
	}
}

func (m *Model) jumpToThreadMessage(threadID, messageID string) tea.Cmd {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return nil
	}
	if m.threadID == tid {
		if messageID != "" {
			for i := range m.messages {
				if m.messages[i].ID == messageID || fmt.Sprintf("msg-%d", i) == messageID {
					m.jumpToPromptMessage(i)
					return nil
				}
			}
		}
		return nil
	}
	if m.hub == nil || !m.connected {
		m.setErrorToast("Not connected to host — cannot open conversation")
		return nil
	}
	agID := m.sessionAgentByID(tid)
	ws := firstNonEmpty(m.workspaceForThread(tid), m.orchWorkspace())
	title := firstNonEmpty(m.sessionTitleByID(tid), tid)
	ag := m.findAgent(agID)
	if ag.ID == "" {
		ag.ID = agID
	}
	m.beginThreadLoading(ag.ID, tid, title)
	m.pendingJumpThreadID = tid
	m.pendingJumpMsgID = strings.TrimSpace(messageID)
	return tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, tid, ws, false))
}

func (m *Model) handleGlobalSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.overlay = OverlayNone
		return m, nil
	case tea.KeyUp:
		if m.globalSearchSelected > 0 {
			m.globalSearchSelected--
		}
		return m, nil
	case tea.KeyDown:
		if m.globalSearchSelected < len(m.globalSearchHits)-1 {
			m.globalSearchSelected++
		}
		return m, nil
	case tea.KeyEnter:
		if len(m.globalSearchHits) == 0 || m.globalSearchSelected < 0 || m.globalSearchSelected >= len(m.globalSearchHits) {
			return m, nil
		}
		hit := m.globalSearchHits[m.globalSearchSelected]
		m.overlay = OverlayNone
		return m, m.jumpToThreadMessage(hit.ThreadID, hit.MessageID)
	case tea.KeyCtrlU:
		m.globalSearchQuery = ""
		m.globalSearchSelected = 0
		m.recomputeGlobalSearchHits()
		return m, nil
	case tea.KeyCtrlW:
		r := []rune(strings.TrimRight(m.globalSearchQuery, " "))
		for len(r) > 0 && r[len(r)-1] != ' ' {
			r = r[:len(r)-1]
		}
		m.globalSearchQuery = string(r)
		m.globalSearchSelected = 0
		m.recomputeGlobalSearchHits()
		return m, nil
	case tea.KeyBackspace:
		if len(m.globalSearchQuery) > 0 {
			r := []rune(m.globalSearchQuery)
			m.globalSearchQuery = string(r[:len(r)-1])
			m.globalSearchSelected = 0
			m.recomputeGlobalSearchHits()
		}
		return m, nil
	case tea.KeySpace:
		m.globalSearchQuery += " "
		m.globalSearchSelected = 0
		m.recomputeGlobalSearchHits()
		return m, nil
	case tea.KeyRunes:
		m.globalSearchQuery += string(msg.Runes)
		m.globalSearchSelected = 0
		m.recomputeGlobalSearchHits()
		return m, nil
	}
	return m, nil
}

func isCtrlShiftF(msg tea.KeyMsg) bool {
	return strings.EqualFold(strings.TrimSpace(msg.String()), "ctrl+shift+f")
}

func renderHighlightedSnippet(text, query string, maxWidth int, baseFg, hlFg lipgloss.Color, bg lipgloss.Color) string {
	clean := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(text)), " ")
	if maxWidth > 0 {
		clean = ansi.Truncate(clean, maxWidth, "…")
	}
	optBg := func(st lipgloss.Style) lipgloss.Style {
		if bg != "" {
			return st.Background(bg)
		}
		return st
	}
	ranges := findNormalizedMatchRanges(clean, query)
	if len(ranges) == 0 {
		return optBg(lipgloss.NewStyle().Foreground(baseFg)).Render(clean)
	}
	var b strings.Builder
	pos := 0
	for _, r := range ranges {
		if r.Start > pos && r.Start <= len(clean) {
			b.WriteString(optBg(lipgloss.NewStyle().Foreground(baseFg)).Render(clean[pos:r.Start]))
		}
		if r.End > r.Start && r.End <= len(clean) {
			b.WriteString(optBg(lipgloss.NewStyle().Foreground(hlFg).Bold(true)).Render(clean[r.Start:r.End]))
		}
		pos = r.End
	}
	if pos < len(clean) {
		b.WriteString(optBg(lipgloss.NewStyle().Foreground(baseFg)).Render(clean[pos:]))
	}
	return b.String()
}

func renderGlobalSearchModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	transparent := pal.Transparent
	optBg := func(st lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
		if bg == "" {
			return st
		}
		return st.Background(bg)
	}
	bgSpaces := func(n int, bg lipgloss.Color) string {
		if n <= 0 {
			return ""
		}
		s := strings.Repeat(" ", n)
		if bg == "" {
			return s
		}
		return lipgloss.NewStyle().Background(bg).Render(s)
	}

	modalW := termWidth - 8
	if modalW > 84 {
		modalW = 84
	}
	if modalW < 40 {
		modalW = 40
	}
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	inputBg := pal.Mantle
	if transparent {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
		bg = ""
		inputBg = ""
	}

	countLabel := "type to search"
	if strings.TrimSpace(m.globalSearchQuery) != "" {
		if len(m.globalSearchHits) == 1 {
			countLabel = "1 match"
		} else {
			countLabel = strings.TrimSpace(ansi.Truncate(strings.Join([]string{itoaInt(len(m.globalSearchHits)), "matches"}, " "), 20, "…"))
		}
	}
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render("▲ Global Search")
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render(countLabel + " · ↑/↓ · Enter · Esc")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if gap < 1 {
		titleRight = optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("Enter · Esc")
		gap = max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	}
	titleBar := titleLeft + bgSpaces(gap, bg) + titleRight

	cleanQ := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(hubclient.SanitizeTerminalText(m.globalSearchQuery))
	cleanQ = ansi.Truncate(cleanQ, max(4, innerW-6), "…")
	inputInner := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), inputBg).Render("> ") +
		optBg(lipgloss.NewStyle().Foreground(pal.Text), inputBg).Render(cleanQ) +
		optBg(lipgloss.NewStyle().Foreground(accent), inputBg).Render("_")
	var inputBar string
	if transparent {
		inputBar = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Padding(0, 1).
			Width(max(8, innerW-2)).
			Render(inputInner)
	} else {
		inputBar = lipgloss.NewStyle().
			Background(inputBg).
			Padding(0, 1).
			Width(innerW).
			Render(inputInner)
	}

	blank := ""
	if bg != "" {
		blank = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	} else {
		blank = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}

	var rows []string
	hits := m.globalSearchHits
	if strings.TrimSpace(m.globalSearchQuery) == "" {
		rows = append(rows, optBg(lipgloss.NewStyle().Foreground(pal.Subtext), bg).Width(innerW).Padding(0, 1).Render("Search loaded session titles & cached messages (Vietnamese NFC/NFD & tone-order aware)"))
	} else if len(hits) == 0 {
		rows = append(rows, optBg(lipgloss.NewStyle().Foreground(pal.Yellow), bg).Width(innerW).Padding(0, 1).Render("No matches across loaded sessions or cached messages."))
	} else {
		maxItems := max(3, (maxHeight-11)/2)
		start := 0
		if m.globalSearchSelected >= maxItems {
			start = m.globalSearchSelected - maxItems + 1
		}
		end := min(len(hits), start+maxItems)
		for i := start; i < end; i++ {
			hit := hits[i]
			selected := i == m.globalSearchSelected
			rowBg := bg
			if selected && !transparent {
				rowBg = pal.Surface1
			}
			badge := "title"
			if hit.Source == "message" {
				badge = firstNonEmpty(hit.Role, "msg")
			}
			prefix := "  "
			titleFg := pal.Text
			if selected {
				prefix = "▸ "
				titleFg = accent
			}
			headLeft := optBg(lipgloss.NewStyle().Foreground(titleFg).Bold(selected), rowBg).Render(prefix+ansi.Truncate(hubclient.SanitizeTerminalText(hit.Title), max(10, innerW-24), "…"))
			meta := "[" + badge + "]"
			if hit.Agent != "" {
				meta = hit.Agent + " · " + meta
			}
			headRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), rowBg).Render(meta)
			hGap := max(1, innerW-2-lipgloss.Width(headLeft)-lipgloss.Width(headRight))
			headLine := headLeft + bgSpaces(hGap, rowBg) + headRight
			rows = append(rows, optBg(lipgloss.NewStyle(), rowBg).Width(innerW).Padding(0, 1).Render(headLine))

			snip := renderHighlightedSnippet(hit.Snippet, m.globalSearchQuery, max(8, innerW-6), pal.Subtext, pal.Yellow, rowBg)
			rows = append(rows, optBg(lipgloss.NewStyle(), rowBg).Width(innerW).Padding(0, 1).Render("  "+snip))
		}
	}

	parts := append([]string{titleBar, blank, inputBar, blank}, rows...)
	content := strings.Join(parts, "\n")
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

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
