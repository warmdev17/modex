package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/procgroup"
)

const internalBrowserReadyTimeout = 10 * time.Second

func findBrowserBinary() (string, error) {
	candidates := []string{
		"google-chrome-stable",
		"chromium",
		"google-chrome",
		"chromium-browser",
		"brave",
		"brave-browser",
		"/opt/google/chrome/google-chrome",
		"/opt/google/chrome/chrome",
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		)
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			"chrome.exe",
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		)
	}
	for _, c := range candidates {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil && p != "" {
			return p, nil
		}
	}
	return "", errors.New("no Chromium-based browser found (google-chrome-stable, chromium, google-chrome, brave)")
}

type internalBrowser struct {
	stateDir      string
	profileDir    string
	ephemeralProf bool
	runtimeTmpDir string
	width         int
	height        int
	onChange          func()
	onTabOpened       func(childID, openerID, title, url string)
	onTabClosed       func(tabID string)
	onScreencastFrame func(tabID, b64Data string, width, height int)
	onLoadEvent       func(tabID string)

	cmd    *exec.Cmd
	pgid   int
	exited chan struct{}
	cdp    *cdpConn

	mu          sync.Mutex
	closed      bool
	alive       bool
	tabs        map[string]BrowserTab
	sessions    map[string]string // rawTargetID -> cdp sessionID
	sessToTab   map[string]string // cdp sessionID -> rawTargetID
	console     []BrowserConsoleEntry
	network     []BrowserNetworkEntry
	pendingNet  map[string]internalPendingNet
	refreshOnce sync.Once
}

type internalPendingNet struct {
	tabID        string
	requestID    string
	method       string
	url          string
	resourceType string
	startMs      int64
	status       int
	statusText   string
	mimeType     string
}

func startInternalBrowser(ctx context.Context, stateDir string, persistent bool, width, height int, initialURL string, onChange func(), onTabOpened func(childID, openerID, title, url string), onTabClosed func(tabID string)) (*internalBrowser, error) {
	if strings.TrimSpace(initialURL) != "" {
		if err := ValidateAppURL(initialURL); err != nil {
			return nil, err
		}
	}
	if width <= 0 {
		width = DefaultWidth
	}
	if height <= 0 {
		height = DefaultHeight
	}
	binPath, err := findBrowserBinary()
	if err != nil {
		return nil, err
	}

	var profileDir string
	ephemeral := !persistent
	if persistent {
		profileDir = PersistentProfileDir(stateDir)
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			return nil, fmt.Errorf("create persistent browser profile: %w", err)
		}
	} else {
		pdir, err := os.MkdirTemp(os.TempDir(), "mcup-")
		if err != nil {
			return nil, fmt.Errorf("create temp browser profile: %w", err)
		}
		profileDir = pdir
	}

	// Short mode-0700 runtime dir avoids Linux AF_UNIX 108-byte sun_path crashes on SingletonSocket.
	runtimeTmpDir, err := os.MkdirTemp(os.TempDir(), "mcu-")
	if err != nil {
		if ephemeral {
			_ = os.RemoveAll(profileDir)
		}
		return nil, fmt.Errorf("create browser runtime tmp dir: %w", err)
	}
	cleanupTmp := func() {
		_ = os.RemoveAll(runtimeTmpDir)
		if ephemeral {
			_ = os.RemoveAll(profileDir)
		}
	}

	for _, sub := range []string{"home", "config", "cache"} {
		if err := os.MkdirAll(filepath.Join(runtimeTmpDir, sub), 0o700); err != nil {
			cleanupTmp()
			return nil, err
		}
	}

	targetURL := strings.TrimSpace(initialURL)
	if targetURL == "" {
		targetURL = "about:blank"
	}
	args := []string{
		"--headless=new",
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		"--disable-gpu",
		"--disable-infobars",
		fmt.Sprintf("--window-size=%d,%d", width, height),
		"--user-data-dir=" + profileDir,
		targetURL,
	}
	cmd := exec.Command(binPath, args...)
	cmd.Env = internalBrowserEnv(runtimeTmpDir)
	cmd.Stdout = io.Discard
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cleanupTmp()
		return nil, err
	}
	procgroup.Configure(cmd)
	if err := cmd.Start(); err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("start internal browser: %w", err)
	}
	pgid := procgroup.PGID(cmd)
	exited := make(chan struct{})
	b := &internalBrowser{
		stateDir:      stateDir,
		profileDir:    profileDir,
		ephemeralProf: ephemeral,
		runtimeTmpDir: runtimeTmpDir,
		width:         width,
		height:        height,
		onChange:      onChange,
		onTabOpened:   onTabOpened,
		onTabClosed:   onTabClosed,
		cmd:           cmd,
		pgid:          pgid,
		exited:        exited,
		alive:         true,
		tabs:          make(map[string]BrowserTab),
		sessions:      make(map[string]string),
		sessToTab:     make(map[string]string),
		pendingNet:    make(map[string]internalPendingNet),
	}
	go func() {
		_ = cmd.Wait()
		b.mu.Lock()
		b.alive = false
		b.mu.Unlock()
		close(exited)
		if b.onChange != nil {
			b.onChange()
		}
	}()

	wsCh := make(chan string, 1)
	tailCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		var tail []string
		sent := false
		for sc.Scan() {
			line := sc.Text()
			if !sent {
				if idx := strings.Index(line, "DevTools listening on ws://"); idx >= 0 {
					wsURL := strings.TrimSpace(line[idx+len("DevTools listening on "):])
					if strings.HasPrefix(wsURL, "ws://127.0.0.1:") {
						sent = true
						wsCh <- wsURL
					}
				}
			}
			tail = append(tail, line)
			if len(tail) > 12 {
				tail = tail[len(tail)-12:]
			}
		}
		tailCh <- strings.Join(tail, " | ")
	}()

	timer := time.NewTimer(internalBrowserReadyTimeout)
	defer timer.Stop()
	var wsURL string
	select {
	case wsURL = <-wsCh:
	case <-exited:
		detail := ""
		select {
		case detail = <-tailCh:
		case <-time.After(200 * time.Millisecond):
		}
		_ = b.Close()
		if detail != "" {
			return nil, fmt.Errorf("internal browser exited during startup: %s", truncateUTF8(detail, 360))
		}
		return nil, errors.New("internal browser exited during startup")
	case <-ctx.Done():
		_ = b.Close()
		return nil, ctx.Err()
	case <-timer.C:
		_ = b.Close()
		return nil, errors.New("timed out waiting for internal browser CDP endpoint")
	}

	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cdp, err := dialCDP(dialCtx, wsURL, b.handleCDPEvent)
	cancel()
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	b.cdp = cdp

	rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
	_, _ = cdp.Call(rctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true})
	_ = b.RefreshTabs(rctx)
	rcancel()

	// Ensure at least one page target is attached so screenshots work immediately.
	tabs := b.ListTabs()
	if len(tabs) > 0 {
		if _, rawID, ok := ParseBrowserTabID(tabs[0].ID); ok {
			actx, acancel := context.WithTimeout(ctx, 3*time.Second)
			_, _ = b.ensureAttached(actx, rawID)
			acancel()
		}
	}
	return b, nil
}

func internalBrowserEnv(runtimeTmpDir string) []string {
	pathEnv := os.Getenv("PATH")
	if pathEnv == "" {
		pathEnv = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	if runtime.GOOS == "linux" {
		return []string{
			"PATH=" + pathEnv,
			"HOME=" + filepath.Join(runtimeTmpDir, "home"),
			"XDG_CONFIG_HOME=" + filepath.Join(runtimeTmpDir, "config"),
			"XDG_CACHE_HOME=" + filepath.Join(runtimeTmpDir, "cache"),
			"XDG_RUNTIME_DIR=" + runtimeTmpDir,
			"TMPDIR=" + runtimeTmpDir,
			"LANG=C.UTF-8",
			"LIBGL_ALWAYS_SOFTWARE=1",
			"GALLIUM_DRIVER=llvmpipe",
		}
	}
	return os.Environ()
}

func (b *internalBrowser) handleCDPEvent(sessionID, method string, params json.RawMessage) {
	switch method {
	case "Page.screencastFrame":
		var p struct {
			Data     string `json:"data"`
			Metadata struct {
				DeviceWidth  float64 `json:"deviceWidth"`
				DeviceHeight float64 `json:"deviceHeight"`
			} `json:"metadata"`
			SessionID int `json:"sessionId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		if p.SessionID > 0 && b.cdp != nil && sessionID != "" {
			sid := sessionID
			ackID := p.SessionID
			go func() {
				ackCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, _ = b.cdp.Call(ackCtx, sid, "Page.screencastFrameAck", map[string]any{"sessionId": ackID})
			}()
		}
		if p.Data == "" || b.onScreencastFrame == nil {
			return
		}
		b.mu.Lock()
		rawID := b.sessToTab[sessionID]
		b.mu.Unlock()
		if rawID == "" {
			return
		}
		w := int(p.Metadata.DeviceWidth)
		h := int(p.Metadata.DeviceHeight)
		if w <= 0 {
			w = b.width
		}
		if h <= 0 {
			h = b.height
		}
		b.onScreencastFrame("int:"+rawID, p.Data, w, h)
		return
	case "Page.loadEventFired", "Page.domContentEventFired":
		if b.onLoadEvent != nil {
			b.mu.Lock()
			rawID := b.sessToTab[sessionID]
			b.mu.Unlock()
			if rawID != "" {
				b.onLoadEvent("int:" + rawID)
			}
		}
		return
	case "Target.targetCreated":
		var p struct {
			TargetInfo struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
				Title    string `json:"title"`
				URL      string `json:"url"`
				OpenerID string `json:"openerId"`
			} `json:"targetInfo"`
		}
		_ = json.Unmarshal(params, &p)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = b.RefreshTabs(ctx)
			ti := p.TargetInfo
			if ti.Type == "page" && ti.TargetID != "" {
				_, _ = b.ensureAttached(ctx, ti.TargetID)
				if ti.OpenerID != "" && b.onTabOpened != nil {
					b.onTabOpened("int:"+ti.TargetID, "int:"+ti.OpenerID, ti.Title, ti.URL)
					return
				}
			}
			if b.onChange != nil {
				b.onChange()
			}
		}()
	case "Target.targetDestroyed":
		var p struct {
			TargetID string `json:"targetId"`
		}
		_ = json.Unmarshal(params, &p)
		if p.TargetID != "" {
			b.mu.Lock()
			if sid := b.sessions[p.TargetID]; sid != "" {
				delete(b.sessToTab, sid)
			}
			delete(b.sessions, p.TargetID)
			delete(b.tabs, p.TargetID)
			b.pruneNetworkTabLocked("int:" + p.TargetID)
			b.mu.Unlock()
			if b.onTabClosed != nil {
				go b.onTabClosed("int:" + p.TargetID)
				return
			}
		}
		if b.onChange != nil {
			go b.onChange()
		}
	case "Target.targetInfoChanged":
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := b.RefreshTabs(ctx); err == nil && b.onChange != nil {
				b.onChange()
			}
		}()
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		var parts []string
		for _, a := range p.Args {
			if a.Value != nil {
				parts = append(parts, fmt.Sprint(a.Value))
			} else if a.Description != "" {
				parts = append(parts, a.Description)
			}
		}
		text := truncateUTF8(strings.Join(parts, " "), 512)
		if text == "" {
			return
		}
		b.recordConsole(sessionID, p.Type, text, "")
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Level string `json:"level"`
				Text  string `json:"text"`
				URL   string `json:"url"`
			} `json:"entry"`
		}
		if json.Unmarshal(params, &p) != nil || p.Entry.Text == "" {
			return
		}
		b.recordConsole(sessionID, p.Entry.Level, truncateUTF8(p.Entry.Text, 512), p.Entry.URL)
	case "Network.requestWillBeSent":
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			Request   struct {
				Method string `json:"method"`
				URL    string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
			return
		}
		lowURL := strings.ToLower(strings.TrimSpace(p.Request.URL))
		if strings.HasPrefix(lowURL, "data:") || strings.HasPrefix(lowURL, "blob:") || strings.HasPrefix(lowURL, "chrome-extension:") || strings.HasPrefix(lowURL, "about:") {
			return
		}
		cleanURL := SanitizeNetworkURL(p.Request.URL)
		if cleanURL == "" {
			return
		}
		b.mu.Lock()
		rawID := b.sessToTab[sessionID]
		tabID := ""
		if rawID != "" {
			tabID = "int:" + rawID
		}
		if len(b.pendingNet) >= MaxTotalNetworkEntries {
			for k := range b.pendingNet {
				delete(b.pendingNet, k)
				break
			}
		}
		b.pendingNet[sessionID+":"+p.RequestID] = internalPendingNet{
			tabID:        tabID,
			requestID:    p.RequestID,
			method:       strings.ToUpper(strings.TrimSpace(p.Request.Method)),
			url:          cleanURL,
			resourceType: p.Type,
			startMs:      time.Now().UnixMilli(),
		}
		b.mu.Unlock()
	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			Response  struct {
				URL        string `json:"url"`
				Status     int    `json:"status"`
				StatusText string `json:"statusText"`
				MimeType   string `json:"mimeType"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
			return
		}
		b.mu.Lock()
		key := sessionID + ":" + p.RequestID
		pend, ok := b.pendingNet[key]
		rawID := b.sessToTab[sessionID]
		tabID := pend.tabID
		if tabID == "" && rawID != "" {
			tabID = "int:" + rawID
		}
		cleanURL := pend.url
		if cleanURL == "" {
			cleanURL = SanitizeNetworkURL(p.Response.URL)
		}
		if cleanURL == "" {
			b.mu.Unlock()
			return
		}
		if ok {
			pend.status = p.Response.Status
			pend.statusText = truncateUTF8(p.Response.StatusText, 64)
			pend.mimeType = truncateUTF8(p.Response.MimeType, 96)
			if p.Type != "" {
				pend.resourceType = p.Type
			}
			b.pendingNet[key] = pend
		}
		b.network = upsertBrowserNetworkEntry(b.network, BrowserNetworkEntry{
			TabID:        tabID,
			RequestID:    p.RequestID,
			Method:       pend.method,
			URL:          cleanURL,
			ResourceType: defaultStr(pend.resourceType, p.Type),
			Status:       p.Response.Status,
			StatusText:   truncateUTF8(p.Response.StatusText, 64),
			MimeType:     truncateUTF8(p.Response.MimeType, 96),
			TimestampMs:  time.Now().UnixMilli(),
		})
		b.mu.Unlock()
	case "Network.loadingFinished":
		var p struct {
			RequestID string `json:"requestId"`
		}
		if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
			return
		}
		key := sessionID + ":" + p.RequestID
		b.mu.Lock()
		pend, ok := b.pendingNet[key]
		delete(b.pendingNet, key)
		if ok && pend.url != "" {
			dur := time.Now().UnixMilli() - pend.startMs
			if dur < 0 {
				dur = 0
			}
			b.network = upsertBrowserNetworkEntry(b.network, BrowserNetworkEntry{
				TabID:        pend.tabID,
				RequestID:    p.RequestID,
				Method:       pend.method,
				URL:          pend.url,
				ResourceType: pend.resourceType,
				Status:       pend.status,
				StatusText:   pend.statusText,
				MimeType:     pend.mimeType,
				DurationMs:   dur,
				TimestampMs:  time.Now().UnixMilli(),
			})
		}
		b.mu.Unlock()
	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			ErrorText string `json:"errorText"`
		}
		if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
			return
		}
		key := sessionID + ":" + p.RequestID
		b.mu.Lock()
		pend, ok := b.pendingNet[key]
		delete(b.pendingNet, key)
		if ok && pend.url != "" {
			dur := time.Now().UnixMilli() - pend.startMs
			if dur < 0 {
				dur = 0
			}
			b.network = upsertBrowserNetworkEntry(b.network, BrowserNetworkEntry{
				TabID:        pend.tabID,
				RequestID:    p.RequestID,
				Method:       pend.method,
				URL:          pend.url,
				ResourceType: defaultStr(pend.resourceType, p.Type),
				Status:       pend.status,
				StatusText:   pend.statusText,
				MimeType:     pend.mimeType,
				DurationMs:   dur,
				Failed:       true,
				ErrorText:    truncateUTF8(p.ErrorText, 160),
				TimestampMs:  time.Now().UnixMilli(),
			})
		}
		b.mu.Unlock()
	}
}

func (b *internalBrowser) pruneNetworkTabLocked(tabID string) {
	kept := b.network[:0]
	for _, e := range b.network {
		if e.TabID != tabID {
			kept = append(kept, e)
		}
	}
	b.network = kept
	for k, p := range b.pendingNet {
		if p.tabID == tabID {
			delete(b.pendingNet, k)
		}
	}
}

func (b *internalBrowser) recordConsole(sessionID, level, text, url string) {
	b.mu.Lock()
	rawID := b.sessToTab[sessionID]
	tabID := ""
	if rawID != "" {
		tabID = "int:" + rawID
	}
	b.console = append(b.console, BrowserConsoleEntry{
		TabID:       tabID,
		Level:       level,
		Text:        text,
		URL:         url,
		TimestampMs: time.Now().UnixMilli(),
	})
	if len(b.console) > MaxBrowserConsoleEntries {
		b.console = append([]BrowserConsoleEntry(nil), b.console[len(b.console)-MaxBrowserConsoleEntries:]...)
	}
	b.mu.Unlock()
}

func (b *internalBrowser) Alive() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.alive && !b.closed
}

func (b *internalBrowser) RefreshTabs(ctx context.Context) error {
	if b.cdp == nil || !b.Alive() {
		return ErrNoSession
	}
	raw, err := b.cdp.Call(ctx, "", "Target.getTargets", map[string]any{})
	if err != nil {
		return err
	}
	var res struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
			Title    string `json:"title"`
			URL      string `json:"url"`
		} `json:"targetInfos"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	b.mu.Lock()
	next := make(map[string]BrowserTab)
	for _, ti := range res.TargetInfos {
		if ti.Type != "page" {
			continue
		}
		_, attached := b.sessions[ti.TargetID]
		slug := BuildTabSlug(BrowserSourceInternal, ti.TargetID, ti.URL, ti.Title)
		next[ti.TargetID] = BrowserTab{
			ID:       "int:" + ti.TargetID,
			Source:   BrowserSourceInternal,
			Brand:    BrowserSourceInternal,
			Slug:     slug,
			Marker:   "@tab:" + slug,
			Title:    ti.Title,
			URL:      ti.URL,
			Shared:   true,
			Attached: attached,
		}
	}
	// Drop stale session mappings for closed targets.
	for targetID, sid := range b.sessions {
		if _, ok := next[targetID]; !ok {
			delete(b.sessions, targetID)
			delete(b.sessToTab, sid)
		}
	}
	b.tabs = next
	b.mu.Unlock()
	return nil
}

func (b *internalBrowser) ListTabs() []BrowserTab {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BrowserTab, 0, len(b.tabs))
	for _, t := range b.tabs {
		out = append(out, t)
	}
	return out
}

func (b *internalBrowser) ensureAttached(ctx context.Context, rawTargetID string) (string, error) {
	b.mu.Lock()
	if sid, ok := b.sessions[rawTargetID]; ok && sid != "" {
		b.mu.Unlock()
		return sid, nil
	}
	b.mu.Unlock()

	raw, err := b.cdp.Call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": rawTargetID,
		"flatten":  true,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.SessionID == "" {
		return "", errors.New("empty CDP sessionId from Target.attachToTarget")
	}
	b.mu.Lock()
	b.sessions[rawTargetID] = res.SessionID
	b.sessToTab[res.SessionID] = rawTargetID
	if t, ok := b.tabs[rawTargetID]; ok {
		t.Attached = true
		b.tabs[rawTargetID] = t
	}
	b.mu.Unlock()

	_, _ = b.cdp.Call(ctx, res.SessionID, "Page.enable", map[string]any{})
	_, _ = b.cdp.Call(ctx, res.SessionID, "Runtime.enable", map[string]any{})
	_, _ = b.cdp.Call(ctx, res.SessionID, "Log.enable", map[string]any{})
	_, _ = b.cdp.Call(ctx, res.SessionID, "Network.enable", map[string]any{"maxTotalBufferSize": 0, "maxResourceBufferSize": 0})
	return res.SessionID, nil
}

func (b *internalBrowser) OpenTab(ctx context.Context, rawURL string) (BrowserTab, error) {
	targetURL := strings.TrimSpace(rawURL)
	if targetURL == "" {
		targetURL = "about:blank"
	} else if err := ValidateAppURL(targetURL); err != nil {
		return BrowserTab{}, err
	}
	raw, err := b.cdp.Call(ctx, "", "Target.createTarget", map[string]any{"url": targetURL})
	if err != nil {
		return BrowserTab{}, err
	}
	var res struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.TargetID == "" {
		return BrowserTab{}, errors.New("failed to create internal browser tab")
	}
	_, _ = b.ensureAttached(ctx, res.TargetID)
	_ = b.RefreshTabs(ctx)
	slug := BuildTabSlug(BrowserSourceInternal, res.TargetID, targetURL, "")
	b.mu.Lock()
	tab, ok := b.tabs[res.TargetID]
	b.mu.Unlock()
	if !ok {
		tab = BrowserTab{
			ID:       "int:" + res.TargetID,
			Source:   BrowserSourceInternal,
			Slug:     slug,
			Marker:   "@tab:" + slug,
			URL:      targetURL,
			Shared:   true,
			Attached: true,
		}
	}
	if b.onChange != nil {
		b.onChange()
	}
	return tab, nil
}

func (b *internalBrowser) CloseTab(ctx context.Context, rawTargetID string) error {
	_, err := b.cdp.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": rawTargetID})
	b.mu.Lock()
	if sid := b.sessions[rawTargetID]; sid != "" {
		delete(b.sessToTab, sid)
	}
	delete(b.sessions, rawTargetID)
	delete(b.tabs, rawTargetID)
	b.mu.Unlock()
	if b.onChange != nil {
		b.onChange()
	}
	return err
}

func (b *internalBrowser) CallCDP(ctx context.Context, tabID, method string, params any) (json.RawMessage, error) {
	_, rawID, ok := ParseBrowserTabID(tabID)
	if !ok {
		rawID = tabID
	}
	sid, err := b.ensureAttached(ctx, rawID)
	if err != nil {
		return nil, err
	}
	return b.cdp.Call(ctx, sid, method, params)
}

func (b *internalBrowser) StartScreencast(ctx context.Context, rawTabID string, quality, maxW, maxH int) error {
	if quality <= 0 {
		quality = DefaultStreamJPEGQuality
	}
	if maxW <= 0 {
		maxW = 1280
	}
	if maxH <= 0 {
		maxH = 720
	}
	_, err := b.CallCDP(ctx, rawTabID, "Page.startScreencast", map[string]any{
		"format":        "jpeg",
		"quality":       quality,
		"maxWidth":      maxW,
		"maxHeight":     maxH,
		"everyNthFrame": 1,
	})
	return err
}

func (b *internalBrowser) StopScreencast(ctx context.Context, rawTabID string) error {
	_, err := b.CallCDP(ctx, rawTabID, "Page.stopScreencast", map[string]any{})
	return err
}

func (b *internalBrowser) Console(tabID string) []BrowserConsoleEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BrowserConsoleEntry
	for _, entry := range b.console {
		if tabID == "" || entry.TabID == tabID {
			out = append(out, entry)
		}
	}
	return out
}

func (b *internalBrowser) Network(tabID string) []BrowserNetworkEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BrowserNetworkEntry
	for _, entry := range b.network {
		if tabID == "" || entry.TabID == tabID {
			out = append(out, entry)
		}
	}
	return out
}

func (b *internalBrowser) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.alive = false
	cdp := b.cdp
	b.cdp = nil
	b.network = nil
	b.pendingNet = nil
	pgid := b.pgid
	cmd := b.cmd
	tmpDir := b.runtimeTmpDir
	profDir := b.profileDir
	eph := b.ephemeralProf
	b.mu.Unlock()

	if cdp != nil {
		bctx, bcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_, _ = cdp.Call(bctx, "", "Browser.close", map[string]any{})
		bcancel()
		_ = cdp.Close()
	}
	if pgid > 0 {
		procgroup.TerminateRemaining(pgid, 600*time.Millisecond)
	} else if cmd != nil && cmd.Process != nil {
		select {
		case <-b.exited:
		case <-time.After(600 * time.Millisecond):
			if runtime.GOOS == "windows" {
				_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
			}
			_ = cmd.Process.Kill()
		}
	}
	select {
	case <-b.exited:
	case <-time.After(2 * time.Second):
	}
	if strings.TrimSpace(tmpDir) != "" && strings.HasPrefix(filepath.Base(tmpDir), "mcu-") {
		_ = os.RemoveAll(tmpDir)
	}
	if eph && strings.TrimSpace(profDir) != "" && strings.HasPrefix(filepath.Base(profDir), "mcup-") {
		_ = os.RemoveAll(profDir)
	}
	return nil
}
