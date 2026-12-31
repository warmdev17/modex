(() => {
  const I18N = window.MODEX_I18N || {};
  const AGENTS = {
    claude: { name: 'Claude Code', icon: 'assets/icons/claude.svg', session: 'Landing page polish', subVi: 'demo-web · SSH trực tiếp', subEn: 'demo-web · Direct SSH' },
    codex: { name: 'Codex', icon: 'assets/icons/codex.svg', session: 'Checkout refactor', subVi: 'store-web · SSH trực tiếp', subEn: 'store-web · Direct SSH' },
    opencode: { name: 'OpenCode', icon: 'assets/icons/opencode.svg', session: 'API schema sync', subVi: 'api-core · Cloud Relay', subEn: 'api-core · Cloud Relay' },
    antigravity: { name: 'Antigravity', icon: 'assets/icons/antigravity.svg', session: 'Vibe Studio sprint', subVi: 'modex · Cloud Relay', subEn: 'modex · Cloud Relay' },
  };

  let currentLang = 'vi';
  let currentTheme = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
  let currentVideoLang = 'vi';
  let heroPlanMode = false;
  let heroAgent = 'claude';
  let studioState = {
    viewport: 'mobile',
    inspect: true,
    route: '/',
    plan: false,
    agent: 'claude',
    issues: true,
    updated: false,
    annotated: false,
    component: '<ProductCard />',
    source: 'src/components/ProductCard.tsx:42',
  };
  let transportMode = 'ssh';
  let undone = false;

  const undoBtn = document.getElementById('wf-undo-btn');
  const osGroup = document.getElementById('install-os-group');
  const themeToggleBtn = document.getElementById('theme-toggle');
  const themeIconSun = document.getElementById('theme-icon-sun');
  const themeIconMoon = document.getElementById('theme-icon-moon');
  const themeMeta = document.querySelector('meta[name="theme-color"]');
  const videoPlayer = document.getElementById('demo-video-player');
  const videoSrc = document.getElementById('demo-video-src');
  const videoTrack = document.getElementById('demo-video-track');
  const VIDEO_ASSETS = {
    vi: {
      src: 'https://github.com/warmdev17/modex/releases/download/v0.2.0-beta.1/modex-demo-vi.mp4',
      poster: 'assets/video/poster-vi.webp',
      vtt: 'assets/video/modex-demo-vi.vtt',
      label: 'Tiếng Việt',
    },
    en: {
      src: 'https://github.com/warmdev17/modex/releases/download/v0.2.0-beta.1/modex-demo-en.mp4',
      poster: 'assets/video/poster-en.webp',
      vtt: 'assets/video/modex-demo-en.vtt',
      label: 'English',
    },
  };

  function applyTheme(theme) {
    currentTheme = theme === 'light' ? 'light' : 'dark';
    document.documentElement.dataset.theme = currentTheme;
    const isLight = currentTheme === 'light';
    if (themeToggleBtn) {
      themeToggleBtn.setAttribute('aria-pressed', String(isLight));
      const label = currentLang === 'vi'
        ? (isLight ? 'Chuyển sang nền tối' : 'Chuyển sang nền sáng')
        : (isLight ? 'Switch to dark mode' : 'Switch to light mode');
      themeToggleBtn.setAttribute('aria-label', label);
      themeToggleBtn.setAttribute('title', label);
    }
    if (themeIconSun) themeIconSun.toggleAttribute('hidden', isLight);
    if (themeIconMoon) themeIconMoon.toggleAttribute('hidden', !isLight);
    if (themeMeta) themeMeta.setAttribute('content', isLight ? '#EFF1F5' : '#1E1E2E');
  }

  function applyVideoLang(lang, forceReload) {
    const next = lang === 'en' ? 'en' : 'vi';
    const changed = next !== currentVideoLang;
    currentVideoLang = next;
    const asset = VIDEO_ASSETS[next];
    document.querySelectorAll('[data-video-lang]').forEach((btn) => {
      const on = btn.getAttribute('data-video-lang') === next;
      btn.classList.toggle('is-active', on);
      btn.setAttribute('aria-pressed', String(on));
    });
    if (videoPlayer && videoSrc && videoTrack && (changed || forceReload)) {
      videoPlayer.setAttribute('poster', asset.poster);
      videoSrc.setAttribute('src', asset.src);
      videoTrack.setAttribute('src', asset.vtt);
      videoTrack.setAttribute('srclang', next);
      videoTrack.setAttribute('label', asset.label);
      if (typeof videoPlayer.load === 'function') videoPlayer.load();
    }
  }

  themeToggleBtn?.addEventListener('click', () => {
    const next = currentTheme === 'light' ? 'dark' : 'light';
    try { localStorage.setItem('modex_theme', next); } catch {}
    applyTheme(next);
  });

  document.querySelectorAll('[data-video-lang]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const next = btn.getAttribute('data-video-lang');
      if (next === 'vi' || next === 'en') applyVideoLang(next, false);
    });
  });

  const t = (key) => (I18N[currentLang] && I18N[currentLang][key]) || key;

  function applyLanguage(lang) {
    if (!I18N[lang]) return;
    currentLang = lang;
    document.documentElement.lang = lang;
    document.title = t('title');

    document.querySelectorAll('[data-i18n]').forEach((el) => {
      const key = el.getAttribute('data-i18n');
      if (key && I18N[lang][key] !== undefined) {
        el.textContent = I18N[lang][key];
      }
    });

    document.querySelectorAll('[data-lang]').forEach((btn) => {
      const active = btn.getAttribute('data-lang') === lang;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', String(active));
    });

    if (undoBtn) {
      undoBtn.textContent = undone ? t('wfUi.undone') : t('wfUi.undo');
    }
    if (osGroup) {
      osGroup.setAttribute('aria-label', lang === 'vi' ? 'Hệ điều hành cài đặt' : 'Host operating system');
    }

    syncHeroCockpit();
    syncStudio();
    syncDesktopCockpit();
    syncTransport();
    applyTheme(currentTheme);
    applyVideoLang(lang, false);
  }

  // Language switcher (default: Vietnamese; persists choice & honors ?lang=en|vi)
  document.querySelectorAll('[data-lang]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const next = btn.getAttribute('data-lang');
      if (!next) return;
      try { localStorage.setItem('modex_lang', next); } catch {}
      applyLanguage(next);
    });
  });

  // ── Hero Live Cockpit Fragment ──────────────────────────────────────
  const heroCockpit = document.getElementById('hero-cockpit');
  const heroChatView = document.getElementById('hero-chat-view');
  const heroPreviewView = document.getElementById('hero-preview-view');
  const heroPlanToggle = document.getElementById('hero-plan-toggle');
  const heroModePill = document.getElementById('hero-mode-pill');
  const heroPlaceholder = document.getElementById('hero-placeholder');
  const heroAgentIcon = document.getElementById('hero-agent-icon');
  const heroSessionName = document.getElementById('hero-session-name');
  const heroSessionSub = document.getElementById('hero-session-sub');

  function syncHeroCockpit() {
    if (!heroCockpit) return;
    const info = AGENTS[heroAgent] || AGENTS.claude;
    heroCockpit.setAttribute('data-mode', heroPlanMode ? 'plan' : 'default');
    if (heroPlanToggle) {
      heroPlanToggle.setAttribute('aria-pressed', String(heroPlanMode));
      heroPlanToggle.textContent = heroPlanMode ? t('heroUi.planActive') : t('heroUi.enablePlan');
    }
    if (heroPlaceholder) {
      heroPlaceholder.textContent = heroPlanMode ? t('heroUi.placeholderPlan') : t('heroUi.placeholder');
    }
    if (heroAgentIcon) heroAgentIcon.src = info.icon;
    if (heroSessionName) heroSessionName.textContent = info.session;
    if (heroSessionSub) heroSessionSub.textContent = currentLang === 'vi' ? info.subVi : info.subEn;
    document.querySelectorAll('[data-hero-agent]').forEach((b) => {
      b.classList.toggle('is-selected', b.getAttribute('data-hero-agent') === heroAgent);
    });
  }

  function toggleHeroPlan() {
    heroPlanMode = !heroPlanMode;
    syncHeroCockpit();
  }

  heroPlanToggle?.addEventListener('click', toggleHeroPlan);
  heroModePill?.addEventListener('click', toggleHeroPlan);

  document.querySelectorAll('[data-hero-agent]').forEach((btn) => {
    btn.addEventListener('click', () => {
      heroAgent = btn.getAttribute('data-hero-agent') || 'claude';
      syncHeroCockpit();
    });
  });

  function openHeroPreview() {
    if (!heroChatView || !heroPreviewView) return;
    heroChatView.hidden = true;
    heroPreviewView.hidden = false;
  }

  function closeHeroPreview() {
    if (!heroChatView || !heroPreviewView) return;
    heroPreviewView.hidden = true;
    heroChatView.hidden = false;
  }

  document.getElementById('hero-open-preview')?.addEventListener('click', openHeroPreview);
  document.getElementById('hero-local-link')?.addEventListener('click', openHeroPreview);
  document.getElementById('hero-close-preview')?.addEventListener('click', closeHeroPreview);
  document.getElementById('hero-back-btn')?.addEventListener('click', closeHeroPreview);

  // ── Section 1: Vibe Code Studio Interactive Lab ─────────────────────
  const studioPanel = document.getElementById('studio-panel');
  const stWebview = document.getElementById('st-webview');
  const stVwLabel = document.getElementById('st-vw-label');
  const stHeaderPath = document.getElementById('st-header-path');
  const stRouteToggle = document.getElementById('st-route-toggle');
  const stRouteBar = document.getElementById('st-route-bar');
  const stUpdatedBanner = document.getElementById('st-updated-banner');
  const stUpdateDot = document.getElementById('st-update-dot');
  const stIssuesPill = document.getElementById('st-issues-pill');
  const stIssuesDrawer = document.getElementById('st-issues-drawer');
  const stInspectBar = document.getElementById('st-inspect-bar');
  const stInspectedComp = document.getElementById('st-inspected-comp');
  const stInspectedSrc = document.getElementById('st-inspected-src');
  const stAnnotateLayer = document.getElementById('st-annotate-layer');
  const stAnnotatePayload = document.getElementById('st-annotate-payload');
  const stInspectToggle = document.getElementById('st-inspect-toggle');
  const stAnnotateBtn = document.getElementById('st-annotate-btn');
  const stAgentIcon = document.getElementById('st-agent-icon');
  const stAgentLabel = document.getElementById('st-agent-label');
  const ctrlInspectSwitch = document.getElementById('ctrl-inspect-switch');
  const ctrlPlanSwitch = document.getElementById('ctrl-plan-switch');
  const ctrlIssuesSwitch = document.getElementById('ctrl-issues-switch');

  function syncStudio() {
    if (!studioPanel || !stWebview) return;
    const info = AGENTS[studioState.agent] || AGENTS.claude;
    studioPanel.setAttribute('data-mode', studioState.plan ? 'plan' : 'default');
    stWebview.setAttribute('data-viewport', studioState.viewport);
    stWebview.setAttribute('data-inspect', studioState.inspect ? 'on' : 'off');
    if (stVwLabel) stVwLabel.textContent = studioState.viewport === 'desktop' ? 'CSS 1280px' : 'CSS 412px';
    if (stHeaderPath) stHeaderPath.textContent = studioState.route === '/' ? ':5173' : `:5173${studioState.route}`;
    if (stUpdatedBanner) stUpdatedBanner.hidden = !studioState.updated;
    if (stUpdateDot) stUpdateDot.hidden = !studioState.updated;
    if (stIssuesPill) stIssuesPill.hidden = !studioState.issues;
    if (!studioState.issues && stIssuesDrawer) stIssuesDrawer.hidden = true;
    if (stInspectBar) stInspectBar.hidden = !studioState.inspect;
    if (stInspectedComp) stInspectedComp.textContent = studioState.component;
    if (stInspectedSrc) stInspectedSrc.textContent = studioState.source;
    if (stAnnotateLayer) stAnnotateLayer.hidden = !studioState.annotated;
    if (stAnnotatePayload) stAnnotatePayload.textContent = `${studioState.component} ${studioState.source}`;
    if (stAgentIcon) stAgentIcon.src = info.icon;
    if (stAgentLabel) stAgentLabel.textContent = info.name;

    if (stInspectToggle) {
      stInspectToggle.classList.toggle('is-active', studioState.inspect);
      stInspectToggle.setAttribute('aria-pressed', String(studioState.inspect));
    }
    if (stAnnotateBtn) {
      stAnnotateBtn.setAttribute('aria-pressed', String(studioState.annotated));
    }
    if (ctrlInspectSwitch) {
      ctrlInspectSwitch.classList.toggle('is-on', studioState.inspect);
      ctrlInspectSwitch.setAttribute('aria-checked', String(studioState.inspect));
    }
    if (ctrlPlanSwitch) {
      ctrlPlanSwitch.classList.toggle('is-on', studioState.plan);
      ctrlPlanSwitch.setAttribute('aria-checked', String(studioState.plan));
    }
    if (ctrlIssuesSwitch) {
      ctrlIssuesSwitch.classList.toggle('is-on', studioState.issues);
      ctrlIssuesSwitch.setAttribute('aria-checked', String(studioState.issues));
    }

    document.querySelectorAll('[data-vp]').forEach((b) => b.classList.toggle('is-active', b.getAttribute('data-vp') === studioState.viewport));
    document.querySelectorAll('[data-ctrl-vp]').forEach((b) => b.classList.toggle('is-active', b.getAttribute('data-ctrl-vp') === studioState.viewport));
    document.querySelectorAll('[data-route]').forEach((b) => b.classList.toggle('is-active', b.getAttribute('data-route') === studioState.route));
    document.querySelectorAll('[data-ctrl-route]').forEach((b) => b.classList.toggle('is-active', b.getAttribute('data-ctrl-route') === studioState.route));
    document.querySelectorAll('[data-ctrl-agent]').forEach((b) => b.classList.toggle('is-active', b.getAttribute('data-ctrl-agent') === studioState.agent));
  }

  document.querySelectorAll('[data-vp], [data-ctrl-vp]').forEach((btn) => {
    btn.addEventListener('click', () => {
      studioState.viewport = btn.getAttribute('data-vp') || btn.getAttribute('data-ctrl-vp') || 'mobile';
      studioState.annotated = false;
      syncStudio();
    });
  });

  document.querySelectorAll('[data-route], [data-ctrl-route]').forEach((btn) => {
    btn.addEventListener('click', () => {
      studioState.route = btn.getAttribute('data-route') || btn.getAttribute('data-ctrl-route') || '/';
      studioState.annotated = false;
      syncStudio();
    });
  });

  document.querySelectorAll('[data-ctrl-agent]').forEach((btn) => {
    btn.addEventListener('click', () => {
      studioState.agent = btn.getAttribute('data-ctrl-agent') || 'claude';
      syncStudio();
    });
  });

  stRouteToggle?.addEventListener('click', () => {
    if (!stRouteBar) return;
    stRouteBar.hidden = !stRouteBar.hidden;
    stRouteToggle.setAttribute('aria-expanded', String(!stRouteBar.hidden));
  });

  function toggleInspect() {
    studioState.inspect = !studioState.inspect;
    if (!studioState.inspect) studioState.annotated = false;
    syncStudio();
  }
  stInspectToggle?.addEventListener('click', toggleInspect);
  ctrlInspectSwitch?.addEventListener('click', toggleInspect);

  ctrlPlanSwitch?.addEventListener('click', () => {
    studioState.plan = !studioState.plan;
    syncStudio();
  });

  ctrlIssuesSwitch?.addEventListener('click', () => {
    studioState.issues = !studioState.issues;
    syncStudio();
  });

  stIssuesPill?.addEventListener('click', () => {
    if (!stIssuesDrawer) return;
    stIssuesDrawer.hidden = !stIssuesDrawer.hidden;
    stIssuesPill.setAttribute('aria-expanded', String(!stIssuesDrawer.hidden));
  });

  document.getElementById('st-clear-issues')?.addEventListener('click', () => {
    studioState.issues = false;
    syncStudio();
  });

  function triggerCodeUpdated() {
    studioState.updated = true;
    syncStudio();
  }
  function markReloaded() {
    studioState.updated = false;
    studioState.annotated = false;
    syncStudio();
  }
  document.getElementById('ctrl-updated-btn')?.addEventListener('click', triggerCodeUpdated);
  document.getElementById('st-reload-btn')?.addEventListener('click', markReloaded);
  document.getElementById('st-banner-reload')?.addEventListener('click', markReloaded);

  function toggleAnnotate() {
    studioState.annotated = !studioState.annotated;
    syncStudio();
  }
  stAnnotateBtn?.addEventListener('click', toggleAnnotate);
  document.getElementById('st-annotate-trigger')?.addEventListener('click', toggleAnnotate);
  document.getElementById('st-chat-chip')?.addEventListener('click', () => {
    studioState.annotated = false;
    syncStudio();
  });

  document.querySelectorAll('[data-inspect-id]').forEach((el) => {
    el.addEventListener('click', () => {
      studioState.inspect = true;
      studioState.annotated = false;
      studioState.component = el.getAttribute('data-component') || '<ProductCard />';
      studioState.source = el.getAttribute('data-source') || 'src/components/ProductCard.tsx:42';
      document.querySelectorAll('[data-inspect-id]').forEach((item) => item.classList.remove('is-inspected'));
      el.classList.add('is-inspected');
      syncStudio();
    });
  });

  // ── Section 3: Workflow Pinned Stage State Sync ─────────────────────
  const wfSteps = [...document.querySelectorAll('[data-step]')];
  const wfTabs = [...document.querySelectorAll('[data-stage-tab]')];
  const wfPanels = [...document.querySelectorAll('[data-stage-panel]')];
  const wfStage = document.getElementById('workflow-stage');

  function setWorkflowStep(idx) {
    const safeIdx = Math.max(0, Math.min(wfSteps.length - 1, idx));
    if (wfStage) wfStage.setAttribute('data-active-step', String(safeIdx));
    wfSteps.forEach((s, i) => s.classList.toggle('is-active', i === safeIdx));
    wfTabs.forEach((b, i) => {
      const on = i === safeIdx;
      b.classList.toggle('is-active', on);
      b.setAttribute('aria-selected', String(on));
    });
    wfPanels.forEach((p, i) => {
      const on = i === safeIdx;
      p.hidden = !on;
      p.classList.toggle('is-active', on);
    });
  }

  wfSteps.forEach((step, i) => {
    step.addEventListener('click', () => setWorkflowStep(i));
    step.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setWorkflowStep(i); }
    });
  });
  wfTabs.forEach((tab, i) => tab.addEventListener('click', () => setWorkflowStep(i)));

  if ('IntersectionObserver' in window && wfSteps.length) {
    const wfObserver = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) {
          const idx = Number(e.target.getAttribute('data-step'));
          if (!Number.isNaN(idx)) setWorkflowStep(idx);
        }
      }
    }, { rootMargin: '-38% 0px -42% 0px', threshold: 0.1 });
    wfSteps.forEach((step) => wfObserver.observe(step));
  }

  // ── Section 1.5: Modex Desktop Interactive Cockpit ──────────────────
  let desktopHost = 'local';
  let desktopTab = 'viewer';
  const dtWorkspace = document.getElementById('dt-workspace');
  const dtChip = document.getElementById('dt-transport-chip');
  const dtEditorNote = document.getElementById('dt-editor-note');
  function syncDesktopCockpit() {
    if (dtWorkspace) {
      dtWorkspace.textContent = desktopHost === 'relay' ? 'vps-prod:/srv/modex-store' : '~/work/modex-store';
    }
    if (dtChip) {
      dtChip.textContent = desktopHost === 'relay' ? 'relay · e2e ssh' : 'local · auto-started';
    }
    document.querySelectorAll('[data-dt-host]').forEach((b) => {
      const active = b.getAttribute('data-dt-host') === desktopHost;
      b.classList.toggle('is-active', active);
      b.setAttribute('aria-pressed', String(active));
    });
    document.querySelectorAll('[data-dt-tab]').forEach((b) => {
      const active = b.getAttribute('data-dt-tab') === desktopTab;
      b.classList.toggle('is-active', active);
      b.setAttribute('aria-selected', String(active));
    });
    document.querySelectorAll('[data-dt-panel]').forEach((p) => {
      p.hidden = p.getAttribute('data-dt-panel') !== desktopTab;
    });
  }
  document.querySelectorAll('[data-dt-host]').forEach((btn) => {
    btn.addEventListener('click', () => {
      desktopHost = btn.getAttribute('data-dt-host') === 'relay' ? 'relay' : 'local';
      syncDesktopCockpit();
    });
  });
  document.querySelectorAll('[data-dt-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      desktopTab = btn.getAttribute('data-dt-tab') === 'inspector' ? 'inspector' : 'viewer';
      syncDesktopCockpit();
    });
  });
  document.getElementById('dt-jump-file')?.addEventListener('click', () => {
    desktopTab = 'viewer';
    syncDesktopCockpit();
  });
  document.getElementById('dt-open-editor')?.addEventListener('click', () => {
    if (!dtEditorNote) return;
    dtEditorNote.hidden = false;
    dtEditorNote.textContent = currentLang === 'vi'
      ? 'Đã gọi external editor (VS Code / Cursor / Neovim) mà không qua shell.'
      : 'Launched external editor (VS Code / Cursor / Neovim) safely without a shell.';
    setTimeout(() => { dtEditorNote.hidden = true; }, 2600);
  });

  // Install OS switcher & copy command inside Workflow State 0
  const INSTALL_CMDS = {
    desktop: '1. Download Modex Desktop (.deb / .rpm / .dmg / -setup.exe)\n2. Open modex-desktop — built-in local host auto-starts\n3. Optional: switch to remote SSH / Cloud Relay in Settings -> Hosts',
    posix: 'curl -fsSL https://modex.io.vn/install.sh | sh\nmodex doctor\nmodex service install --workspace ~/work/app',
    windows: 'irm https://modex.io.vn/install.ps1 | iex\nmodex doctor\nmodex service install --workspace C:\\work\\app',
  };
  const copyBtn = document.getElementById('copy-install-cmd');
  const installCmd = document.getElementById('install-cmd');
  function syncInstallOS(osName) {
    const key = osName === 'windows' ? 'windows' : (osName === 'desktop' ? 'desktop' : 'posix');
    document.querySelectorAll('[data-install-os]').forEach((b) => {
      const on = b.getAttribute('data-install-os') === key;
      b.classList.toggle('is-active', on);
      b.setAttribute('aria-pressed', String(on));
    });
    if (installCmd) installCmd.textContent = INSTALL_CMDS[key];
  }
  document.querySelectorAll('[data-install-os]').forEach((btn) => {
    btn.addEventListener('click', () => syncInstallOS(btn.getAttribute('data-install-os') || 'posix'));
  });
  copyBtn?.addEventListener('click', async () => {
    const text = installCmd?.textContent || '';
    try { await navigator.clipboard.writeText(text); } catch {}
    copyBtn.textContent = t('wfUi.copied');
    setTimeout(() => { copyBtn.textContent = t('wfUi.copy'); }, 1800);
  });

  // Progressively hydrate latest GitHub release tag/links with strict semver validation
  const RELEASE_TAG_RE = /^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$/;
  async function hydrateLatestRelease() {
    if (typeof fetch !== 'function') return;
    const ctrl = typeof AbortController === 'function' ? new AbortController() : null;
    const timer = ctrl ? setTimeout(() => ctrl.abort(), 3500) : null;
    try {
      const resp = await fetch('https://api.github.com/repos/warmdev17/modex/releases?per_page=5', {
        headers: { Accept: 'application/vnd.github+json' },
        signal: ctrl ? ctrl.signal : undefined,
      });
      if (!resp.ok) return;
      const items = await resp.json();
      if (!Array.isArray(items)) return;
      const latest = items.find((r) => (
        r && !r.draft
        && typeof r.tag_name === 'string'
        && RELEASE_TAG_RE.test(r.tag_name)
        && Array.isArray(r.assets)
        && r.assets.some((a) => a && typeof a.name === 'string' && a.name.endsWith('.apk'))
      ));
      if (!latest) return;
      const tag = latest.tag_name;
      document.querySelectorAll('[data-release-link]').forEach((el) => {
        el.setAttribute('href', `https://github.com/warmdev17/modex/releases/tag/${tag}`);
      });
      document.querySelectorAll('[data-release-ver]').forEach((el) => {
        el.textContent = tag;
      });
    } catch {
      // Keep static fallback tag cleanly on offline/rate-limited visitors.
    } finally {
      if (timer) clearTimeout(timer);
    }
  }

  // Transport mode switcher inside Workflow State 1
  const wfRouteVal = document.getElementById('wf-route-val');
  function syncTransport() {
    document.querySelectorAll('[data-transport]').forEach((b) => {
      b.classList.toggle('is-active', b.getAttribute('data-transport') === transportMode);
    });
    if (!wfRouteVal) return;
    if (transportMode === 'ssh') wfRouteVal.textContent = 'LAN / Tailscale · TCP 22';
    else if (transportMode === 'relay') wfRouteVal.textContent = 'WSS Relay · E2E SSH';
    else wfRouteVal.textContent = currentLang === 'vi' ? 'SSH trước, tự chuyển Relay' : 'SSH first, Relay fallback';
  }
  document.querySelectorAll('[data-transport]').forEach((btn) => {
    btn.addEventListener('click', () => {
      transportMode = btn.getAttribute('data-transport') || 'ssh';
      syncTransport();
    });
  });

  // Checkpoint undo toggle inside Workflow State 2
  undoBtn?.addEventListener('click', () => {
    undone = !undone;
    undoBtn.classList.toggle('is-active', undone);
    undoBtn.textContent = undone ? t('wfUi.undone') : t('wfUi.undo');
  });

  // ── Section 4: Stats Interactive Slider ─────────────────────────────
  const slider = document.getElementById('turns-slider');
  const turnsVal = document.getElementById('turns-value');
  const hoursRes = document.getElementById('hours-result');

  function updateSliderFigure() {
    if (!slider || !turnsVal || !hoursRes) return;
    const turns = Number(slider.value) || 12;
    turnsVal.textContent = String(turns);
    const hours = ((turns * 4 * 5) / 60).toFixed(1);
    hoursRes.textContent = hours;
  }
  slider?.addEventListener('input', updateSliderFigure);
  updateSliderFigure();

  // ── Scroll Reveals & Signature Shutter Observer ─────────────────────
  const revealTargets = [...document.querySelectorAll('[data-reveal], [data-shutter]')];
  const revealVisible = () => {
    const thresholdY = window.innerHeight * 1.12;
    for (const el of revealTargets) {
      if (el.classList.contains('is-in')) continue;
      if (el.getBoundingClientRect().top <= thresholdY) {
        el.classList.add('is-in');
      }
    }
  };
  if ('IntersectionObserver' in window && revealTargets.length) {
    const revealIo = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) {
          e.target.classList.add('is-in');
          revealIo.unobserve(e.target);
        }
      }
    }, { rootMargin: '0px 0px 14% 0px', threshold: 0.01 });
    revealTargets.forEach((el) => revealIo.observe(el));
    addEventListener('scroll', revealVisible, { passive: true });
    revealVisible();
  } else {
    revealTargets.forEach((el) => el.classList.add('is-in'));
  }

  // Initialize theme & language cleanly (defaults: dark glass, Vietnamese)
  const urlParams = new URLSearchParams(location.search);
  const urlTheme = urlParams.get('theme');
  let savedTheme = null;
  try { savedTheme = localStorage.getItem('modex_theme'); } catch {}
  applyTheme(urlTheme === 'light' || urlTheme === 'dark'
    ? urlTheme
    : (savedTheme === 'light' || savedTheme === 'dark' ? savedTheme : 'dark'));

  const urlLang = urlParams.get('lang');
  let savedLang = null;
  try { savedLang = localStorage.getItem('modex_lang'); } catch {}
  const initialLang = (urlLang === 'en' || urlLang === 'vi')
    ? urlLang
    : (savedLang === 'en' || savedLang === 'vi' ? savedLang : 'vi');
  applyLanguage(initialLang);
  applyVideoLang(initialLang, true);
  hydrateLatestRelease();
})();
