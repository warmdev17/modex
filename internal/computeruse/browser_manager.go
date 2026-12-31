package computeruse

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// BrowserStatus returns the merged internal + extension browser tab catalog and view source.
func (m *Manager) BrowserStatus(_ context.Context) BrowserStatus {
	m.mu.Lock()
	cfg := m.cfg
	br := m.browser
	activeTab := m.activeTabID
	viewSrc := m.viewSource
	browserFrozen := m.browserFrozen
	ws := m.workspace
	stateDir := m.stateDir
	m.mu.Unlock()

	if viewSrc == "" {
		viewSrc = ViewSourceSandbox
	}
	internalRunning := br != nil && br.Alive()
	extClients := 0
	var extTabs []BrowserTab
	connectedBrands := map[string]int{}
	if cfg.BrowserExtensionEnabled && m.bridge != nil {
		extClients = m.bridge.ClientCount()
		extTabs = m.bridge.Tabs()
		connectedBrands = m.bridge.ClientBrands()
	}
	tabsByBrand := make(map[string]int)
	for _, t := range extTabs {
		brand := NormalizeBrowserBrand(t.Brand)
		if brand == "" || brand == BrowserSourceInternal {
			brand = "chrome"
		}
		tabsByBrand[brand]++
	}
	var intTabs []BrowserTab
	if internalRunning {
		intTabs = br.ListTabs()
	}

	tabs := make([]BrowserTab, 0, len(extTabs)+len(intTabs))
	for _, t := range append(extTabs, intTabs...) {
		if CheckDomainAllowed(t.URL, cfg.DomainDenylist, cfg.DomainAllowlist) != nil {
			continue
		}
		tabs = append(tabs, t)
	}
	sort.Slice(tabs, func(i, j int) bool {
		if tabs[i].Source != tabs[j].Source {
			return tabs[i].Source == BrowserSourceExtension
		}
		if tabs[i].Active != tabs[j].Active {
			return tabs[i].Active
		}
		return tabs[i].ID < tabs[j].ID
	})

	// Ensure slugs stay globally unique even when two tabs share the exact same host.
	seenSlugs := make(map[string]int, len(tabs))
	activeFound := false
	for i := range tabs {
		slug := tabs[i].Slug
		if n := seenSlugs[slug]; n > 0 {
			tabs[i].Slug = fmt.Sprintf("%s-%d", truncateSlug(slug, MaxTabSlugLen-3), n+1)
			tabs[i].Marker = "@tab:" + tabs[i].Slug
		}
		seenSlugs[slug]++
		if tabs[i].ID == activeTab {
			activeFound = true
		}
	}
	if !activeFound {
		activeTab = ""
		if len(tabs) > 0 {
			activeTab = tabs[0].ID
		}
	}

	profExists := false
	if pd := PersistentProfileDir(stateDir); pd != "" {
		if st, err := os.Stat(pd); err == nil && st.IsDir() {
			profExists = true
		}
	}
	extVer := ""
	if cfg.BrowserExtensionEnabled && m.bridge != nil {
		extVer = m.bridge.ExtensionVersion()
	}
	extMismatch := extClients > 0 && extVer != "" && extVer != ExpectedExtensionVersion
	return BrowserStatus{
		InternalRunning:          internalRunning,
		ExtensionConnected:       extClients > 0,
		ExtensionClients:         extClients,
		ActiveTabID:              activeTab,
		ViewSource:               viewSrc,
		Frozen:                   cfg.Enabled && browserFrozen,
		Tabs:                     tabs,
		PersistentProfile:        cfg.PersistentBrowserProfile,
		ProfileExists:            profExists,
		ExtensionPath:            ExtensionDirHint(ws),
		ExtensionInstallCmd:      "modex browser install-extension",
		InstalledBrowsers:        DetectInstalledBrowsers(connectedBrands, tabsByBrand),
		ChromeWebStoreURL:        ChromeWebStoreURL(),
		ExtensionVersion:         extVer,
		ExpectedExtensionVersion: ExpectedExtensionVersion,
		ExtensionVersionMismatch: extMismatch,
	}
}

// ConnectBrowser registers the Native Messaging manifest for browserID and opens either the
// Chrome Web Store URL (when configured) or the browser's extensions page for Load unpacked.
func (m *Manager) ConnectBrowser(ctx context.Context, browserID string) (BrowserConnectResult, error) {
	norm := NormalizeBrowserBrand(browserID)
	if norm == "" || norm == BrowserSourceInternal {
		return BrowserConnectResult{}, fmt.Errorf("unsupported browser: %s", browserID)
	}
	spec, ok := browserSpecByID(norm)
	if !ok {
		return BrowserConnectResult{}, fmt.Errorf("unsupported browser: %s", browserID)
	}
	m.mu.Lock()
	stateDir := m.stateDir
	ws := m.workspace
	mcpCmdFn := m.mcpCmdFn
	m.mu.Unlock()

	modexExe := ""
	if mcpCmdFn != nil {
		if info := mcpCmdFn(stateDir); info != nil && strings.TrimSpace(info.Command) != "" {
			modexExe = info.Command
		}
	}
	if modexExe == "" {
		if p, err := exec.LookPath("modex"); err == nil && p != "" {
			modexExe = p
		} else {
			modexExe = "modex"
		}
	}

	_, _, written, err := InstallExtensionNativeHost(stateDir, modexExe, DefaultExtensionID, norm)
	if err != nil {
		return BrowserConnectResult{}, err
	}
	storeURL := ChromeWebStoreURL()
	openedURL, launched, launchErr := LaunchBrowserForExtension(norm, storeURL)
	if launchErr != nil {
		return BrowserConnectResult{}, launchErr
	}
	m.emitTabsUpdated()
	return BrowserConnectResult{
		OK:                true,
		BrowserID:         norm,
		BrowserName:       spec.name,
		ManifestInstalled: len(written) > 0,
		Launched:          launched,
		OpenedURL:         openedURL,
		ExtensionPath:     ExtensionDirHint(ws),
		StoreURL:          storeURL,
		Browser:           m.BrowserStatus(ctx),
	}, nil
}

func truncateSlug(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return strings.Trim(s[:maxLen], "-")
}

func (m *Manager) emitTabsUpdated() {
	st := m.BrowserStatus(context.Background())
	m.emit("computer/tabs/updated", st)
}

// StartInternalBrowser starts (or reuses) the headless persistent Chromium CDP instance.
func (m *Manager) StartInternalBrowser(ctx context.Context, initialURL string) (BrowserStatus, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return BrowserStatus{}, errors.New("computer use manager is closed")
	}
	if !m.cfg.Enabled {
		m.mu.Unlock()
		return BrowserStatus{}, ErrDisabled
	}
	if m.browser != nil && m.browser.Alive() {
		m.viewSource = ViewSourceBrowser
		m.browserFrozen = false
		if m.browserLease == LeaseNone {
			m.browserLease = LeaseAgent
		}
		m.mu.Unlock()
		if strings.TrimSpace(initialURL) != "" {
			_, _ = m.OpenBrowserTab(ctx, "user", BrowserSourceInternal, initialURL)
		}
		m.emitTabsUpdated()
		m.signalWake()
		return m.BrowserStatus(ctx), nil
	}
	persistent := m.cfg.PersistentBrowserProfile
	w, h := m.cfg.Width, m.cfg.Height
	stateDir := m.stateDir
	m.mu.Unlock()

	br, err := startInternalBrowser(ctx, stateDir, persistent, w, h, initialURL, func() {
		m.reconcileBrowserTabs()
		m.emitTabsUpdated()
		m.signalWake()
		m.notifyChange()
	}, m.handleBrowserTabOpened, m.handleBrowserTabClosed)
	if err != nil {
		return BrowserStatus{}, err
	}
	br.onScreencastFrame = m.handleScreencastFrame
	br.onLoadEvent = m.notifyTabLoaded

	m.mu.Lock()
	if m.closed || !m.cfg.Enabled || (m.browser != nil && m.browser.Alive()) {
		m.mu.Unlock()
		_ = br.Close()
		return m.BrowserStatus(ctx), nil
	}
	m.browser = br
	m.viewSource = ViewSourceBrowser
	m.browserFrozen = false
	m.browserLease = LeaseAgent
	m.hasLastHash = false
	m.lastFrame = nil
	tabs := br.ListTabs()
	if len(tabs) > 0 {
		m.activeTabID = tabs[0].ID
	}
	m.mu.Unlock()

	m.recordAction("browser", "user", "launch", -1, -1, "started internal persistent browser", "")
	m.emitTabsUpdated()
	m.bumpBurstFor(launchBurstDuration)
	m.notifyChange()
	return m.BrowserStatus(ctx), nil
}

// StopInternalBrowser shuts down the internal headless CDP browser cleanly.
func (m *Manager) StopInternalBrowser(_ context.Context, reason string) error {
	m.mu.Lock()
	br := m.browser
	m.browser = nil
	if strings.HasPrefix(m.activeTabID, "int:") {
		m.activeTabID = ""
		m.hasLastHash = false
		m.lastFrame = nil
	}
	if strings.HasPrefix(m.screencastTabID, "int:") {
		m.screencastTabID = ""
		m.lastScreencastAt = time.Time{}
	}
	for id := range m.lastSnapshot {
		if strings.HasPrefix(id, "int:") {
			delete(m.lastSnapshot, id)
		}
	}
	if m.handle != nil && m.viewSource == ViewSourceBrowser && m.bridge.ClientCount() == 0 {
		m.viewSource = ViewSourceSandbox
	}
	if m.handle == nil {
		m.browserFrozen = false
	}
	m.mu.Unlock()

	var err error
	if br != nil {
		err = br.Close()
		m.recordAction("browser", "user", "stop", -1, -1, defaultStr(reason, "stopped internal browser"), "")
	}
	m.emitTabsUpdated()
	m.signalWake()
	m.notifyChange()
	return err
}

// ClearBrowserProfile deletes the persistent internal browser profile directory (stopping internal browser first).
func (m *Manager) ClearBrowserProfile(ctx context.Context) error {
	_ = m.StopInternalBrowser(ctx, "clearing persistent browser profile")
	profDir := PersistentProfileDir(m.stateDir)
	if profDir == "" {
		return nil
	}
	if err := os.RemoveAll(profDir); err != nil {
		return err
	}
	m.emitTabsUpdated()
	return nil
}

// SetViewSource switches Computer View between "sandbox" and "browser" (optionally pinning tabID).
func (m *Manager) SetViewSource(source, tabID string) (BrowserStatus, error) {
	src := strings.ToLower(strings.TrimSpace(source))
	if src != ViewSourceSandbox && src != ViewSourceBrowser {
		return BrowserStatus{}, fmt.Errorf("invalid view source: %s", source)
	}
	m.mu.Lock()
	m.viewSource = src
	if strings.TrimSpace(tabID) != "" {
		m.activeTabID = strings.TrimSpace(tabID)
	}
	m.hasLastHash = false
	m.lastFrame = nil
	m.mu.Unlock()

	m.emitTabsUpdated()
	m.bumpBurst()
	return m.BrowserStatus(context.Background()), nil
}

// SelectBrowserTab pins the active tab shown in Computer View and targeted by default.
func (m *Manager) SelectBrowserTab(tabID string) (BrowserStatus, error) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return BrowserStatus{}, errors.New("tab_id is required")
	}
	if _, _, ok := ParseBrowserTabID(tabID); !ok {
		return BrowserStatus{}, fmt.Errorf("invalid tab_id: %s", tabID)
	}
	m.mu.Lock()
	m.browserFrozen = false
	m.activeTabID = tabID
	m.viewSource = ViewSourceBrowser
	m.hasLastHash = false
	m.lastFrame = nil
	m.mu.Unlock()

	m.emitTabsUpdated()
	m.bumpBurst()
	return m.BrowserStatus(context.Background()), nil
}

// AttachBrowserTab explicitly shares and attaches an extension tab (or selects an internal tab)
// in response to a user action, enforcing Zero-Trust domain guard checks on the raw tab URL.
func (m *Manager) AttachBrowserTab(ctx context.Context, tabID string) (BrowserStatus, error) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return BrowserStatus{}, errors.New("tab_id is required")
	}
	src, rawID, ok := ParseBrowserTabID(tabID)
	if !ok {
		return BrowserStatus{}, fmt.Errorf("invalid tab_id: %s", tabID)
	}
	m.mu.Lock()
	enabled := m.cfg.Enabled
	extEnabled := m.cfg.BrowserExtensionEnabled
	deny := append([]string(nil), m.cfg.DomainDenylist...)
	allow := append([]string(nil), m.cfg.DomainAllowlist...)
	br := m.browser
	m.mu.Unlock()
	if !enabled {
		return BrowserStatus{}, ErrDisabled
	}
	if src == BrowserSourceExtension {
		if !extEnabled {
			return BrowserStatus{}, errors.New("browser_extension_disabled: Chrome Companion extension is disabled in Host Settings")
		}
		if m.bridge == nil || m.bridge.ClientCount() == 0 {
			return BrowserStatus{}, errors.New("browser_extension_offline: Chrome Companion extension is not connected")
		}
		rawURL := ""
		found := false
		for _, rt := range m.bridge.Tabs() {
			if rt.ID == tabID {
				rawURL = rt.URL
				found = true
				break
			}
		}
		if !found {
			return BrowserStatus{}, fmt.Errorf("tab_not_found: tab %s is not open", tabID)
		}
		if err := CheckDomainAllowed(rawURL, deny, allow); err != nil {
			return BrowserStatus{}, err
		}
		if err := m.bridge.AttachTab(ctx, rawID); err != nil {
			return BrowserStatus{}, err
		}
	} else {
		if br == nil || !br.Alive() {
			return BrowserStatus{}, errors.New("internal_browser_stopped: internal browser is not running")
		}
		rawURL := ""
		found := false
		for _, rt := range br.ListTabs() {
			if rt.ID == tabID {
				rawURL = rt.URL
				found = true
				break
			}
		}
		if !found {
			return BrowserStatus{}, fmt.Errorf("tab_not_found: tab %s is not open", tabID)
		}
		if err := CheckDomainAllowed(rawURL, deny, allow); err != nil {
			return BrowserStatus{}, err
		}
	}
	m.mu.Lock()
	m.browserFrozen = false
	delete(m.agentControlledTabs, tabID)
	m.activeTabID = tabID
	m.viewSource = ViewSourceBrowser
	m.hasLastHash = false
	m.lastFrame = nil
	m.mu.Unlock()

	m.emitTabsUpdated()
	m.bumpBurst()
	return m.BrowserStatus(ctx), nil
}

func (m *Manager) isTabStreamable(tabID string) bool {
	src, _, ok := ParseBrowserTabID(tabID)
	if !ok {
		return false
	}
	if src == BrowserSourceInternal {
		return true
	}
	if m.bridge == nil {
		return false
	}
	for _, t := range m.bridge.Tabs() {
		if t.ID == tabID {
			return t.Shared || t.Attached
		}
	}
	return false
}

// hasStreamableBrowserTab reports whether the active browser tab is safe to stream passively
// without triggering Chrome's debugger attach. Callers must NOT hold m.mu.
func (m *Manager) hasStreamableBrowserTab() bool {
	st := m.BrowserStatus(context.Background())
	if st.ActiveTabID == "" {
		return false
	}
	src, _, ok := ParseBrowserTabID(st.ActiveTabID)
	if !ok {
		return false
	}
	if src == BrowserSourceInternal {
		return st.InternalRunning
	}
	for _, t := range st.Tabs {
		if t.ID == st.ActiveTabID {
			return t.Shared || t.Attached
		}
	}
	return false
}

// OpenBrowserTab opens a new tab in either "extension" or "internal" (auto-starting internal if needed).
func (m *Manager) OpenBrowserTab(ctx context.Context, actor, source, rawURL string) (BrowserTab, error) {
	m.mu.Lock()
	enabled := m.cfg.Enabled
	frozen := m.browserFrozen
	extEnabled := m.cfg.BrowserExtensionEnabled
	m.mu.Unlock()
	if !enabled {
		return BrowserTab{}, ErrDisabled
	}
	if frozen {
		return BrowserTab{}, ErrFrozen
	}
	if strings.TrimSpace(rawURL) != "" {
		if err := ValidateAppURL(rawURL); err != nil {
			return BrowserTab{}, err
		}
		m.mu.Lock()
		deny := append([]string(nil), m.cfg.DomainDenylist...)
		allow := append([]string(nil), m.cfg.DomainAllowlist...)
		m.mu.Unlock()
		if err := CheckDomainAllowed(rawURL, deny, allow); err != nil {
			return BrowserTab{}, err
		}
	}

	src := strings.ToLower(strings.TrimSpace(source))
	if src == "" {
		if extEnabled && m.bridge.ClientCount() > 0 {
			src = BrowserSourceExtension
		} else {
			src = BrowserSourceInternal
		}
	}

	var tab BrowserTab
	var err error
	switch src {
	case BrowserSourceExtension:
		if !extEnabled {
			return BrowserTab{}, errors.New("browser_extension_disabled: Chrome Companion extension is disabled in Host Settings")
		}
		tab, err = m.bridge.OpenTab(ctx, rawURL)
	case BrowserSourceInternal:
		m.mu.Lock()
		br := m.browser
		m.mu.Unlock()
		if br == nil || !br.Alive() {
			if _, serr := m.StartInternalBrowser(ctx, rawURL); serr != nil {
				return BrowserTab{}, serr
			}
			st := m.BrowserStatus(ctx)
			for _, t := range st.Tabs {
				if t.Source == BrowserSourceInternal {
					return t, nil
				}
			}
			return BrowserTab{}, errors.New("internal browser started but no tab found")
		}
		tab, err = br.OpenTab(ctx, rawURL)
	default:
		return BrowserTab{}, fmt.Errorf("invalid browser source: %s", source)
	}
	if err != nil {
		return BrowserTab{}, err
	}
	m.mu.Lock()
	if actor == "agent" && tab.Source == BrowserSourceExtension {
		if m.agentControlledTabs == nil {
			m.agentControlledTabs = make(map[string]bool)
		}
		m.agentControlledTabs[tab.ID] = true
	}
	m.activeTabID = tab.ID
	m.viewSource = ViewSourceBrowser
	m.hasLastHash = false
	m.lastFrame = nil
	m.mu.Unlock()
	m.recordAction(tab.ID, actor, "launch", -1, -1, fmt.Sprintf("opened %s tab %s", tab.Source, sanitizeActionText(tab.URL, 64)), "")
	m.emitTabsUpdated()
	m.bumpBurstFor(launchBurstDuration)
	return tab, nil
}

// CloseBrowserTab closes an internal tab or detaches/closes an extension tab per config.
func (m *Manager) CloseBrowserTab(ctx context.Context, tabID string) error {
	src, rawID, ok := ParseBrowserTabID(tabID)
	if !ok {
		return fmt.Errorf("invalid tab_id: %s", tabID)
	}
	var err error
	if src == BrowserSourceExtension {
		m.mu.Lock()
		closeAction := m.cfg.ExtensionTabCloseAction
		m.mu.Unlock()
		if closeAction == ExtensionTabCloseActionClose {
			err = m.bridge.CloseTab(ctx, rawID)
		} else {
			err = m.bridge.DetachTab(ctx, rawID)
		}
	} else {
		m.mu.Lock()
		br := m.browser
		m.mu.Unlock()
		if br != nil && br.Alive() {
			err = br.CloseTab(ctx, rawID)
		}
	}
	m.mu.Lock()
	delete(m.browserRefs, tabID)
	delete(m.agentControlledTabs, tabID)
	delete(m.recentChildTabs, tabID)
	for k, v := range m.recentChildTabs {
		if v.TabID == tabID {
			delete(m.recentChildTabs, k)
		}
	}
	if m.activeTabID == tabID {
		m.activeTabID = ""
		m.hasLastHash = false
		m.lastFrame = nil
	}
	if m.screencastTabID == tabID {
		m.screencastTabID = ""
		m.lastScreencastAt = time.Time{}
	}
	delete(m.lastSnapshot, tabID)
	m.mu.Unlock()
	m.reconcileBrowserTabs()
	m.emitTabsUpdated()
	return err
}

// NavigateBrowserTab navigates a unified browser tab to a validated http/https URL.
func (m *Manager) NavigateBrowserTab(ctx context.Context, actor, tabID, rawURL string) error {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, actor == "agent")
	if err != nil {
		return err
	}
	m.mu.Lock()
	deny := append([]string(nil), m.cfg.DomainDenylist...)
	allow := append([]string(nil), m.cfg.DomainAllowlist...)
	m.mu.Unlock()
	if err := CheckDomainAllowed(rawURL, deny, allow); err != nil {
		return err
	}
	prevURL, _, _ := m.lookupBrowserTabMeta(resolvedID)
	if err := cdpNavigateTab(ctx, caller, resolvedID, rawURL); err != nil {
		return err
	}
	waitURLChange := strings.TrimSpace(rawURL) != strings.TrimSpace(prevURL)
	cdpSettleAfterActionWithWake(ctx, caller, resolvedID, prevURL, 1000*time.Millisecond, waitURLChange, m.tabLoadChan(resolvedID))
	thumb := m.cachedTabOverviewThumbnail(resolvedID, -1, -1)
	m.recordBrowserAction(resolvedID, actor, "navigate", -1, -1, "navigate "+sanitizeActionText(rawURL, 72), thumb)
	m.emitTabsUpdated()
	m.bumpBurstFor(launchBurstDuration)
	return nil
}

// ObserveBrowserTab snapshots @eN interactive elements and optionally attaches a JPEG screenshot.
func (m *Manager) ObserveBrowserTab(ctx context.Context, tabID string, includeScreenshot bool) (BrowserObservation, error) {
	return m.ObserveBrowserTabWithOptions(ctx, tabID, BrowserObserveOptions{IncludeScreenshot: includeScreenshot})
}

// ObserveBrowserTabWithOptions snapshots @eN interactive elements (or structured full-text reader mode)
// and optionally captures a compact JPEG screenshot in parallel.
func (m *Manager) ObserveBrowserTabWithOptions(ctx context.Context, tabID string, opts BrowserObserveOptions) (BrowserObservation, error) {
	caller, resolvedID, err := m.requireBrowserCaller("agent", tabID, false)
	if err != nil {
		return BrowserObservation{}, err
	}
	m.mu.Lock()
	q := m.cfg.StreamJPEGQuality
	maxB := m.cfg.MaxFrameBytes
	m.mu.Unlock()
	if q <= 0 || q > 58 {
		q = 58
	}
	if maxB <= 0 || maxB > 98304 {
		maxB = 98304
	}

	var (
		obs        BrowserObservation
		refs       map[string]BrowserElementRef
		snapErr    error
		shotData   []byte
		shotW      int
		shotH      int
		shotErr    error
		tookShot   = opts.IncludeScreenshot && !opts.FullText
	)
	if tookShot {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			obs, refs, snapErr = cdpSnapshotTabWithOptions(ctx, caller, resolvedID, opts)
		}()
		go func() {
			defer wg.Done()
			shotData, shotW, shotH, shotErr = cdpCaptureTabJPEGWithOptions(ctx, caller, resolvedID, q, maxB, true)
		}()
		wg.Wait()
	} else {
		obs, refs, snapErr = cdpSnapshotTabWithOptions(ctx, caller, resolvedID, opts)
	}
	if snapErr != nil {
		return BrowserObservation{}, snapErr
	}
	src, _, _ := ParseBrowserTabID(resolvedID)
	obs.Source = src

	fullSnap := obs.Snapshot
	m.mu.Lock()
	m.browserRefs[resolvedID] = refs
	prevSnap := m.lastSnapshot[resolvedID]
	if !opts.FullText && opts.Selector == "" {
		if m.lastSnapshot == nil {
			m.lastSnapshot = make(map[string]cachedBrowserSnapshot)
		}
		m.lastSnapshot[resolvedID] = cachedBrowserSnapshot{
			URL:      obs.URL,
			Snapshot: fullSnap,
			At:       m.nowFn(),
		}
	}
	m.mu.Unlock()
	if opts.Diff && !opts.FullText && opts.Selector == "" {
		if delta, ok := computeBrowserSnapshotDelta(prevSnap.URL, prevSnap.Snapshot, obs.URL, fullSnap); ok {
			obs.Snapshot = delta
		}
	}

	overviewThumb := ""
	if tookShot && shotErr == nil && len(shotData) > 0 {
		overviewThumb, _ = RenderOverviewThumbnailFromJPEG(shotData, OverviewThumbnailWidth, -1, -1)
		m.mu.Lock()
		m.frameSeq++
		seq := m.frameSeq
		f := Frame{
			Seq:         seq,
			SessionID:   resolvedID,
			MimeType:    "image/jpeg",
			Width:       shotW,
			Height:      shotH,
			DataBase64:  base64.StdEncoding.EncodeToString(shotData),
			ByteSize:    len(shotData),
			TimestampMs: m.nowFn().UnixMilli(),
		}
		m.lastFrame = &f
		m.lastFrameHash = sha256.Sum256(shotData)
		m.hasLastHash = true
		m.lastOverviewThumb = overviewThumb
		m.lastOverviewSeq = seq
		m.mu.Unlock()
		obs.Frame = &f
	}
	if overviewThumb == "" {
		overviewThumb = m.cachedTabOverviewThumbnail(resolvedID, -1, -1)
	}
	obsSummary := "observe"
	if strings.TrimSpace(obs.Title) != "" {
		obsSummary = "observe " + sanitizeActionText(obs.Title, 48)
	}
	m.recordBrowserActionWithMeta(resolvedID, "agent", "observe", -1, -1, obsSummary, overviewThumb, obs.URL, obs.Title, "", nil)
	if strings.TrimSpace(tabID) != "" {
		m.mu.Lock()
		child, hasChild := m.recentChildTabs[resolvedID]
		fresh := hasChild && m.nowFn().Sub(child.CreatedAt) <= 20*time.Second
		m.mu.Unlock()
		if fresh && child.TabID != "" && child.TabID != resolvedID {
			st := m.BrowserStatus(ctx)
			for _, t := range st.Tabs {
				if t.ID == child.TabID {
					title := t.Title
					if title == "" {
						title = child.Title
					}
					url := t.URL
					if url == "" {
						url = child.URL
					}
					note := fmt.Sprintf("[Note: A click on this tab recently opened child tab %s (title=%q, url=%s), which is now the active tab. Call browser_observe with tab_id=%q instead of re-clicking here.]\n\n", child.TabID, title, url, child.TabID)
					obs.Snapshot = note + obs.Snapshot
					break
				}
			}
		}
	}
	return obs, nil
}

// ClickBrowserTab clicks an @eN element ref from the last observe snapshot or normalized (x,y).
func (m *Manager) ClickBrowserTab(ctx context.Context, actor, tabID, ref string, nx, ny int, button string, count int) (ActionEvent, error) {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return ActionEvent{}, err
	}
	var (
		px, py int
		label  string
		newTab bool
	)
	if r := strings.TrimSpace(ref); r != "" {
		m.mu.Lock()
		el, ok := m.browserRefs[resolvedID][r]
		m.mu.Unlock()
		if !ok {
			return ActionEvent{}, fmt.Errorf("unknown element ref %q; call browser_observe first", r)
		}
		px = el.X + el.Width/2
		py = el.Y + el.Height/2
		nx, ny = el.CenterX, el.CenterY
		newTab = el.NewTab
		label = fmt.Sprintf("click %s (%s)", r, sanitizeActionText(el.Name, 32))
	} else {
		vw, vh := cdpViewportSize(ctx, caller, resolvedID)
		px, py, err = NormToPixel(nx, ny, vw, vh)
		if err != nil {
			return ActionEvent{}, err
		}
		label = fmt.Sprintf("click (%d, %d)", nx, ny)
	}
	if actor == "agent" && m.autoTakeoverEnabled() {
		if r := strings.TrimSpace(ref); r != "" {
			if phrase, hit := DetectSensitiveActionPhrase(label); hit {
				reason := fmt.Sprintf("Sensitive action detected (%q) — human confirmation required", phrase)
				m.triggerBrowserTakeover(resolvedID, reason)
				return ActionEvent{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
			}
		}
		if reason, sensitive := cdpInspectSensitiveTarget(ctx, caller, resolvedID, px, py, true, true); sensitive {
			m.triggerBrowserTakeover(resolvedID, reason)
			return ActionEvent{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
		}
	}
	waitCh := m.registerTabWaiter(resolvedID)
	defer m.unregisterTabWaiter(resolvedID, waitCh)
	if err := cdpMouseClick(ctx, caller, resolvedID, px, py, button, count); err != nil {
		return ActionEvent{}, err
	}
	waitDur := 50 * time.Millisecond
	if newTab {
		waitDur = 450 * time.Millisecond
	}
	opened := m.awaitSpawnedChildTab(ctx, waitCh, waitDur, resolvedID)
	if opened != nil {
		label = fmt.Sprintf("%s -> opened new tab %s", label, opened.TabID)
	} else {
		cdpSettleAfterActionWithWake(ctx, caller, resolvedID, "", 450*time.Millisecond, false, m.tabLoadChan(resolvedID))
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, nx, ny)
	evt := m.recordBrowserActionWithMeta(resolvedID, actor, "click", nx, ny, label, thumb, "", "", "", opened)
	m.bumpBurst()
	return evt, nil
}

// TypeBrowserTab optionally focuses an @eN element ref and inserts literal text via CDP.
func (m *Manager) TypeBrowserTab(ctx context.Context, actor, tabID, ref, text string, clear bool) (ActionEvent, error) {
	return m.TypeBrowserTabWithSubmit(ctx, actor, tabID, ref, text, clear, false)
}

// TypeBrowserTabWithSubmit inserts literal text and optionally presses Enter + settles in one call.
func (m *Manager) TypeBrowserTabWithSubmit(ctx context.Context, actor, tabID, ref, text string, clear, submit bool) (ActionEvent, error) {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return ActionEvent{}, err
	}
	if r := strings.TrimSpace(ref); r != "" {
		m.mu.Lock()
		el, ok := m.browserRefs[resolvedID][r]
		m.mu.Unlock()
		if !ok {
			return ActionEvent{}, fmt.Errorf("unknown element ref %q; call browser_observe first", r)
		}
		px := el.X + el.Width/2
		py := el.Y + el.Height/2
		if actor == "agent" && m.autoTakeoverEnabled() {
			if reason, sensitive := cdpInspectSensitiveTarget(ctx, caller, resolvedID, px, py, true, false); sensitive {
				m.triggerBrowserTakeover(resolvedID, reason)
				return ActionEvent{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
			}
		}
		if err := cdpMouseClick(ctx, caller, resolvedID, px, py, "left", 1); err != nil {
			return ActionEvent{}, err
		}
		if clear {
			_ = cdpKeyCombo(ctx, caller, resolvedID, "ctrl+a")
			_ = cdpKeyCombo(ctx, caller, resolvedID, "BackSpace")
		}
	} else if actor == "agent" && m.autoTakeoverEnabled() {
		if reason, sensitive := cdpInspectSensitiveTarget(ctx, caller, resolvedID, 0, 0, false, false); sensitive {
			m.triggerBrowserTakeover(resolvedID, reason)
			return ActionEvent{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
		}
	}
	if err := cdpInsertText(ctx, caller, resolvedID, text); err != nil {
		return ActionEvent{}, err
	}
	label := fmt.Sprintf("type %d chars", len([]rune(text)))
	var opened *spawnedChildTab
	if submit {
		waitCh := m.registerTabWaiter(resolvedID)
		defer m.unregisterTabWaiter(resolvedID, waitCh)
		prevURL, _, _ := m.lookupBrowserTabMeta(resolvedID)
		if err := cdpKeyCombo(ctx, caller, resolvedID, "Return"); err != nil {
			return ActionEvent{}, err
		}
		label += " + Enter"
		opened = m.awaitSpawnedChildTab(ctx, waitCh, 180*time.Millisecond, resolvedID)
		if opened != nil {
			label = fmt.Sprintf("%s -> opened new tab %s", label, opened.TabID)
		} else {
			cdpSettleAfterActionWithWake(ctx, caller, resolvedID, prevURL, 800*time.Millisecond, false, m.tabLoadChan(resolvedID))
		}
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, -1, -1)
	evt := m.recordBrowserActionWithMeta(resolvedID, actor, "type", -1, -1, label, thumb, "", "", "", opened)
	m.bumpBurst()
	return evt, nil
}

// BatchBrowserActions executes 1..8 sequential browser steps in one host RPC/MCP round-trip,
// enforcing Domain Guard, rate limit, step budget, and sensitive-action Auto-Takeover on every step.
func (m *Manager) BatchBrowserActions(ctx context.Context, actor, tabID string, steps []BrowserBatchStep, includeSnapshot bool) (BrowserBatchResult, error) {
	if len(steps) == 0 || len(steps) > 8 {
		return BrowserBatchResult{}, errors.New("steps must contain between 1 and 8 items")
	}
	curTab := strings.TrimSpace(tabID)
	res := BrowserBatchResult{
		TabID:      curTab,
		TotalSteps: len(steps),
		Steps:      make([]BrowserBatchStepResult, 0, len(steps)),
	}
	for i, step := range steps {
		act := strings.ToLower(strings.TrimSpace(step.Action))
		sr := BrowserBatchStepResult{Index: i + 1, Action: act}
		var (
			stepErr error
			opened  string
		)
		switch act {
		case "click":
			evt, err := m.ClickBrowserTab(ctx, actor, curTab, step.Ref, step.X, step.Y, step.Button, step.Count)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = evt.Summary
				opened = evt.OpenedTabID
				curTab = evt.SessionID
			}
		case "type":
			evt, err := m.TypeBrowserTabWithSubmit(ctx, actor, curTab, step.Ref, step.Text, step.Clear, step.Submit)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = evt.Summary
				opened = evt.OpenedTabID
				curTab = evt.SessionID
			}
		case "key":
			evt, err := m.KeyBrowserTab(ctx, actor, curTab, step.Keys)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = evt.Summary
				opened = evt.OpenedTabID
				curTab = evt.SessionID
			}
		case "scroll":
			evt, err := m.ScrollBrowserTab(ctx, actor, curTab, step.X, step.Y, step.DeltaX, step.DeltaY)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = evt.Summary
				curTab = evt.SessionID
			}
		case "navigate":
			stepErr = m.NavigateBrowserTab(ctx, actor, curTab, step.URL)
			if stepErr == nil {
				sr.OK = true
				sr.Summary = "navigate " + sanitizeActionText(step.URL, 64)
			}
		case "select":
			sel, err := m.SelectBrowserOption(ctx, actor, curTab, step.Ref, step.Values, step.Labels)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = sel.Event.Summary
				curTab = sel.TabID
			}
		case "wait":
			wr, err := m.WaitBrowserTab(ctx, curTab, step.Text, step.Selector, step.URLContains, step.ReadyState, step.TimeoutMs)
			stepErr = err
			if err == nil {
				sr.OK = true
				sr.Summary = fmt.Sprintf("wait matched (%dms)", wr.ElapsedMs)
			}
		default:
			stepErr = fmt.Errorf("unsupported batch action %q", act)
		}
		if opened != "" {
			sr.OpenedTabID = opened
			res.OpenedTabID = opened
			curTab = opened
		}
		if stepErr != nil {
			sr.OK = false
			sr.Error = stepErr.Error()
			res.Steps = append(res.Steps, sr)
			res.FailedStep = i + 1
			res.Error = stepErr.Error()
			res.TabID = curTab
			return res, nil
		}
		res.Steps = append(res.Steps, sr)
		res.CompletedSteps = i + 1
	}
	res.TabID = curTab
	if includeSnapshot {
		if obs, oerr := m.ObserveBrowserTabWithOptions(ctx, curTab, BrowserObserveOptions{IncludeScreenshot: false, Diff: true}); oerr == nil {
			res.TabID = obs.TabID
			res.FinalURL = obs.URL
			res.Title = obs.Title
			res.Snapshot = obs.Snapshot
		}
	}
	return res, nil
}

// KeyBrowserTab sends a validated keyboard shortcut to the active browser tab.
func (m *Manager) KeyBrowserTab(ctx context.Context, actor, tabID, keys string) (ActionEvent, error) {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return ActionEvent{}, err
	}
	var waitCh chan spawnedChildTab
	isEnter := strings.EqualFold(strings.TrimSpace(keys), "Return") || strings.EqualFold(strings.TrimSpace(keys), "Enter")
	if isEnter {
		waitCh = m.registerTabWaiter(resolvedID)
		defer m.unregisterTabWaiter(resolvedID, waitCh)
	}
	if err := cdpKeyCombo(ctx, caller, resolvedID, keys); err != nil {
		return ActionEvent{}, err
	}
	label := "key " + keys
	var opened *spawnedChildTab
	if isEnter {
		opened = m.awaitSpawnedChildTab(ctx, waitCh, 180*time.Millisecond, resolvedID)
		if opened != nil {
			label = fmt.Sprintf("%s -> opened new tab %s", label, opened.TabID)
		}
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, -1, -1)
	evt := m.recordBrowserActionWithMeta(resolvedID, actor, "key", -1, -1, label, thumb, "", "", "", opened)
	m.bumpBurst()
	return evt, nil
}

// ScrollBrowserTab dispatches a CDP mouse wheel event at normalized coordinates.
func (m *Manager) ScrollBrowserTab(ctx context.Context, actor, tabID string, nx, ny, dx, dy int) (ActionEvent, error) {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return ActionEvent{}, err
	}
	vw, vh := cdpViewportSize(ctx, caller, resolvedID)
	px, py, err := NormToPixel(nx, ny, vw, vh)
	if err != nil {
		return ActionEvent{}, err
	}
	if err := cdpMouseWheel(ctx, caller, resolvedID, px, py, dx, dy); err != nil {
		return ActionEvent{}, err
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, nx, ny)
	evt := m.recordBrowserAction(resolvedID, actor, "scroll", nx, ny, fmt.Sprintf("scroll (%d,%d) dx=%d dy=%d", nx, ny, dx, dy), thumb)
	m.bumpBurst()
	return evt, nil
}

// WaitBrowserTab polls a browser tab until text, CSS selector, URL substring, and/or readyState matches.
func (m *Manager) WaitBrowserTab(ctx context.Context, tabID, text, selector, urlContains, readyState string, timeoutMs int) (BrowserWaitResult, error) {
	caller, resolvedID, err := m.requireBrowserCaller("agent", tabID, false)
	if err != nil {
		return BrowserWaitResult{}, err
	}
	return cdpWaitForCondition(ctx, caller, resolvedID, text, selector, urlContains, readyState, timeoutMs)
}

// SelectBrowserOption chooses one or more <option> entries in a <select> identified by @eN ref.
func (m *Manager) SelectBrowserOption(ctx context.Context, actor, tabID, ref string, values, labels []string) (BrowserSelectResult, error) {
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return BrowserSelectResult{}, err
	}
	r := strings.TrimSpace(ref)
	if r == "" {
		return BrowserSelectResult{}, errors.New("ref is required for browser_select")
	}
	if len(values) == 0 && len(labels) == 0 {
		return BrowserSelectResult{}, errors.New("values or labels is required for browser_select")
	}
	m.mu.Lock()
	el, ok := m.browserRefs[resolvedID][r]
	m.mu.Unlock()
	if !ok {
		return BrowserSelectResult{}, fmt.Errorf("unknown element ref %q; call browser_observe first", r)
	}
	px := el.X + el.Width/2
	py := el.Y + el.Height/2
	selected, err := cdpSelectOption(ctx, caller, resolvedID, px, py, values, labels)
	if err != nil {
		return BrowserSelectResult{}, err
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, el.CenterX, el.CenterY)
	evt := m.recordBrowserAction(resolvedID, actor, "select", el.CenterX, el.CenterY, fmt.Sprintf("select %s -> %s", r, sanitizeActionText(strings.Join(selected, ", "), 48)), thumb)
	m.bumpBurst()
	return BrowserSelectResult{TabID: resolvedID, Ref: r, Selected: selected, Event: evt}, nil
}

// FillBrowserForm updates 1..20 form fields in one call and optionally clicks submitRef.
func (m *Manager) FillBrowserForm(ctx context.Context, actor, tabID string, fields []BrowserFormField, submitRef string) (BrowserFillFormResult, error) {
	if len(fields) == 0 || len(fields) > 20 {
		return BrowserFillFormResult{}, errors.New("fields must contain between 1 and 20 items")
	}
	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return BrowserFillFormResult{}, err
	}
	// Validate every ref upfront so partial mutations are avoided on stale snapshots.
	m.mu.Lock()
	refMap := m.browserRefs[resolvedID]
	resolvedFields := make([]BrowserElementRef, len(fields))
	for i, f := range fields {
		r := strings.TrimSpace(f.Ref)
		if r == "" {
			m.mu.Unlock()
			return BrowserFillFormResult{}, fmt.Errorf("fields[%d].ref is required", i)
		}
		el, ok := refMap[r]
		if !ok {
			m.mu.Unlock()
			return BrowserFillFormResult{}, fmt.Errorf("unknown element ref %q; call browser_observe first", r)
		}
		resolvedFields[i] = el
	}
	submitKey := strings.TrimSpace(submitRef)
	var submitEl BrowserElementRef
	hasSubmit := false
	if submitKey != "" {
		el, ok := refMap[submitKey]
		if !ok {
			m.mu.Unlock()
			return BrowserFillFormResult{}, fmt.Errorf("unknown submit_ref %q; call browser_observe first", submitKey)
		}
		submitEl = el
		hasSubmit = true
	}
	m.mu.Unlock()

	filled := 0
	lastNX, lastNY := -1, -1
	autoTakeover := actor == "agent" && m.autoTakeoverEnabled()
	if autoTakeover {
		for _, el := range resolvedFields {
			if reason, sensitive := cdpInspectSensitiveTarget(ctx, caller, resolvedID, el.X+el.Width/2, el.Y+el.Height/2, true, false); sensitive {
				m.triggerBrowserTakeover(resolvedID, reason)
				return BrowserFillFormResult{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
			}
		}
		if hasSubmit {
			if phrase, hit := DetectSensitiveActionPhrase(submitEl.Name); hit {
				reason := fmt.Sprintf("Sensitive action detected (%q) — human confirmation required", phrase)
				m.triggerBrowserTakeover(resolvedID, reason)
				return BrowserFillFormResult{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
			}
			if reason, sensitive := cdpInspectSensitiveTarget(ctx, caller, resolvedID, submitEl.X+submitEl.Width/2, submitEl.Y+submitEl.Height/2, true, true); sensitive {
				m.triggerBrowserTakeover(resolvedID, reason)
				return BrowserFillFormResult{}, fmt.Errorf("auto_takeover_triggered: %s", reason)
			}
		}
	}
	for i, f := range fields {
		el := resolvedFields[i]
		px := el.X + el.Width/2
		py := el.Y + el.Height/2
		lastNX, lastNY = el.CenterX, el.CenterY
		if f.Check != nil {
			cur, ok := cdpReadCheckedAt(ctx, caller, resolvedID, px, py)
			if !ok || cur != *f.Check {
				if err := cdpMouseClick(ctx, caller, resolvedID, px, py, "left", 1); err != nil {
					return BrowserFillFormResult{}, err
				}
			}
			filled++
			continue
		}
		if err := cdpMouseClick(ctx, caller, resolvedID, px, py, "left", 1); err != nil {
			return BrowserFillFormResult{}, err
		}
		if f.Clear {
			_ = cdpKeyCombo(ctx, caller, resolvedID, "ctrl+a")
			_ = cdpKeyCombo(ctx, caller, resolvedID, "BackSpace")
		}
		txt := f.Text
		if txt == "" {
			txt = f.Value
		}
		if err := cdpInsertText(ctx, caller, resolvedID, txt); err != nil {
			return BrowserFillFormResult{}, err
		}
		filled++
	}

	var opened *spawnedChildTab
	if hasSubmit {
		lastNX, lastNY = submitEl.CenterX, submitEl.CenterY
		waitCh := m.registerTabWaiter(resolvedID)
		defer m.unregisterTabWaiter(resolvedID, waitCh)
		if err := cdpMouseClick(ctx, caller, resolvedID, submitEl.X+submitEl.Width/2, submitEl.Y+submitEl.Height/2, "left", 1); err != nil {
			return BrowserFillFormResult{}, err
		}
		waitDur := 150 * time.Millisecond
		if submitEl.NewTab {
			waitDur = 450 * time.Millisecond
		}
		opened = m.awaitSpawnedChildTab(ctx, waitCh, waitDur, resolvedID)
		if opened == nil {
			cdpSettleAfterAction(ctx, caller, resolvedID, "", 800*time.Millisecond, false)
		}
	}

	label := fmt.Sprintf("fill %d fields", filled)
	if hasSubmit {
		label += " + submit " + submitKey
	}
	if opened != nil {
		label = fmt.Sprintf("%s -> opened new tab %s", label, opened.TabID)
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, lastNX, lastNY)
	evt := m.recordBrowserActionWithMeta(resolvedID, actor, "fill_form", lastNX, lastNY, label, thumb, "", "", "", opened)
	res := BrowserFillFormResult{
		TabID:       resolvedID,
		FilledCount: filled,
		Submitted:   hasSubmit,
		Event:       evt,
	}
	if opened != nil {
		res.OpenedTabID = opened.TabID
		res.OpenedTabURL = opened.URL
		res.OpenedTabTitle = opened.Title
	}
	m.bumpBurst()
	return res, nil
}

// UploadBrowserFiles attaches 1..10 regular workspace-confined files to an <input type="file"> ref.
func (m *Manager) UploadBrowserFiles(ctx context.Context, actor, tabID, ref string, files []string) (BrowserUploadResult, error) {
	r := strings.TrimSpace(ref)
	if r == "" {
		return BrowserUploadResult{}, errors.New("ref is required for browser_upload")
	}
	if len(files) == 0 || len(files) > 10 {
		return BrowserUploadResult{}, errors.New("files must contain between 1 and 10 paths")
	}
	m.mu.Lock()
	ws := m.workspace
	m.mu.Unlock()
	if strings.TrimSpace(ws) == "" {
		return BrowserUploadResult{}, errors.New("forbidden_path: workspace root is not configured for file upload")
	}
	wsReal, err := filepath.EvalSymlinks(ws)
	if err != nil {
		return BrowserUploadResult{}, fmt.Errorf("forbidden_path: workspace root unavailable: %w", err)
	}
	wsReal = filepath.Clean(wsReal)

	safeFiles := make([]string, 0, len(files))
	relNames := make([]string, 0, len(files))
	for _, raw := range files {
		candidate := strings.TrimSpace(raw)
		if candidate == "" || strings.ContainsRune(candidate, 0) {
			return BrowserUploadResult{}, errors.New("forbidden_path: invalid file path")
		}
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(wsReal, candidate)
		}
		realPath, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return BrowserUploadResult{}, fmt.Errorf("forbidden_path: cannot resolve %q: %w", raw, err)
		}
		realPath = filepath.Clean(realPath)
		rel, err := filepath.Rel(wsReal, realPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return BrowserUploadResult{}, fmt.Errorf("forbidden_path: %q escapes workspace root", raw)
		}
		info, err := os.Stat(realPath)
		if err != nil || !info.Mode().IsRegular() {
			return BrowserUploadResult{}, fmt.Errorf("forbidden_path: %q is not a regular file", raw)
		}
		safeFiles = append(safeFiles, realPath)
		relNames = append(relNames, filepath.ToSlash(rel))
	}

	caller, resolvedID, err := m.requireBrowserCaller(actor, tabID, true)
	if err != nil {
		return BrowserUploadResult{}, err
	}
	m.mu.Lock()
	el, ok := m.browserRefs[resolvedID][r]
	m.mu.Unlock()
	if !ok {
		return BrowserUploadResult{}, fmt.Errorf("unknown element ref %q; call browser_observe first", r)
	}
	if err := cdpUploadFiles(ctx, caller, resolvedID, el.X+el.Width/2, el.Y+el.Height/2, safeFiles); err != nil {
		return BrowserUploadResult{}, err
	}
	thumb := m.cachedTabOverviewThumbnail(resolvedID, el.CenterX, el.CenterY)
	evt := m.recordBrowserAction(resolvedID, actor, "upload", el.CenterX, el.CenterY, fmt.Sprintf("upload %d file(s) to %s", len(safeFiles), r), thumb)
	m.bumpBurst()
	return BrowserUploadResult{
		TabID:     resolvedID,
		Ref:       r,
		FileCount: len(safeFiles),
		Files:     relNames,
		Event:     evt,
	}, nil
}

func (m *Manager) lookupBrowserTabMeta(tabID string) (tabURL, tabTitle, brand string) {
	st := m.BrowserStatus(context.Background())
	for _, t := range st.Tabs {
		if t.ID == tabID {
			brand = NormalizeBrowserBrand(t.Brand)
			if brand == "" {
				if t.Source == BrowserSourceExtension {
					brand = "chrome"
				} else {
					brand = BrowserSourceInternal
				}
			}
			return t.URL, t.Title, brand
		}
	}
	if src, _, ok := ParseBrowserTabID(tabID); ok {
		if src == BrowserSourceExtension {
			return "", "", "chrome"
		}
		return "", "", BrowserSourceInternal
	}
	return "", "", ""
}

func (m *Manager) cachedTabOverviewThumbnail(tabID string, nx, ny int) string {
	m.mu.Lock()
	fr := m.lastFrame
	var b64 string
	var seq uint64
	if fr != nil && fr.SessionID == tabID && fr.DataBase64 != "" {
		if nx < 0 && ny < 0 && m.lastOverviewSeq == fr.Seq && m.lastOverviewThumb != "" {
			cached := m.lastOverviewThumb
			m.mu.Unlock()
			return cached
		}
		b64 = fr.DataBase64
		seq = fr.Seq
	}
	m.mu.Unlock()
	if b64 == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return ""
	}
	thumb, err := RenderOverviewThumbnailFromJPEG(raw, OverviewThumbnailWidth, nx, ny)
	if err != nil {
		return ""
	}
	if nx < 0 && ny < 0 {
		m.mu.Lock()
		if m.lastFrame != nil && m.lastFrame.Seq == seq {
			m.lastOverviewThumb = thumb
			m.lastOverviewSeq = seq
		}
		m.mu.Unlock()
	}
	return thumb
}

func (m *Manager) recordBrowserAction(tabID, actor, kind string, nx, ny int, summary, thumb string) ActionEvent {
	tabURL, tabTitle, brand := m.lookupBrowserTabMeta(tabID)
	return m.recordBrowserActionWithMeta(tabID, actor, kind, nx, ny, summary, thumb, tabURL, tabTitle, brand, nil)
}

func (m *Manager) recordBrowserActionWithMeta(tabID, actor, kind string, nx, ny int, summary, thumb, tabURL, tabTitle, brand string, opened *spawnedChildTab) ActionEvent {
	if (tabURL == "" && tabTitle == "") || brand == "" {
		lu, lt, lb := m.lookupBrowserTabMeta(tabID)
		if tabURL == "" {
			tabURL = lu
		}
		if tabTitle == "" {
			tabTitle = lt
		}
		if brand == "" {
			brand = lb
		}
	}
	m.mu.Lock()
	m.actionSeq++
	evt := ActionEvent{
		Seq:             m.actionSeq,
		SessionID:       tabID,
		Actor:           actor,
		Kind:            kind,
		X:               nx,
		Y:               ny,
		Summary:         summary,
		ThumbnailBase64: thumb,
		TimestampMs:     m.nowFn().UnixMilli(),
		TabURL:          tabURL,
		TabTitle:        tabTitle,
		Brand:           brand,
	}
	if opened != nil {
		evt.OpenedTabID = opened.TabID
		evt.OpenedTabURL = opened.URL
		evt.OpenedTabTitle = opened.Title
	}
	m.actionLog = append(m.actionLog, evt)
	if len(m.actionLog) > MaxActionLogEntries {
		m.actionLog = append([]ActionEvent(nil), m.actionLog[len(m.actionLog)-MaxActionLogEntries:]...)
	}
	m.mu.Unlock()
	m.emit("computer/action", evt)
	return evt
}

// BrowserConsole returns bounded console/log entries captured for tabID (or all tabs if empty).
func (m *Manager) BrowserConsole(_ context.Context, tabID string) []BrowserConsoleEntry {
	var out []BrowserConsoleEntry
	if m.bridge != nil {
		out = append(out, m.bridge.Console(tabID)...)
	}
	m.mu.Lock()
	br := m.browser
	m.mu.Unlock()
	if br != nil {
		out = append(out, br.Console(tabID)...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TimestampMs < out[j].TimestampMs })
	if len(out) > MaxBrowserConsoleEntries {
		out = out[len(out)-MaxBrowserConsoleEntries:]
	}
	return out
}

// BrowserNetwork returns bounded, header/body-free network entries captured for tabID.
func (m *Manager) BrowserNetwork(_ context.Context, tabID string, failedOnly bool, urlContains string, limit int) []BrowserNetworkEntry {
	var all []BrowserNetworkEntry
	if m.bridge != nil {
		all = append(all, m.bridge.Network(tabID)...)
	}
	m.mu.Lock()
	br := m.browser
	m.mu.Unlock()
	if br != nil {
		all = append(all, br.Network(tabID)...)
	}
	needle := strings.ToLower(strings.TrimSpace(urlContains))
	out := make([]BrowserNetworkEntry, 0, len(all))
	for _, e := range all {
		if failedOnly && !e.Failed && e.Status < 400 {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(e.URL), needle) {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TimestampMs < out[j].TimestampMs })
	if limit <= 0 || limit > MaxBrowserNetworkEntries {
		limit = MaxBrowserNetworkEntries
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// ResolveTaggedTabs matches @tab slugs or raw tab IDs against live internal & extension tabs.
func (m *Manager) ResolveTaggedTabs(tokens []string) []BrowserTab {
	if len(tokens) == 0 {
		return nil
	}
	st := m.BrowserStatus(context.Background())
	if len(st.Tabs) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []BrowserTab
	for _, raw := range tokens {
		tok := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "@tab:")))
		tok = strings.TrimPrefix(tok, "tab://")
		if tok == "" {
			continue
		}
		for _, t := range st.Tabs {
			if seen[t.ID] {
				continue
			}
			if strings.ToLower(t.Slug) == tok || strings.ToLower(t.ID) == tok || strings.ToLower(t.Marker) == "@tab:"+tok {
				seen[t.ID] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func (m *Manager) handleBrowserTabOpened(childID, openerID, title, url string) {
	now := m.nowFn()
	var waiters []chan spawnedChildTab
	var child spawnedChildTab
	m.mu.Lock()
	delete(m.closedTabs, childID)
	prev, hadPrev := m.recentChildTabs[openerID]
	resolvedTitle := strings.TrimSpace(title)
	resolvedURL := strings.TrimSpace(url)
	if hadPrev && prev.TabID == childID {
		if resolvedTitle == "" {
			resolvedTitle = prev.Title
		}
		if resolvedURL == "" || resolvedURL == "about:blank" {
			resolvedURL = prev.URL
		}
	}
	child = spawnedChildTab{
		TabID:     childID,
		ParentID:  openerID,
		Title:     resolvedTitle,
		URL:       resolvedURL,
		CreatedAt: now,
	}
	if openerID != "" {
		m.recentChildTabs[openerID] = child
		if m.agentControlledTabs[openerID] && strings.HasPrefix(childID, "ext:") {
			m.agentControlledTabs[childID] = true
		}
		if list := m.tabWaiters[openerID]; len(list) > 0 {
			waiters = append([]chan spawnedChildTab(nil), list...)
		}
	}
	m.activeTabID = childID
	m.lastFrame = nil
	m.hasLastHash = false
	m.mu.Unlock()

	for _, ch := range waiters {
		select {
		case ch <- child:
		default:
		}
	}
	m.emitTabsUpdated()
	m.bumpBurst()
}

func (m *Manager) handleBrowserTabClosed(tabID string) {
	now := m.nowFn()
	m.mu.Lock()
	delete(m.browserRefs, tabID)
	delete(m.agentControlledTabs, tabID)
	delete(m.recentChildTabs, tabID)
	for k, v := range m.recentChildTabs {
		if v.TabID == tabID {
			delete(m.recentChildTabs, k)
		}
	}
	m.closedTabs[tabID] = now
	if len(m.closedTabs) > 64 {
		var oldestKey string
		var oldestTime time.Time
		for k, ts := range m.closedTabs {
			if oldestKey == "" || ts.Before(oldestTime) {
				oldestKey = k
				oldestTime = ts
			}
		}
		if oldestKey != "" {
			delete(m.closedTabs, oldestKey)
		}
	}
	if m.activeTabID == tabID {
		m.activeTabID = ""
		m.lastFrame = nil
		m.hasLastHash = false
	} else if m.lastFrame != nil && m.lastFrame.SessionID == tabID {
		m.lastFrame = nil
		m.hasLastHash = false
	}
	m.mu.Unlock()

	m.reconcileBrowserTabs()
	m.emitTabsUpdated()
	m.signalWake()
}

func (m *Manager) handleBrowserTabDetached(tabID, _ string) {
	m.mu.Lock()
	delete(m.agentControlledTabs, tabID)
	if m.lastFrame != nil && m.lastFrame.SessionID == tabID {
		m.lastFrame = nil
		m.hasLastHash = false
	}
	m.browserLease = LeaseAgent
	m.mu.Unlock()

	m.reconcileBrowserTabs()
	m.emitTabsUpdated()
	m.signalWake()
}

// HasAgentControlledBrowserTabs reports whether any extension tab is currently owned by an agent turn.
func (m *Manager) HasAgentControlledBrowserTabs() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.agentControlledTabs) > 0
}

// ReleaseAgentBrowserControl detaches extension tabs that were controlled by an agent turn,
// clears any browser freeze left behind by a completed/interrupted turn, and hands control back
// to the user. User-only attached tabs and active user takeover sessions are preserved.
func (m *Manager) ReleaseAgentBrowserControl(ctx context.Context, _ string) {
	m.mu.Lock()
	wasFrozen := m.browserFrozen
	m.browserFrozen = false
	tabs := make([]string, 0, len(m.agentControlledTabs))
	for tabID := range m.agentControlledTabs {
		tabs = append(tabs, tabID)
	}
	m.agentControlledTabs = make(map[string]bool)
	userTakeover := m.browserLease == LeaseUser
	if !userTakeover {
		m.browserLease = LeaseAgent
	}
	bb := m.bridge
	m.mu.Unlock()

	detachedAny := false
	if !userTakeover && len(tabs) > 0 && bb != nil {
		dctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		detachedSet := make(map[string]bool, len(tabs))
		var failedTabs []string
		for _, tabID := range tabs {
			if src, rawID, ok := ParseBrowserTabID(tabID); ok && src == BrowserSourceExtension {
				if err := bb.DetachTab(dctx, rawID); err != nil {
					if bb.ClientCount() > 0 {
						failedTabs = append(failedTabs, tabID)
					}
					continue
				}
				detachedSet[tabID] = true
				detachedAny = true
			}
		}
		cancel()
		if len(failedTabs) > 0 || len(detachedSet) > 0 {
			m.mu.Lock()
			if len(failedTabs) > 0 {
				if m.agentControlledTabs == nil {
					m.agentControlledTabs = make(map[string]bool)
				}
				for _, tabID := range failedTabs {
					m.agentControlledTabs[tabID] = true
				}
			}
			if m.lastFrame != nil && detachedSet[m.lastFrame.SessionID] {
				m.lastFrame = nil
				m.hasLastHash = false
			}
			m.mu.Unlock()
		}
	}
	if wasFrozen || detachedAny {
		m.reconcileBrowserTabs()
		m.emitTabsUpdated()
		m.signalWake()
	}
}

func (m *Manager) reconcileBrowserTabs() {
	st := m.BrowserStatus(context.Background())
	liveSet := make(map[string]bool, len(st.Tabs))
	for _, t := range st.Tabs {
		liveSet[t.ID] = true
	}
	now := m.nowFn()
	m.mu.Lock()
	for k := range m.browserRefs {
		if !liveSet[k] {
			delete(m.browserRefs, k)
		}
	}
	for k, v := range m.recentChildTabs {
		if now.Sub(v.CreatedAt) > 30*time.Second || !liveSet[v.TabID] {
			delete(m.recentChildTabs, k)
		}
	}
	for k, ts := range m.closedTabs {
		if now.Sub(ts) > 5*time.Minute {
			delete(m.closedTabs, k)
		}
	}
	if m.activeTabID != "" && !liveSet[m.activeTabID] {
		m.activeTabID = st.ActiveTabID
		m.lastFrame = nil
		m.hasLastHash = false
	}
	if m.lastFrame != nil && (strings.HasPrefix(m.lastFrame.SessionID, "ext:") || strings.HasPrefix(m.lastFrame.SessionID, "int:")) && !liveSet[m.lastFrame.SessionID] {
		m.lastFrame = nil
		m.hasLastHash = false
	}
	if len(st.Tabs) == 0 && !st.InternalRunning {
		m.browserLease = LeaseAgent
	}
	m.mu.Unlock()
}

func (m *Manager) registerTabWaiter(parentID string) chan spawnedChildTab {
	ch := make(chan spawnedChildTab, 1)
	m.mu.Lock()
	m.tabWaiters[parentID] = append(m.tabWaiters[parentID], ch)
	m.mu.Unlock()
	return ch
}

func (m *Manager) unregisterTabWaiter(parentID string, target chan spawnedChildTab) {
	m.mu.Lock()
	list := m.tabWaiters[parentID]
	if len(list) == 0 {
		m.mu.Unlock()
		return
	}
	kept := list[:0]
	for _, ch := range list {
		if ch != target {
			kept = append(kept, ch)
		}
	}
	if len(kept) == 0 {
		delete(m.tabWaiters, parentID)
	} else {
		m.tabWaiters[parentID] = kept
	}
	m.mu.Unlock()
}

func (m *Manager) awaitSpawnedChildTab(ctx context.Context, ch chan spawnedChildTab, waitDur time.Duration, parentID string) *spawnedChildTab {
	if ch == nil {
		return nil
	}
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	var child spawnedChildTab
	select {
	case child = <-ch:
	case <-ctx.Done():
		return nil
	case <-timer.C:
		return nil
	}
	if child.TabID == "" || child.TabID == parentID {
		return nil
	}
	// If Chrome sent tab_opened before navigation resolved its URL/title, poll briefly.
	if child.URL == "" || child.URL == "about:blank" {
		deadline := time.Now().Add(200 * time.Millisecond)
		for time.Now().Before(deadline) {
			st := m.BrowserStatus(ctx)
			found := false
			for _, t := range st.Tabs {
				if t.ID == child.TabID {
					found = true
					if t.URL != "" && t.URL != "about:blank" {
						child.URL = t.URL
						if t.Title != "" {
							child.Title = t.Title
						}
						return &child
					}
					if child.Title == "" && t.Title != "" {
						child.Title = t.Title
					}
					break
				}
			}
			if !found {
				break
			}
			select {
			case <-ctx.Done():
				return &child
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
	return &child
}

func (m *Manager) requireBrowserCaller(actor, tabID string, mutating bool) (CDPCaller, string, error) {
	m.mu.Lock()
	enabled := m.cfg.Enabled
	extEnabled := m.cfg.BrowserExtensionEnabled
	frozen := m.browserFrozen
	lease := m.browserLease
	br := m.browser
	m.mu.Unlock()

	if !enabled {
		return nil, "", ErrDisabled
	}
	if frozen {
		return nil, "", ErrFrozen
	}
	if actor == "agent" {
		if lease == LeaseUser {
			return nil, "", ErrTakeoverActive
		}
		if mutating {
			m.mu.Lock()
			okRate := m.limiter.Allow()
			_, okStep := m.budget.Take()
			m.mu.Unlock()
			if !okRate {
				return nil, "", ErrRateLimited
			}
			if !okStep {
				return nil, "", ErrStepBudget
			}
		}
	} else if actor == "user" && mutating {
		if lease != LeaseUser {
			return nil, "", errors.New("takeover_required: enable Take Over before sending manual input")
		}
	}

	st := m.BrowserStatus(context.Background())
	explicitTab := strings.TrimSpace(tabID)
	resolved := explicitTab
	if resolved == "" {
		resolved = st.ActiveTabID
	}
	if resolved == "" {
		return nil, "", errors.New("no_browser_tab: start the internal browser or share a Chrome tab first")
	}

	src, _, ok := ParseBrowserTabID(resolved)
	if !ok {
		return nil, "", fmt.Errorf("invalid tab_id: %s", resolved)
	}
	if src == BrowserSourceExtension {
		if !extEnabled {
			return nil, "", errors.New("browser_extension_disabled: Chrome Companion extension is disabled in Host Settings")
		}
		if m.bridge == nil || m.bridge.ClientCount() == 0 {
			return nil, "", errors.New("browser_extension_offline: Chrome Companion extension is not connected")
		}
	} else if br == nil || !br.Alive() {
		return nil, "", errors.New("internal_browser_stopped: internal browser is not running")
	}

	if explicitTab != "" {
		live := false
		for _, t := range st.Tabs {
			if t.ID == resolved {
				live = true
				break
			}
		}
		if !live {
			m.mu.Lock()
			deny := append([]string(nil), m.cfg.DomainDenylist...)
			allow := append([]string(nil), m.cfg.DomainAllowlist...)
			_, wasClosed := m.closedTabs[resolved]
			m.mu.Unlock()
			// Check whether the tab exists in raw extension/internal lists but is blocked by domain policy.
			var rawTabs []BrowserTab
			if m.bridge != nil {
				rawTabs = append(rawTabs, m.bridge.Tabs()...)
			}
			if br != nil && br.Alive() {
				rawTabs = append(rawTabs, br.ListTabs()...)
			}
			for _, rt := range rawTabs {
				if rt.ID == resolved {
					if derr := CheckDomainAllowed(rt.URL, deny, allow); derr != nil {
						return nil, "", derr
					}
					break
				}
			}
			if wasClosed {
				return nil, "", fmt.Errorf("tab_closed: tab %s was closed by the user (active tab: %s). Call browser_tabs to list currently open tabs.", resolved, st.ActiveTabID)
			}
			return nil, "", fmt.Errorf("tab_not_found: tab %s is not open (active tab: %s). Call browser_tabs to list currently open tabs.", resolved, st.ActiveTabID)
		}
	}
	m.mu.Lock()
	deny := append([]string(nil), m.cfg.DomainDenylist...)
	allow := append([]string(nil), m.cfg.DomainAllowlist...)
	m.mu.Unlock()
	for _, t := range st.Tabs {
		if t.ID == resolved {
			if derr := CheckDomainAllowed(t.URL, deny, allow); derr != nil {
				return nil, "", derr
			}
			break
		}
	}
	if src == BrowserSourceExtension {
		if actor == "agent" {
			m.mu.Lock()
			if m.agentControlledTabs == nil {
				m.agentControlledTabs = make(map[string]bool)
			}
			m.agentControlledTabs[resolved] = true
			m.mu.Unlock()
		}
		return m.bridge, resolved, nil
	}
	return br, resolved, nil
}

func (m *Manager) autoTakeoverEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.AutoTakeoverSensitive
}

func (m *Manager) triggerBrowserTakeover(tabID, reason string) {
	cleanReason := sanitizeActionText(reason, 240)
	if cleanReason == "" {
		cleanReason = "Sensitive action requires human takeover"
	}
	m.mu.Lock()
	m.browserLease = LeaseUser
	m.mu.Unlock()
	if m.bridge != nil {
		if src, rawID, ok := ParseBrowserTabID(tabID); ok && src == BrowserSourceExtension {
			tctx, tcancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			_ = m.bridge.SetTabTakeover(tctx, rawID, true, cleanReason)
			tcancel()
		}
	}
	m.recordBrowserAction(tabID, "agent", "takeover", -1, -1, "auto-takeover: "+cleanReason, "")
	m.emit("computer/takeover_required", map[string]any{
		"session_id":   tabID,
		"reason":       cleanReason,
		"timestamp_ms": m.nowFn().UnixMilli(),
	})
	m.emitTabsUpdated()
	m.bumpBurst()
}

func (m *Manager) executeBrowserInput(ctx context.Context, actor string, req InputRequest) (ActionEvent, error) {
	caller, tabID, err := m.requireBrowserCaller(actor, "", true)
	if err != nil {
		return ActionEvent{}, err
	}
	vw, vh := cdpViewportSize(ctx, caller, tabID)
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	nx, ny := -1, -1
	px, py := 0, 0
	summary := ""
	needsThumb := false
	var preImg image.Image
	if kind == "click" || kind == "double_click" || kind == "right_click" || kind == "drag" {
		if data, _, _, cerr := cdpCaptureTabJPEG(ctx, caller, tabID, 55, m.cfg.MaxFrameBytes); cerr == nil {
			preImg, _, _ = image.Decode(bytes.NewReader(data))
		}
	}
	switch kind {
	case "click", "double_click", "right_click":
		px, py, err = NormToPixel(req.X, req.Y, vw, vh)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		btn := req.Button
		cnt := req.Count
		if kind == "double_click" {
			cnt = 2
		}
		if kind == "right_click" {
			btn = "right"
		}
		if cnt <= 0 {
			cnt = 1
		}
		if err = cdpMouseClick(ctx, caller, tabID, px, py, btn, cnt); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("%s (%d, %d)", kind, nx, ny)
		needsThumb = true
	case "move":
		px, py, err = NormToPixel(req.X, req.Y, vw, vh)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		if err = cdpMouseMove(ctx, caller, tabID, px, py); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("move (%d, %d)", nx, ny)
	case "drag":
		px, py, err = NormToPixel(req.X, req.Y, vw, vh)
		if err != nil {
			return ActionEvent{}, err
		}
		x2, y2, err2 := NormToPixel(req.X2, req.Y2, vw, vh)
		if err2 != nil {
			return ActionEvent{}, err2
		}
		nx, ny = req.X, req.Y
		if err = cdpMouseDrag(ctx, caller, tabID, px, py, x2, y2); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("drag (%d,%d)->(%d,%d)", req.X, req.Y, req.X2, req.Y2)
		needsThumb = true
	case "type":
		if err = cdpInsertText(ctx, caller, tabID, req.Text); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("type %d chars", len([]rune(req.Text)))
	case "key":
		if err = cdpKeyCombo(ctx, caller, tabID, req.Keys); err != nil {
			return ActionEvent{}, err
		}
		summary = "key " + req.Keys
	case "scroll":
		px, py, err = NormToPixel(req.X, req.Y, vw, vh)
		if err != nil {
			return ActionEvent{}, err
		}
		nx, ny = req.X, req.Y
		if err = cdpMouseWheel(ctx, caller, tabID, px, py, req.DeltaX, req.DeltaY); err != nil {
			return ActionEvent{}, err
		}
		summary = fmt.Sprintf("scroll (%d,%d) dx=%d dy=%d", nx, ny, req.DeltaX, req.DeltaY)
	default:
		return ActionEvent{}, fmt.Errorf("unsupported input kind: %s", kind)
	}
	thumb := ""
	if needsThumb && preImg != nil {
		thumb, _ = RenderThumbnailWithDot(preImg, px, py)
	}
	evt := m.recordAction(tabID, actor, kind, nx, ny, summary, thumb)
	m.bumpBurst()
	return evt, nil
}

func (m *Manager) captureActiveBrowserFrame(ctx context.Context, skipUnchanged bool) (Frame, bool, error) {
	caller, tabID, err := m.requireBrowserCaller("user", "", false)
	if err != nil {
		return Frame{}, false, err
	}
	if !m.isTabStreamable(tabID) {
		return Frame{}, false, ErrTabNotShared
	}
	if bb, ok := caller.(*browserBridge); ok {
		caller = passiveCDPCaller{bridge: bb}
	}
	m.mu.Lock()
	q := m.cfg.StreamJPEGQuality
	maxB := m.cfg.MaxFrameBytes
	m.mu.Unlock()

	data, rawB64, w, h, err := cdpCaptureTabJPEGBase64WithOptions(ctx, caller, tabID, q, maxB, false)
	if err != nil {
		return Frame{}, false, err
	}
	sum := sha256.Sum256(data)
	m.mu.Lock()
	if skipUnchanged && m.hasLastHash && m.lastFrameHash == sum && m.lastFrame != nil && m.lastFrame.SessionID == tabID {
		f := *m.lastFrame
		m.mu.Unlock()
		return f, false, nil
	}
	m.frameSeq++
	f := Frame{
		Seq:         m.frameSeq,
		SessionID:   tabID,
		MimeType:    "image/jpeg",
		Width:       w,
		Height:      h,
		DataBase64:  rawB64,
		ByteSize:    len(data),
		TimestampMs: m.nowFn().UnixMilli(),
	}
	m.lastFrameHash = sum
	m.hasLastHash = true
	m.lastFrame = &f
	m.mu.Unlock()
	return f, true, nil
}

// ReloadBrowserExtension asks all connected Chrome Companion clients to reload themselves.
func (m *Manager) ReloadBrowserExtension(ctx context.Context) error {
	if m.bridge == nil {
		return errors.New("browser_extension_offline: Chrome Companion extension is not connected")
	}
	return m.bridge.ReloadExtension(ctx)
}

func (m *Manager) notifyTabLoaded(tabID string) {
	if tabID == "" {
		return
	}
	m.mu.Lock()
	if ch := m.loadChans[tabID]; ch != nil {
		close(ch)
		delete(m.loadChans, tabID)
	}
	m.mu.Unlock()
}

func (m *Manager) tabLoadChan(tabID string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadChans == nil {
		m.loadChans = make(map[string]chan struct{})
	}
	ch := m.loadChans[tabID]
	if ch == nil {
		ch = make(chan struct{})
		m.loadChans[tabID] = ch
	}
	return ch
}

func (m *Manager) handleScreencastFrame(tabID, b64Data string, w, h int) {
	m.mu.Lock()
	if !m.cfg.Enabled || m.viewerCount <= 0 || m.streamPaused || m.viewSource != ViewSourceBrowser || m.browserFrozen || m.activeTabID != tabID {
		m.mu.Unlock()
		return
	}
	maxB := m.cfg.MaxFrameBytes
	q := m.cfg.StreamJPEGQuality
	m.mu.Unlock()

	if !m.isTabStreamable(tabID) {
		return
	}
	rawBytes, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil || len(rawBytes) == 0 {
		return
	}
	outB64 := b64Data
	if maxB > 0 && len(rawBytes) > maxB {
		img, _, derr := image.Decode(bytes.NewReader(rawBytes))
		if derr != nil {
			return
		}
		re, rw, rh, eerr := EncodeBoundedJPEG(img, 1280, q, maxB)
		if eerr != nil {
			return
		}
		rawBytes = re
		outB64 = base64.StdEncoding.EncodeToString(re)
		w, h = rw, rh
	}
	sum := sha256.Sum256(rawBytes)
	m.mu.Lock()
	m.lastScreencastAt = m.nowFn()
	if m.hasLastHash && m.lastFrameHash == sum && m.lastFrame != nil && m.lastFrame.SessionID == tabID {
		m.mu.Unlock()
		return
	}
	m.frameSeq++
	f := Frame{
		Seq:         m.frameSeq,
		SessionID:   tabID,
		MimeType:    "image/jpeg",
		Width:       w,
		Height:      h,
		DataBase64:  outB64,
		ByteSize:    len(rawBytes),
		TimestampMs: m.nowFn().UnixMilli(),
	}
	m.lastFrameHash = sum
	m.hasLastHash = true
	m.lastFrame = &f
	m.mu.Unlock()
	m.enqueueFrame(f)
}

func (m *Manager) stopActiveScreencast(ctx context.Context) {
	m.mu.Lock()
	prev := m.screencastTabID
	m.screencastTabID = ""
	m.lastScreencastAt = time.Time{}
	br := m.browser
	m.mu.Unlock()
	if prev == "" {
		return
	}
	src, rawID, ok := ParseBrowserTabID(prev)
	if !ok {
		return
	}
	if src == BrowserSourceExtension && m.bridge != nil {
		_ = m.bridge.StopScreencast(ctx, rawID)
	} else if src == BrowserSourceInternal && br != nil && br.Alive() {
		_ = br.StopScreencast(ctx, rawID)
	}
}

// syncBrowserScreencast ensures CDP screencast is running on activeTabID and returns true
// when fresh push frames are active so frameLoop can skip polling Page.captureScreenshot.
func (m *Manager) syncBrowserScreencast(ctx context.Context, activeTabID string) bool {
	if activeTabID == "" || !m.isTabStreamable(activeTabID) {
		m.stopActiveScreencast(ctx)
		return false
	}
	m.mu.Lock()
	cur := m.screencastTabID
	lastAt := m.lastScreencastAt
	q := m.cfg.StreamJPEGQuality
	br := m.browser
	now := m.nowFn()
	m.mu.Unlock()

	if cur != activeTabID {
		if cur != "" {
			m.stopActiveScreencast(ctx)
		}
		src, rawID, ok := ParseBrowserTabID(activeTabID)
		if !ok {
			return false
		}
		var err error
		if src == BrowserSourceExtension && m.bridge != nil {
			err = m.bridge.StartScreencast(ctx, rawID, q, 1280, 720)
		} else if src == BrowserSourceInternal && br != nil && br.Alive() {
			err = br.StartScreencast(ctx, rawID, q, 1280, 720)
		} else {
			return false
		}
		if err != nil {
			return false
		}
		m.mu.Lock()
		m.screencastTabID = activeTabID
		m.lastScreencastAt = time.Time{}
		m.mu.Unlock()
		return false
	}
	return !lastAt.IsZero() && now.Sub(lastAt) < 2*time.Second
}

func (m *Manager) buildPickedElementThumbnail(ctx context.Context, caller CDPCaller, tabID string, info cdpPickedElementInfo) string {
	var jpegBytes []byte
	m.mu.Lock()
	if m.lastFrame != nil && m.lastFrame.SessionID == tabID && m.lastFrame.DataBase64 != "" {
		jpegBytes, _ = base64.StdEncoding.DecodeString(m.lastFrame.DataBase64)
	}
	maxB := m.cfg.MaxFrameBytes
	m.mu.Unlock()
	if len(jpegBytes) == 0 && caller != nil {
		capCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		data, _, _, err := cdpCaptureTabJPEG(capCtx, caller, tabID, 60, maxB)
		cancel()
		if err == nil && len(data) > 0 {
			jpegBytes = data
		}
	}
	if len(jpegBytes) == 0 {
		return ""
	}
	thumb, err := RenderElementCropThumbnail(jpegBytes, info.PX, info.PY, info.PW, info.PH, info.VW, info.VH)
	if err != nil {
		return ""
	}
	return thumb
}

func normPointFromRect(info cdpPickedElementInfo, fallbackX, fallbackY int) (int, int) {
	if info.VW > 0 && info.VH > 0 && info.PW > 0 && info.PH > 0 {
		cx := info.PX + info.PW/2
		cy := info.PY + info.PH/2
		nx := (cx * NormCoordMax) / info.VW
		ny := (cy * NormCoordMax) / info.VH
		if nx < 0 {
			nx = 0
		} else if nx > NormCoordMax {
			nx = NormCoordMax
		}
		if ny < 0 {
			ny = 0
		} else if ny > NormCoordMax {
			ny = NormCoordMax
		}
		return nx, ny
	}
	return fallbackX, fallbackY
}

// PickBrowserElement inspects the DOM element at normalized (nx, ny) coordinates in a live tab,
// crops a highlighted JPEG thumbnail, emits computer/element_picked, and returns PickedElement.
func (m *Manager) PickBrowserElement(ctx context.Context, tabID string, nx, ny int) (PickedElement, error) {
	if nx < 0 || nx > NormCoordMax || ny < 0 || ny > NormCoordMax {
		return PickedElement{}, ErrInvalidCoords
	}
	caller, resolved, err := m.requireBrowserCaller("user", tabID, false)
	if err != nil {
		return PickedElement{}, err
	}
	m.mu.Lock()
	vw, vh := 1280, 720
	if m.lastFrame != nil && m.lastFrame.SessionID == resolved && m.lastFrame.Width > 0 && m.lastFrame.Height > 0 {
		vw, vh = m.lastFrame.Width, m.lastFrame.Height
	}
	m.mu.Unlock()
	if curW, curH := cdpViewportSize(ctx, caller, resolved); curW > 0 && curH > 0 {
		vw, vh = curW, curH
	}
	px, py, err := NormToPixel(nx, ny, vw, vh)
	if err != nil {
		return PickedElement{}, err
	}
	info, err := cdpInspectElementAt(ctx, caller, resolved, px, py)
	if err != nil {
		return PickedElement{}, err
	}
	if info.VW <= 0 {
		info.VW = vw
	}
	if info.VH <= 0 {
		info.VH = vh
	}
	return m.finalizePickedElement(ctx, caller, resolved, info, nx, ny), nil
}

func (m *Manager) handleExtensionElementPicked(tabID string, info cdpPickedElementInfo) {
	m.mu.Lock()
	enabled := m.cfg.Enabled
	extEnabled := m.cfg.BrowserExtensionEnabled
	deny := append([]string(nil), m.cfg.DomainDenylist...)
	allow := append([]string(nil), m.cfg.DomainAllowlist...)
	closed := m.closed
	m.mu.Unlock()
	if closed || !enabled || !extEnabled || m.bridge == nil {
		return
	}
	rawURL := ""
	found := false
	for _, rt := range m.bridge.Tabs() {
		if rt.ID == tabID {
			rawURL = rt.URL
			found = true
			break
		}
	}
	if !found || CheckDomainAllowed(rawURL, deny, allow) != nil {
		return
	}
	nx, ny := normPointFromRect(info, 500, 500)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	m.finalizePickedElement(ctx, m.bridge, tabID, info, nx, ny)
}

func (m *Manager) finalizePickedElement(ctx context.Context, caller CDPCaller, tabID string, info cdpPickedElementInfo, fallbackX, fallbackY int) PickedElement {
	tabURL, tabTitle, brand := m.lookupBrowserTabMeta(tabID)
	nx, ny := normPointFromRect(info, fallbackX, fallbackY)
	thumb := m.buildPickedElementThumbnail(ctx, caller, tabID, info)
	m.mu.Lock()
	m.pickSeq++
	id := fmt.Sprintf("pick-%d", m.pickSeq)
	ts := m.nowFn().UnixMilli()
	m.mu.Unlock()
	picked := PickedElement{
		ID:              id,
		TabID:           tabID,
		TabTitle:        tabTitle,
		TabURL:          tabURL,
		Brand:           brand,
		Tag:             info.Tag,
		Role:            info.Role,
		Name:            info.Name,
		Selector:        info.Selector,
		TextExcerpt:     info.TextExcerpt,
		X:               nx,
		Y:               ny,
		Width:           info.PW,
		Height:          info.PH,
		ThumbnailBase64: thumb,
		TimestampMs:     ts,
	}
	m.emit("computer/element_picked", picked)
	return picked
}
