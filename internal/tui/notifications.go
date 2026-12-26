package tui

import (
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/supervisor"
)

func (m *Model) sessionTitleByID(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			return m.sessions[i].Title
		}
	}
	return ""
}

func (m *Model) sessionAgentByID(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid {
			return m.sessions[i].Agent
		}
	}
	return ""
}

func (m *Model) workspaceForThread(tid string) string {
	for i := range m.sessions {
		if m.sessions[i].ID == tid && strings.TrimSpace(m.sessions[i].Workspace) != "" {
			return m.sessions[i].Workspace
		}
	}
	for i := range m.orchRuns {
		r := &m.orchRuns[i]
		if r.SourceThreadID == tid || r.Brief.SourceThreadID == tid {
			return firstNonEmpty(r.Workspace, m.orchWorkspace())
		}
		for _, s := range r.Steps {
			if strings.TrimSpace(s.ThreadID) == tid {
				return firstNonEmpty(r.WorktreePath, r.Workspace, m.orchWorkspace())
			}
		}
	}
	return m.orchWorkspace()
}

func (m *Model) cancelNotifDecisionsForThread(tid string) {
	if tid == "" {
		return
	}
	nowMs := time.Now().UnixMilli()
	for decID, mappedTID := range m.knownDecThreads {
		if mappedTID == tid {
			delete(m.knownDecThreads, decID)
			if m.notifDedup != nil {
				m.notifDedup.MarkResolved(notify.CanonicalDedupKey(m.notifHostKey(), notify.KindDecisionRequired, tid, decID, "", nowMs))
			}
		}
	}
}

func (m *Model) maybeNotifyHubEvent(ev supervisor.HubEvent) tea.Cmd {
	if !m.attachSynced || ev.Snapshot {
		return nil
	}
	lookup := notify.LookupContext{
		HostKey:         m.notifHostKey(),
		HostName:        m.effectiveHostDisplayName(),
		ActiveThreadID:  m.threadID,
		ActiveOrchRunID: m.activeOrchRunID,
		Focused:         m.windowFocused,
		Lang:            m.sharedCfg.Lang,
		ThreadTitle:     m.sessionTitleByID,
		ThreadAgent:     m.sessionAgentByID,
		OrchRunForStep:  m.orchRunForStepThread,
		IsOrchStep:      m.isOrchChildThread,
	}
	dec, ok := notify.EvaluateEvent(ev.Event, ev.Params, lookup, m.sharedCfg.Notifications, m.notifDedup, time.Now().UnixMilli())
	if !ok || dec == nil {
		return nil
	}
	m.lastAlertThreadID = dec.NavThreadID
	m.lastAlertOrchRunID = dec.NavOrchRunID
	m.lastAlertAgent = dec.Agent
	m.lastAlertWorkspace = m.workspaceForThread(dec.ThreadID)

	if dec.ShowInApp {
		tone := toastToneSuccess
		switch {
		case dec.Kind == notify.KindDecisionRequired || dec.ActionRequired:
			tone = toastToneWarn
		case dec.Kind == notify.KindTurnFailed:
			tone = toastToneError
		}
		m.setToastWithTone(dec.ToastLine, tone)
	}
	if dec.SendOS {
		m.dispatchOSOrOSCNotification(dec.Heading, dec.Body, dec.Tag, dec.Urgency)
	}
	return nil
}

func (m *Model) dispatchOSOrOSCNotification(title, body, tag, urgency string) {
	caps := notify.Capabilities{}
	if m.notifDisp != nil {
		caps = m.notifDisp.Capabilities()
	}
	if !caps.InSSH && caps.NativeOS && m.notifDisp != nil {
		send := m.sendMsg
		ctx := m.ctx
		req := notify.Request{
			Title:     title,
			Body:      body,
			Tag:       tag,
			Urgency:   urgency,
			Sound:     m.sharedCfg.Notifications.Sound,
			SoundPath: m.sharedCfg.Notifications.CustomSoundPath,
		}
		accepted := m.notifDisp.SendAsync(ctx, req, func(err error) {
			if err != nil && send != nil && (ctx == nil || ctx.Err() == nil) {
				send(notifyOSFallbackMsg{title: title, body: body})
			}
		})
		if !accepted && m.cfg.OSCNotifications {
			m.emitNotificationOSC(title, body)
		}
		return
	}
	if m.cfg.OSCNotifications {
		m.emitNotificationOSC(title, body)
	}
}

func (m *Model) emitNotificationOSC(title, body string) {
	seq := notify.FormatOSC(os.Getenv("TERM"), os.Getenv("TERM_PROGRAM"), os.Getenv("WT_SESSION"), m.opts.InTmux, title, body)
	if seq != "" && m.opts.ClipboardOut != nil {
		_, _ = io.WriteString(m.opts.ClipboardOut, seq)
	}
}

func (m *Model) sendTestNotification() {
	title := "Modex notification test"
	body := "Notifications active on this cockpit"
	m.setToastWithTone(title+" · Desktop & terminal alerts active", toastToneSuccess)
	m.dispatchOSOrOSCNotification(title, body, "modex:test", notify.UrgencyNormal)
}

func (m *Model) jumpToLastAlert() tea.Cmd {
	if m.lastAlertOrchRunID != "" {
		return m.openOrchRun(m.lastAlertOrchRunID)
	}
	if m.lastAlertThreadID != "" {
		tid := m.lastAlertThreadID
		agID := firstNonEmpty(m.lastAlertAgent, m.sessionAgentByID(tid))
		ws := firstNonEmpty(m.lastAlertWorkspace, m.workspaceForThread(tid), m.workspace)
		ag := m.findAgent(agID)
		title := firstNonEmpty(m.sessionTitleByID(tid), tid)
		m.activeOrchRunID = ""
		m.beginThreadLoading(ag.ID, tid, title)
		return tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, tid, ws, false))
	}
	m.setToast("No recent alert to jump to")
	return nil
}
