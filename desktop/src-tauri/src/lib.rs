use serde::{Deserialize, Serialize};
use std::ffi::OsString;
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Arc, Mutex};
use std::time::{Duration, Instant};
use tauri::image::Image;
use tauri::menu::{IsMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{Emitter, Manager, RunEvent, State, UserAttentionType, WindowEvent};
use tauri_plugin_deep_link::DeepLinkExt;
use tauri_plugin_opener::OpenerExt;

const MAX_DEEP_LINK_QUEUE: usize = 16;
const MAX_DEEP_LINK_LEN: usize = 4096;
const DEEP_LINK_EVENT: &str = "modex://deep-link";
const WINDOW_VISIBILITY_EVENT: &str = "modex://window-visibility";
const TRAY_ID: &str = "modex-tray";
const TRAY_NEW_CHAT_URI: &str = "modex://new-chat";
const MAX_TRAY_RECENT_CHATS: usize = 3;
const MAX_TRAY_TITLE_CHARS: usize = 42;
const MAX_TRAY_HOST_CHARS: usize = 16;
const TRAY_CLICK_FOCUS_GRACE: Duration = Duration::from_millis(350);
const DEFERRED_FOCUS_DELAY: Duration = Duration::from_millis(50);
const TRAY_ICON_PNG: &[u8] = include_bytes!("../icons/32x32.png");

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct BridgeConfig {
    pub url: String,
    pub ws_url: String,
    pub token: String,
    #[serde(default)]
    pub version: Option<String>,
}

struct RunningBridge {
    child: Child,
    // Kept open intentionally so `modex __desktop-bridge --exit-on-stdin-eof` stays alive until drop/exit.
    _stdin: ChildStdin,
    config: BridgeConfig,
}

impl RunningBridge {
    fn shutdown(mut self) {
        drop(self._stdin);
        if let Ok(None) = self.child.try_wait() {
            let _ = self.child.kill();
        }
        let _ = self.child.wait();
    }
}

#[derive(Default)]
pub struct BridgeManager {
    inner: Mutex<Option<RunningBridge>>,
}

impl BridgeManager {
    pub fn get_or_start(&self) -> Result<BridgeConfig, String> {
        let mut guard = self
            .inner
            .lock()
            .map_err(|_| "bridge state lock poisoned".to_string())?;
        if let Some(existing) = guard.as_mut() {
            if let Ok(None) = existing.child.try_wait() {
                return Ok(existing.config.clone());
            }
            if let Some(dead) = guard.take() {
                dead.shutdown();
            }
        }
        let started = spawn_modex_bridge()?;
        let cfg = started.config.clone();
        *guard = Some(started);
        Ok(cfg)
    }

    pub fn restart(&self) -> Result<BridgeConfig, String> {
        let mut guard = self
            .inner
            .lock()
            .map_err(|_| "bridge state lock poisoned".to_string())?;
        if let Some(prev) = guard.take() {
            prev.shutdown();
        }
        let started = spawn_modex_bridge()?;
        let cfg = started.config.clone();
        *guard = Some(started);
        Ok(cfg)
    }

    pub fn stop(&self) {
        if let Ok(mut guard) = self.inner.lock() {
            if let Some(prev) = guard.take() {
                prev.shutdown();
            }
        }
    }
}

#[derive(Default)]
pub struct DeepLinkQueue {
    items: Mutex<Vec<String>>,
}

impl DeepLinkQueue {
    fn push(&self, uri: String) {
        if let Ok(mut guard) = self.items.lock() {
            if guard.iter().any(|existing| existing == &uri) {
                return;
            }
            if guard.len() >= MAX_DEEP_LINK_QUEUE {
                guard.remove(0);
            }
            guard.push(uri);
        }
    }

    fn take_all(&self) -> Vec<String> {
        if let Ok(mut guard) = self.items.lock() {
            std::mem::take(&mut *guard)
        } else {
            Vec::new()
        }
    }
}

pub struct TrayBehavior {
    close_to_tray: AtomicBool,
    quitting: AtomicBool,
    focused: AtomicBool,
    last_focused_at: Mutex<Option<Instant>>,
}

impl Default for TrayBehavior {
    fn default() -> Self {
        Self {
            close_to_tray: AtomicBool::new(true),
            quitting: AtomicBool::new(false),
            focused: AtomicBool::new(false),
            last_focused_at: Mutex::new(None),
        }
    }
}

pub fn should_hide_on_close(close_to_tray: bool, quitting: bool, has_tray: bool) -> bool {
    close_to_tray && !quitting && has_tray
}

impl TrayBehavior {
    fn note_focus_changed(&self, is_focused: bool) {
        let was_focused = self.focused.swap(is_focused, Ordering::SeqCst);
        if is_focused {
            if let Ok(mut guard) = self.last_focused_at.lock() {
                *guard = None;
            }
        } else if was_focused {
            if let Ok(mut guard) = self.last_focused_at.lock() {
                *guard = Some(Instant::now());
            }
        }
    }

    fn clear_focus_for_hide(&self) {
        self.focused.store(false, Ordering::SeqCst);
        if let Ok(mut guard) = self.last_focused_at.lock() {
            *guard = None;
        }
    }

    fn should_hide_on_click(&self, visible: bool, minimized: bool, is_focused: bool) -> bool {
        let cached_focused = self.focused.load(Ordering::SeqCst);
        let last_focused_at = self.last_focused_at.lock().ok().and_then(|g| *g);
        should_hide_on_tray_click(
            visible,
            minimized,
            is_focused,
            cached_focused,
            last_focused_at,
            Instant::now(),
        )
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
pub struct TrayRecentChat {
    #[serde(default)]
    pub host_id: String,
    #[serde(default)]
    pub host_name: String,
    #[serde(default)]
    pub thread_id: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub running: bool,
    #[serde(default)]
    pub unread: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq, Eq)]
pub struct TrayStatePayload {
    #[serde(default)]
    pub recent_chats: Vec<TrayRecentChat>,
    #[serde(default)]
    pub unread_count: usize,
    #[serde(default)]
    pub waiting_count: usize,
    #[serde(default)]
    pub running_count: usize,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TrayUpdateDiff {
    pub badge_changed: bool,
    pub tooltip_changed: bool,
    pub menu_changed: bool,
    pub has_badge: bool,
    pub tooltip: String,
    pub recent_chats: Vec<TrayRecentChat>,
}

pub struct TrayDynamicState {
    recent_chats: Vec<TrayRecentChat>,
    menu_labels: Vec<String>,
    has_badge: bool,
    tooltip: String,
    base_icon: Option<Image<'static>>,
    badged_icon: Option<Image<'static>>,
}

impl Default for TrayDynamicState {
    fn default() -> Self {
        Self {
            recent_chats: Vec::new(),
            menu_labels: Vec::new(),
            has_badge: false,
            tooltip: "Modex".to_string(),
            base_icon: None,
            badged_icon: None,
        }
    }
}

impl TrayDynamicState {
    fn set_icons(&mut self, base: Option<Image<'static>>, badged: Option<Image<'static>>) {
        self.base_icon = base;
        self.badged_icon = badged;
    }

    pub fn apply_update(
        &mut self,
        recent_chats: Vec<TrayRecentChat>,
        unread_count: usize,
        waiting_count: usize,
        running_count: usize,
    ) -> TrayUpdateDiff {
        let next_chats: Vec<TrayRecentChat> = recent_chats
            .into_iter()
            .take(MAX_TRAY_RECENT_CHATS)
            .collect();
        let next_labels: Vec<String> = next_chats.iter().map(format_recent_chat_label).collect();
        let has_badge = unread_count > 0 || waiting_count > 0;
        let tooltip = format_tray_tooltip(unread_count, waiting_count, running_count);

        let badge_changed = has_badge != self.has_badge;
        let tooltip_changed = tooltip != self.tooltip;
        let menu_changed = next_labels != self.menu_labels;

        self.recent_chats = next_chats.clone();
        self.menu_labels = next_labels;
        self.has_badge = has_badge;
        self.tooltip = tooltip.clone();

        TrayUpdateDiff {
            badge_changed,
            tooltip_changed,
            menu_changed,
            has_badge,
            tooltip,
            recent_chats: next_chats,
        }
    }
}

pub fn should_hide_on_tray_click(
    visible: bool,
    minimized: bool,
    is_focused: bool,
    cached_focused: bool,
    last_focused_at: Option<Instant>,
    now: Instant,
) -> bool {
    visible
        && !minimized
        && (is_focused
            || cached_focused
            || last_focused_at
                .is_some_and(|t| now.saturating_duration_since(t) < TRAY_CLICK_FOCUS_GRACE))
}

pub fn sanitize_tray_label(raw: &str, max_chars: usize) -> String {
    if max_chars == 0 {
        return String::new();
    }
    let normalized = raw
        .chars()
        .map(|c| {
            if c.is_control() || c.is_whitespace() {
                ' '
            } else {
                c
            }
        })
        .collect::<String>();
    let collapsed = normalized.split_whitespace().collect::<Vec<_>>().join(" ");
    if collapsed.chars().count() <= max_chars {
        return collapsed;
    }
    if max_chars == 1 {
        return "…".to_string();
    }
    let mut head: String = collapsed.chars().take(max_chars - 1).collect();
    let trimmed_len = head.trim_end().len();
    head.truncate(trimmed_len);
    head.push('…');
    head
}

pub fn format_recent_chat_label(chat: &TrayRecentChat) -> String {
    let status = chat.status.trim().to_ascii_lowercase();
    let prefix = match status.as_str() {
        "waiting" | "unread" | "attention" | "needs_attention" | "approval" | "question" => "● ",
        "running" | "streaming" | "working" | "in_progress" => "◐ ",
        "" if chat.unread => "● ",
        "" if chat.running => "◐ ",
        _ => "",
    };
    let mut title = sanitize_tray_label(&chat.title, MAX_TRAY_TITLE_CHARS);
    if title.is_empty() {
        title = sanitize_tray_label(&chat.thread_id, MAX_TRAY_TITLE_CHARS);
    }
    if title.is_empty() {
        title = "Untitled".to_string();
    }
    let host = sanitize_tray_label(&chat.host_name, MAX_TRAY_HOST_CHARS);
    if host.is_empty() {
        format!("{prefix}{title}")
    } else {
        format!("{prefix}{title} · {host}")
    }
}

pub fn format_tray_tooltip(unread_count: usize, waiting_count: usize, running_count: usize) -> String {
    let mut parts = Vec::new();
    if waiting_count > 0 {
        parts.push(format!("{waiting_count} waiting"));
    }
    if unread_count > 0 {
        parts.push(format!("{unread_count} unread"));
    }
    if running_count > 0 {
        parts.push(format!("{running_count} running"));
    }
    if parts.is_empty() {
        "Modex".to_string()
    } else {
        format!("Modex — {}", parts.join(" · "))
    }
}

pub fn percent_encode_uri_component(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    for &b in raw.as_bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push('%');
            const HEX: &[u8; 16] = b"0123456789ABCDEF";
            out.push(HEX[(b >> 4) as usize] as char);
            out.push(HEX[(b & 0x0F) as usize] as char);
        }
    }
    out
}

pub fn build_tray_open_uri(host_id: &str, thread_id: &str) -> Option<String> {
    let host = host_id.trim();
    let thread = thread_id.trim();
    if host.is_empty() || thread.is_empty() {
        return None;
    }
    let uri = format!(
        "modex://open?host={}&thread={}",
        percent_encode_uri_component(host),
        percent_encode_uri_component(thread)
    );
    is_valid_modex_deep_link(&uri).then_some(uri)
}

fn source_over_rgba(dst: [u8; 4], src_rgb: [u8; 3], src_alpha: f32) -> [u8; 4] {
    let sa = src_alpha.clamp(0.0, 1.0);
    if sa <= 0.0 {
        return dst;
    }
    let da = dst[3] as f32 / 255.0;
    let out_a = sa + da * (1.0 - sa);
    if out_a <= 0.0 {
        return [0, 0, 0, 0];
    }
    let blend = |dc: u8, sc: u8| -> u8 {
        let d = dc as f32 / 255.0;
        let s = sc as f32 / 255.0;
        (((s * sa + d * da * (1.0 - sa)) / out_a) * 255.0)
            .round()
            .clamp(0.0, 255.0) as u8
    };
    [
        blend(dst[0], src_rgb[0]),
        blend(dst[1], src_rgb[1]),
        blend(dst[2], src_rgb[2]),
        (out_a * 255.0).round().clamp(0.0, 255.0) as u8,
    ]
}

pub fn composite_tray_badge_rgba(base_rgba: &[u8], width: u32, height: u32) -> Vec<u8> {
    let expected = (width as usize)
        .checked_mul(height as usize)
        .and_then(|px| px.checked_mul(4));
    if expected != Some(base_rgba.len()) || width == 0 || height == 0 {
        return base_rgba.to_vec();
    }
    let mut out = base_rgba.to_vec();
    let size = width.min(height) as f32;
    let cx = width as f32 - size * 0.21875;
    let cy = size * 0.21875;
    let outer_r = size * 0.1875;
    let inner_r = size * 0.11875;
    const OUTLINE_RGB: [u8; 3] = [0x1E, 0x1E, 0x2E];
    const BADGE_RGB: [u8; 3] = [0xFF, 0x5C, 0x77];

    for y in 0..height {
        let dy = (y as f32 + 0.5) - cy;
        for x in 0..width {
            let dx = (x as f32 + 0.5) - cx;
            let dist = (dx * dx + dy * dy).sqrt();
            let outer_a = (outer_r + 0.5 - dist).clamp(0.0, 1.0);
            if outer_a <= 0.0 {
                continue;
            }
            let idx = ((y * width + x) * 4) as usize;
            let mut px = [out[idx], out[idx + 1], out[idx + 2], out[idx + 3]];
            px = source_over_rgba(px, OUTLINE_RGB, outer_a);
            let inner_a = (inner_r + 0.5 - dist).clamp(0.0, 1.0);
            if inner_a > 0.0 {
                px = source_over_rgba(px, BADGE_RGB, inner_a);
            }
            out[idx..idx + 4].copy_from_slice(&px);
        }
    }
    out
}

pub fn linux_wm_focus_commands(
    pid: u32,
    hyprland: Option<&str>,
    sway: Option<&str>,
    i3: Option<&str>,
    display: Option<&str>,
    wayland_display: Option<&str>,
) -> Vec<(&'static str, Vec<String>)> {
    let has = |val: Option<&str>| val.is_some_and(|s| !s.trim().is_empty());
    if has(hyprland) {
        return vec![(
            "hyprctl",
            vec![
                "dispatch".to_string(),
                "focuswindow".to_string(),
                format!("pid:{pid}"),
            ],
        )];
    }
    if has(sway) {
        return vec![(
            "swaymsg",
            vec![format!("[pid={pid}]"), "focus".to_string()],
        )];
    }
    if has(i3) {
        return vec![(
            "i3-msg",
            vec![format!("[pid={pid}]"), "focus".to_string()],
        )];
    }
    if has(display) && !has(wayland_display) {
        return vec![(
            "xdotool",
            vec![
                "search".to_string(),
                "--pid".to_string(),
                pid.to_string(),
                "windowactivate".to_string(),
            ],
        )];
    }
    Vec::new()
}

pub fn parse_wmctrl_window_id(stdout: &str, pid: u32) -> Option<String> {
    for line in stdout.lines() {
        let mut parts = line.split_whitespace();
        let wid = parts.next()?;
        let _desktop = parts.next();
        let line_pid = parts.next()?.parse::<u32>().ok()?;
        if line_pid == pid && wid.starts_with("0x") {
            return Some(wid.to_string());
        }
    }
    None
}

pub fn parse_niri_window_id(stdout: &str, pid: u32) -> Option<u64> {
    let windows: serde_json::Value = serde_json::from_str(stdout).ok()?;
    let list = windows.as_array()?;
    for entry in list {
        let Some(entry_pid) = entry.get("pid").and_then(|v| v.as_u64()) else {
            continue;
        };
        if entry_pid == u64::from(pid) {
            return entry.get("id").and_then(|v| v.as_u64());
        }
    }
    None
}

#[cfg(target_os = "linux")]
fn spawn_linux_wm_focus(pid: u32) {
    let niri_socket = std::env::var("NIRI_SOCKET").ok();
    if niri_socket.as_deref().is_some_and(|s| !s.trim().is_empty()) {
        if let Ok(output) = Command::new("niri")
            .args(["msg", "-j", "windows"])
            .stdin(Stdio::null())
            .stderr(Stdio::null())
            .output()
        {
            if output.status.success() {
                if let Some(wid) =
                    parse_niri_window_id(&String::from_utf8_lossy(&output.stdout), pid)
                {
                    if let Ok(mut child) = Command::new("niri")
                        .args(["msg", "action", "focus-window", "--id", &wid.to_string()])
                        .stdin(Stdio::null())
                        .stdout(Stdio::null())
                        .stderr(Stdio::null())
                        .spawn()
                    {
                        let _ = child.wait();
                        return;
                    }
                }
            }
        }
    }

    let hyprland = std::env::var("HYPRLAND_INSTANCE_SIGNATURE").ok();
    let sway = std::env::var("SWAYSOCK").ok();
    let i3 = std::env::var("I3SOCK").ok();
    let display = std::env::var("DISPLAY").ok();
    let wayland_display = std::env::var("WAYLAND_DISPLAY").ok();
    let commands = linux_wm_focus_commands(
        pid,
        hyprland.as_deref(),
        sway.as_deref(),
        i3.as_deref(),
        display.as_deref(),
        wayland_display.as_deref(),
    );
    if commands.is_empty() {
        return;
    }

    let is_x11_fallback = commands.first().is_some_and(|(bin, _)| *bin == "xdotool");
    if is_x11_fallback {
        if let Ok(output) = Command::new("wmctrl")
            .arg("-lp")
            .stdin(Stdio::null())
            .stderr(Stdio::null())
            .output()
        {
            if output.status.success() {
                if let Some(wid) =
                    parse_wmctrl_window_id(&String::from_utf8_lossy(&output.stdout), pid)
                {
                    if let Ok(mut child) = Command::new("wmctrl")
                        .args(["-i", "-a", &wid])
                        .stdin(Stdio::null())
                        .stdout(Stdio::null())
                        .stderr(Stdio::null())
                        .spawn()
                    {
                        let _ = child.wait();
                        return;
                    }
                }
            }
        }
    }

    for (bin, args) in commands {
        if let Ok(mut child) = Command::new(bin)
            .args(&args)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
        {
            let _ = child.wait();
        }
    }
}

#[cfg(windows)]
fn focus_window_native_windows(win: &tauri::WebviewWindow) {
    use windows_sys::Win32::Foundation::HWND;
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        BringWindowToTop, IsIconic, SetForegroundWindow, ShowWindow, SW_RESTORE, SW_SHOW,
    };
    if let Ok(raw_hwnd) = win.hwnd() {
        let hwnd: HWND = raw_hwnd.0 as HWND;
        unsafe {
            if IsIconic(hwnd) != 0 {
                let _ = ShowWindow(hwnd, SW_RESTORE);
            } else {
                let _ = ShowWindow(hwnd, SW_SHOW);
            }
            let _ = BringWindowToTop(hwnd);
            let _ = SetForegroundWindow(hwnd);
        }
    }
}

pub fn is_valid_modex_deep_link(raw: &str) -> bool {
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.len() > MAX_DEEP_LINK_LEN {
        return false;
    }
    if trimmed.bytes().any(|b| b < 0x20 || b == 0x7f) {
        return false;
    }
    trimmed.len() >= 8 && trimmed[..8].eq_ignore_ascii_case("modex://")
}

pub fn extract_modex_deep_links<S: AsRef<str>>(args: &[S]) -> Vec<String> {
    args.iter()
        .map(|s| s.as_ref().trim())
        .filter(|s| is_valid_modex_deep_link(s))
        .map(str::to_string)
        .collect()
}

fn push_and_emit_deep_link(app: &tauri::AppHandle, uri: String) {
    if !is_valid_modex_deep_link(&uri) {
        return;
    }
    app.state::<DeepLinkQueue>().push(uri.clone());
    let _ = app.emit(DEEP_LINK_EVENT, uri);
}

fn hide_main_window(app: &tauri::AppHandle) {
    app.state::<TrayBehavior>().clear_focus_for_hide();
    let _ = app.emit(WINDOW_VISIBILITY_EVENT, serde_json::json!({ "hidden": true }));
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.hide();
    }
}

fn show_and_focus_main(app: &tauri::AppHandle) {
    let _ = app.emit(WINDOW_VISIBILITY_EVENT, serde_json::json!({ "hidden": false }));
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        #[cfg(windows)]
        focus_window_native_windows(&win);
    }

    let handle = app.clone();
    std::thread::spawn(move || {
        // Avoid tao 0.38.0's async visibility race after show()/unminimize().
        std::thread::sleep(DEFERRED_FOCUS_DELAY);
        let main_handle = handle.clone();
        let _ = handle.run_on_main_thread(move || {
            if let Some(win) = main_handle.get_webview_window("main") {
                let _ = win.unminimize();
                let _ = win.show();
                #[cfg(windows)]
                focus_window_native_windows(&win);
                let _ = win.set_focus();
                let _ = win.request_user_attention(Some(UserAttentionType::Informational));
            }
        });
        #[cfg(target_os = "linux")]
        spawn_linux_wm_focus(std::process::id());
    });
}

pub fn candidate_modex_paths_for_os(
    env_bin: Option<&str>,
    current_exe: Option<&Path>,
    home_dir: Option<&Path>,
    is_macos: bool,
    is_windows: bool,
) -> Vec<PathBuf> {
    let mut candidates = Vec::new();
    if let Some(explicit) = env_bin.map(str::trim).filter(|s| !s.is_empty()) {
        candidates.push(PathBuf::from(explicit));
    }
    let bin_name = if is_windows { "modex.exe" } else { "modex" };
    let sidecar_name = if is_windows {
        "modex-bridge.exe"
    } else {
        "modex-bridge"
    };
    if let Some(exe_dir) = current_exe.and_then(|p| p.parent()) {
        // Prefer bundled `modex-bridge` sidecar over sibling CLI `modex` (e.g. shared /usr/bin/ on Linux).
        candidates.push(exe_dir.join(sidecar_name));
        candidates.push(exe_dir.join(bin_name));
    }
    if let Some(home) = home_dir {
        candidates.push(home.join(".local").join("bin").join(bin_name));
    }
    if is_macos {
        candidates.push(PathBuf::from("/opt/homebrew/bin/modex"));
        candidates.push(PathBuf::from("/usr/local/bin/modex"));
    }
    candidates.push(PathBuf::from(bin_name));
    candidates
}

pub fn candidate_modex_paths(
    env_bin: Option<&str>,
    current_exe: Option<&Path>,
    home_dir: Option<&Path>,
) -> Vec<PathBuf> {
    candidate_modex_paths_for_os(
        env_bin,
        current_exe,
        home_dir,
        cfg!(target_os = "macos"),
        cfg!(windows),
    )
}

fn resolve_modex_binary() -> PathBuf {
    let env_bin = std::env::var("MODEX_BIN").ok();
    let cur_exe = std::env::current_exe().ok();
    let home = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from);
    let list = candidate_modex_paths(env_bin.as_deref(), cur_exe.as_deref(), home.as_deref());
    for p in &list {
        if p.components().count() > 1 && p.is_file() {
            return p.clone();
        }
    }
    list.into_iter().last().unwrap_or_else(|| PathBuf::from("modex"))
}

pub fn parse_bridge_config_line(line: &str) -> Result<BridgeConfig, String> {
    let trimmed = line.trim();
    if trimmed.is_empty() {
        return Err("empty handshake line from modex bridge".to_string());
    }
    let cfg: BridgeConfig = serde_json::from_str(trimmed)
        .map_err(|e| format!("invalid handshake JSON from modex bridge: {e}"))?;
    if cfg.url.trim().is_empty() || cfg.ws_url.trim().is_empty() || cfg.token.trim().is_empty() {
        return Err("incomplete bridge config (url, ws_url, token required)".to_string());
    }
    Ok(cfg)
}

fn append_stderr_tail(buf: &mut String, line: &str) {
    if buf.len() > 2048 {
        let mut cut = buf.len() - 1024;
        while cut < buf.len() && !buf.is_char_boundary(cut) {
            cut += 1;
        }
        buf.drain(..cut);
    }
    if !buf.is_empty() {
        buf.push('\n');
    }
    buf.push_str(line);
}

fn spawn_modex_bridge() -> Result<RunningBridge, String> {
    let bin = resolve_modex_binary();
    let mut cmd = Command::new(&bin);
    cmd.args([
        "__desktop-bridge",
        "--client-kind",
        "desktop",
        "--auto-start-local-host",
        "--exit-on-stdin-eof",
        "--listen",
        "127.0.0.1:0",
    ])
    .stdin(Stdio::piped())
    .stdout(Stdio::piped())
    .stderr(Stdio::piped());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }
    let mut child = cmd
        .spawn()
        .map_err(|e| format!("Failed starting {}: {e}", bin.display()))?;

    let stdin = child
        .stdin
        .take()
        .ok_or_else(|| "missing stdin pipe for modex bridge".to_string())?;
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "missing stdout pipe for modex bridge".to_string())?;
    let stderr = child.stderr.take();

    let stderr_tail = Arc::new(Mutex::new(String::new()));
    if let Some(err_stream) = stderr {
        let tail_ref = Arc::clone(&stderr_tail);
        std::thread::spawn(move || {
            let reader = BufReader::new(err_stream);
            for line in reader.lines().map_while(Result::ok) {
                if let Ok(mut buf) = tail_ref.lock() {
                    append_stderr_tail(&mut buf, &line);
                }
            }
        });
    }

    let (tx, rx) = mpsc::channel::<Result<BridgeConfig, String>>();
    std::thread::spawn(move || {
        let mut reader = BufReader::new(stdout);
        let mut first_line = String::new();
        match reader.read_line(&mut first_line) {
            Ok(0) => {
                let _ = tx.send(Err("modex bridge exited before emitting bridge config".to_string()));
                return;
            }
            Ok(_) => {
                let _ = tx.send(parse_bridge_config_line(&first_line));
            }
            Err(e) => {
                let _ = tx.send(Err(format!("failed reading modex bridge stdout: {e}")));
                return;
            }
        }
        // Keep draining stdout so the child never blocks on pipe writes.
        let mut discard = String::new();
        while let Ok(n) = reader.read_line(&mut discard) {
            if n == 0 {
                break;
            }
            discard.clear();
        }
    });

    match rx.recv_timeout(Duration::from_secs(10)) {
        Ok(Ok(config)) => Ok(RunningBridge {
            child,
            _stdin: stdin,
            config,
        }),
        Ok(Err(err)) => {
            drop(stdin);
            let _ = child.kill();
            let _ = child.wait();
            let tail = stderr_tail.lock().map(|g| g.clone()).unwrap_or_default();
            if tail.is_empty() {
                Err(err)
            } else {
                Err(format!("{err}: {tail}"))
            }
        }
        Err(_) => {
            drop(stdin);
            let _ = child.kill();
            let _ = child.wait();
            Err("Timed out waiting for modex bridge handshake (10s)".to_string())
        }
    }
}

fn load_tray_icons(app: &tauri::App) -> (Option<Image<'static>>, Option<Image<'static>>) {
    match Image::from_bytes(TRAY_ICON_PNG) {
        Ok(img) => {
            let width = img.width();
            let height = img.height();
            let base_rgba = img.rgba().to_vec();
            let badged_rgba = composite_tray_badge_rgba(&base_rgba, width, height);
            let base = Image::new_owned(base_rgba, width, height);
            let badged = Image::new_owned(badged_rgba, width, height);
            (Some(base), Some(badged))
        }
        Err(err) => {
            eprintln!("modex tray icon decode failed: {err}");
            let fallback = app.default_window_icon().cloned().map(Image::to_owned);
            (fallback.clone(), fallback)
        }
    }
}

fn resolve_restart_executable(
    current_exe: Option<PathBuf>,
    appimage_env: Option<OsString>,
    argv0: Option<OsString>,
) -> Option<PathBuf> {
    if let Some(appimage) = appimage_env {
        if !appimage.is_empty() {
            let candidate = PathBuf::from(appimage);
            if candidate.is_file() {
                return Some(candidate);
            }
        }
    }
    if let Some(exe) = current_exe {
        if let Some(raw) = exe.to_str() {
            if let Some(stripped) = raw.strip_suffix(" (deleted)") {
                let candidate = PathBuf::from(stripped);
                if candidate.is_file() {
                    return Some(candidate);
                }
            }
        }
        if exe.is_file() {
            return Some(exe);
        }
    }
    if let Some(arg0) = argv0 {
        if !arg0.is_empty() {
            let candidate = PathBuf::from(arg0);
            if candidate.is_file() {
                return Some(candidate);
            }
        }
    }
    None
}

#[cfg(unix)]
fn build_relaunch_command(exe: &Path, current_pid: u32) -> (OsString, Vec<OsString>, Vec<(OsString, OsString)>) {
    (
        OsString::from("sh"),
        vec![
            OsString::from("-c"),
            OsString::from(
                "pid=\"$1\"; exe=\"$2\"; i=0; while kill -0 \"$pid\" 2>/dev/null && [ \"$i\" -lt 100 ]; do sleep 0.05; i=$((i+1)); done; sleep 0.15; exec \"$exe\"",
            ),
            OsString::from("_"),
            OsString::from(current_pid.to_string()),
            exe.as_os_str().to_os_string(),
        ],
        vec![],
    )
}

#[allow(dead_code)]
fn build_windows_relaunch_command(
    exe: &Path,
    current_pid: u32,
) -> (OsString, Vec<OsString>, Vec<(OsString, OsString)>) {
    (
        OsString::from("powershell"),
        vec![
            OsString::from("-NoProfile"),
            OsString::from("-WindowStyle"),
            OsString::from("Hidden"),
            OsString::from("-Command"),
            OsString::from(
                "Wait-Process -Id ([int]$env:MODEX_RESTART_PID) -Timeout 5 -ErrorAction SilentlyContinue; Start-Sleep -Milliseconds 150; Start-Process -FilePath $env:MODEX_RESTART_EXE",
            ),
        ],
        vec![
            (OsString::from("MODEX_RESTART_PID"), OsString::from(current_pid.to_string())),
            (OsString::from("MODEX_RESTART_EXE"), exe.as_os_str().to_os_string()),
        ],
    )
}

#[cfg(windows)]
fn build_relaunch_command(
    exe: &Path,
    current_pid: u32,
) -> (OsString, Vec<OsString>, Vec<(OsString, OsString)>) {
    build_windows_relaunch_command(exe, current_pid)
}

fn spawn_detached_relaunch(exe: &Path, current_pid: u32) -> Result<(), String> {
    let (program, args, envs) = build_relaunch_command(exe, current_pid);
    let mut cmd = Command::new(program);
    cmd.args(args)
        .envs(envs)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.process_group(0);
    }
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }
    cmd.spawn()
        .map(|_| ())
        .map_err(|err| format!("failed spawning relaunch helper for {}: {err}", exe.display()))
}

fn request_app_restart(app_handle: &tauri::AppHandle) -> Result<(), String> {
    let exe = resolve_restart_executable(
        std::env::current_exe().ok(),
        std::env::var_os("APPIMAGE"),
        std::env::args_os().next(),
    )
    .ok_or_else(|| "could not resolve Modex Desktop executable path for restart".to_string())?;
    spawn_detached_relaunch(&exe, std::process::id())?;
    app_handle.state::<BridgeManager>().stop();
    app_handle
        .state::<TrayBehavior>()
        .quitting
        .store(true, Ordering::SeqCst);
    app_handle.exit(0);
    Ok(())
}

fn build_tray_menu(
    app: &tauri::AppHandle,
    recent_chats: &[TrayRecentChat],
) -> tauri::Result<Menu<tauri::Wry>> {
    let mut recent_items: Vec<MenuItem<tauri::Wry>> = Vec::new();
    for (idx, chat) in recent_chats.iter().take(MAX_TRAY_RECENT_CHATS).enumerate() {
        recent_items.push(MenuItem::with_id(
            app,
            format!("recent:{idx}"),
            format_recent_chat_label(chat),
            true,
            None::<&str>,
        )?);
    }
    let sep_recent = if recent_items.is_empty() {
        None
    } else {
        Some(PredefinedMenuItem::separator(app)?)
    };
    let new_chat_item = MenuItem::with_id(app, "new_chat", "New Chat", true, None::<&str>)?;
    let show_item = MenuItem::with_id(app, "show", "Show Modex", true, None::<&str>)?;
    let hide_item = MenuItem::with_id(app, "hide", "Hide Modex", true, None::<&str>)?;
    let sep_actions = PredefinedMenuItem::separator(app)?;
    let restart_item = MenuItem::with_id(app, "restart", "Restart Modex", true, None::<&str>)?;
    let quit_item = MenuItem::with_id(app, "quit", "Quit", true, None::<&str>)?;

    let mut refs: Vec<&dyn IsMenuItem<tauri::Wry>> = Vec::with_capacity(recent_items.len() + 7);
    for item in &recent_items {
        refs.push(item);
    }
    if let Some(sep) = &sep_recent {
        refs.push(sep);
    }
    refs.push(&new_chat_item);
    refs.push(&show_item);
    refs.push(&hide_item);
    refs.push(&sep_actions);
    refs.push(&restart_item);
    refs.push(&quit_item);
    Menu::with_items(app, &refs)
}

fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let (base_icon, badged_icon) = load_tray_icons(app);
    if let Ok(mut state) = app.state::<Mutex<TrayDynamicState>>().lock() {
        state.set_icons(base_icon.clone(), badged_icon);
    }
    let menu = build_tray_menu(app.handle(), &[])?;

    let mut builder = TrayIconBuilder::with_id(TRAY_ID)
        .tooltip("Modex")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app_handle, event| {
            let id = event.id.as_ref();
            if let Some(idx_str) = id.strip_prefix("recent:") {
                if let Ok(idx) = idx_str.parse::<usize>() {
                    let chat = app_handle
                        .state::<Mutex<TrayDynamicState>>()
                        .lock()
                        .ok()
                        .and_then(|s| s.recent_chats.get(idx).cloned());
                    show_and_focus_main(app_handle);
                    if let Some(chat) = chat {
                        if let Some(uri) = build_tray_open_uri(&chat.host_id, &chat.thread_id) {
                            push_and_emit_deep_link(app_handle, uri);
                        }
                    }
                }
                return;
            }
            match id {
                "new_chat" => {
                    show_and_focus_main(app_handle);
                    push_and_emit_deep_link(app_handle, TRAY_NEW_CHAT_URI.to_string());
                }
                "show" => show_and_focus_main(app_handle),
                "hide" => hide_main_window(app_handle),
                "restart" => {
                    if let Err(err) = request_app_restart(app_handle) {
                        eprintln!("modex tray restart failed: {err}");
                    }
                }
                "quit" => {
                    app_handle
                        .state::<TrayBehavior>()
                        .quitting
                        .store(true, Ordering::SeqCst);
                    app_handle.exit(0);
                }
                _ => {}
            }
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                let app_handle = tray.app_handle();
                if let Some(win) = app_handle.get_webview_window("main") {
                    let visible = win.is_visible().unwrap_or(false);
                    let minimized = win.is_minimized().unwrap_or(false);
                    let is_focused = win.is_focused().unwrap_or(false);
                    if app_handle
                        .state::<TrayBehavior>()
                        .should_hide_on_click(visible, minimized, is_focused)
                    {
                        hide_main_window(app_handle);
                    } else {
                        show_and_focus_main(app_handle);
                    }
                }
            }
        });

    if let Some(icon) = base_icon.or_else(|| app.default_window_icon().cloned().map(Image::to_owned))
    {
        builder = builder.icon(icon);
    }
    let _tray = builder.build(app)?;
    Ok(())
}

#[tauri::command]
fn update_tray_state(
    app: tauri::AppHandle,
    tray_state: State<'_, Mutex<TrayDynamicState>>,
    payload: TrayStatePayload,
) {
    let (diff, next_icon) = {
        let Ok(mut state) = tray_state.lock() else {
            return;
        };
        let diff = state.apply_update(
            payload.recent_chats,
            payload.unread_count,
            payload.waiting_count,
            payload.running_count,
        );
        let icon = if diff.badge_changed {
            if diff.has_badge {
                state.badged_icon.clone()
            } else {
                state.base_icon.clone()
            }
        } else {
            None
        };
        (diff, icon)
    };

    let Some(tray) = app.tray_by_id(TRAY_ID) else {
        return;
    };
    if let Some(icon) = next_icon {
        let _ = tray.set_icon(Some(icon));
    }
    if diff.tooltip_changed {
        let _ = tray.set_tooltip(Some(diff.tooltip.as_str()));
    }
    if diff.menu_changed {
        if let Ok(menu) = build_tray_menu(&app, &diff.recent_chats) {
            let _ = tray.set_menu(Some(menu));
        }
    }
}

#[tauri::command]
fn get_bridge_config(state: State<'_, BridgeManager>) -> Result<BridgeConfig, String> {
    state.get_or_start()
}

#[tauri::command]
fn restart_bridge(state: State<'_, BridgeManager>) -> Result<BridgeConfig, String> {
    state.restart()
}

#[tauri::command]
fn restart_app(app: tauri::AppHandle) -> Result<(), String> {
    request_app_restart(&app)
}

#[tauri::command]
fn focus_main_window(app: tauri::AppHandle) -> Result<(), String> {
    if app.get_webview_window("main").is_none() {
        return Err("main window unavailable".to_string());
    }
    show_and_focus_main(&app);
    Ok(())
}

#[tauri::command]
fn set_close_to_tray(enabled: bool, state: State<'_, TrayBehavior>) {
    state.close_to_tray.store(enabled, Ordering::SeqCst);
}

pub fn simplify_windows_verbatim_path(raw: &str) -> String {
    if let Some(rest) = raw.strip_prefix(r"\\?\UNC\") {
        format!(r"\\{rest}")
    } else if let Some(rest) = raw.strip_prefix(r"\\?\") {
        rest.to_string()
    } else {
        raw.to_string()
    }
}

pub fn validate_desktop_installer_path(raw_path: &str, cache_root: &Path) -> Result<PathBuf, String> {
    if raw_path.is_empty()
        || raw_path.trim() != raw_path
        || raw_path.bytes().any(|b| b < 0x20 || b == 0x7f)
    {
        return Err("invalid installer path".to_string());
    }
    let root_meta = std::fs::symlink_metadata(cache_root)
        .map_err(|e| format!("installer cache directory unavailable: {e}"))?;
    if root_meta.file_type().is_symlink() || !root_meta.is_dir() {
        return Err("installer cache directory must be a real directory".to_string());
    }
    let canon_root = cache_root
        .canonicalize()
        .map_err(|e| format!("installer cache directory unavailable: {e}"))?;
    let canon_file = Path::new(raw_path)
        .canonicalize()
        .map_err(|e| format!("installer file not found: {e}"))?;
    if canon_file.parent() != Some(canon_root.as_path()) {
        return Err("refusing to open installer outside the desktop update cache".to_string());
    }
    if !canon_file.is_file() {
        return Err("installer path is not a regular file".to_string());
    }
    let name = canon_file
        .file_name()
        .and_then(|n| n.to_str())
        .ok_or_else(|| "invalid installer filename".to_string())?;
    let allowed_suffixes = [".dmg", "-setup.exe", ".deb", ".rpm", ".tar.gz"];
    if !name.starts_with("modex-desktop_") || !allowed_suffixes.iter().any(|s| name.ends_with(s)) {
        return Err("refusing to open unexpected file type".to_string());
    }
    Ok(canon_file)
}

fn validate_external_http_url(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.len() > 2048 || trimmed.chars().any(|c| c.is_control()) {
        return Err("invalid external URL".to_string());
    }
    let parsed = tauri::Url::parse(trimmed).map_err(|_| "invalid external URL".to_string())?;
    match parsed.scheme() {
        "http" | "https" => Ok(parsed.as_str().to_string()),
        _ => Err("only http and https URLs are allowed".to_string()),
    }
}

#[tauri::command]
fn open_external_url(app: tauri::AppHandle, url: String) -> Result<(), String> {
    let safe = validate_external_http_url(&url)?;
    app.opener()
        .open_url(safe, None::<&str>)
        .map_err(|err| format!("failed opening external URL: {err}"))
}

#[tauri::command]
fn open_downloaded_installer(
    app: tauri::AppHandle,
    path: String,
    reveal_only: Option<bool>,
) -> Result<(), String> {
    let cache_root = app
        .path()
        .cache_dir()
        .map_err(|e| format!("cannot resolve OS cache directory: {e}"))?
        .join("modex")
        .join("desktop-updates");
    let valid = validate_desktop_installer_path(&path, &cache_root)?;
    if reveal_only.unwrap_or(false) {
        app.opener()
            .reveal_item_in_dir(&valid)
            .map_err(|e| format!("could not reveal installer folder: {e}"))
    } else {
        let open_target = if cfg!(windows) {
            simplify_windows_verbatim_path(&valid.to_string_lossy())
        } else {
            valid.to_string_lossy().into_owned()
        };
        app.opener()
            .open_path(open_target, None::<&str>)
            .map_err(|e| format!("could not open installer: {e}"))
    }
}

#[tauri::command]
fn take_pending_deep_links(state: State<'_, DeepLinkQueue>) -> Vec<String> {
    state.take_all()
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let window_state_flags = tauri_plugin_window_state::StateFlags::all()
        .difference(tauri_plugin_window_state::StateFlags::VISIBLE);

    let app = tauri::Builder::default()
        // single-instance MUST be registered first in Tauri v2.
        .plugin(tauri_plugin_single_instance::init(|app, argv, _cwd| {
            show_and_focus_main(app);
            for uri in extract_modex_deep_links(&argv) {
                push_and_emit_deep_link(app, uri);
            }
        }))
        .plugin(
            tauri_plugin_window_state::Builder::new()
                .with_state_flags(window_state_flags)
                .build(),
        )
        .plugin(tauri_plugin_deep_link::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_opener::init())
        .manage(BridgeManager::default())
        .manage(DeepLinkQueue::default())
        .manage(TrayBehavior::default())
        .manage(Mutex::new(TrayDynamicState::default()))
        .on_window_event(|window, event| {
            if window.label() != "main" {
                return;
            }
            match event {
                WindowEvent::Focused(is_focused) => {
                    window
                        .app_handle()
                        .state::<TrayBehavior>()
                        .note_focus_changed(*is_focused);
                }
                WindowEvent::CloseRequested { api, .. } => {
                    let app_handle = window.app_handle();
                    let tray = app_handle.state::<TrayBehavior>();
                    let has_tray = app_handle.tray_by_id(TRAY_ID).is_some();
                    if should_hide_on_close(
                        tray.close_to_tray.load(Ordering::SeqCst),
                        tray.quitting.load(Ordering::SeqCst),
                        has_tray,
                    ) {
                        api.prevent_close();
                        tray.clear_focus_for_hide();
                        let _ = app_handle.emit(
                            WINDOW_VISIBILITY_EVENT,
                            serde_json::json!({ "hidden": true }),
                        );
                        let _ = window.hide();
                    }
                }
                _ => {}
            }
        })
        .setup(|app| {
            if let Err(err) = setup_tray(app) {
                eprintln!("modex tray setup skipped: {err}");
            }
            let handle = app.handle().clone();
            app.deep_link().on_open_url(move |event| {
                show_and_focus_main(&handle);
                for url in event.urls() {
                    push_and_emit_deep_link(&handle, url.to_string());
                }
            });
            if let Ok(Some(initial_urls)) = app.deep_link().get_current() {
                for url in initial_urls {
                    app.state::<DeepLinkQueue>().push(url.to_string());
                }
            }
            let argv: Vec<String> = std::env::args().skip(1).collect();
            for uri in extract_modex_deep_links(&argv) {
                app.state::<DeepLinkQueue>().push(uri);
            }
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            get_bridge_config,
            restart_bridge,
            restart_app,
            focus_main_window,
            set_close_to_tray,
            update_tray_state,
            take_pending_deep_links,
            open_external_url,
            open_downloaded_installer
        ])
        .build(tauri::generate_context!())
        .expect("error building Modex Desktop application");

    app.run(|app_handle, event| match event {
        RunEvent::ExitRequested { api, .. } => {
            let tray = app_handle.state::<TrayBehavior>();
            let has_tray = app_handle.tray_by_id(TRAY_ID).is_some();
            if should_hide_on_close(
                tray.close_to_tray.load(Ordering::SeqCst),
                tray.quitting.load(Ordering::SeqCst),
                has_tray,
            ) {
                api.prevent_exit();
            }
        }
        RunEvent::Exit => {
            app_handle.state::<BridgeManager>().stop();
        }
        _ => {}
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_valid_handshake_json() {
        let line = r#"{"url":"http://127.0.0.1:41234","ws_url":"ws://127.0.0.1:41234/api/ws","token":"deadbeef","version":"0.1.0-dev"}"#;
        let parsed = parse_bridge_config_line(line).expect("valid config");
        assert_eq!(parsed.url, "http://127.0.0.1:41234");
        assert_eq!(parsed.ws_url, "ws://127.0.0.1:41234/api/ws");
        assert_eq!(parsed.token, "deadbeef");
        assert_eq!(parsed.version.as_deref(), Some("0.1.0-dev"));
    }

    #[test]
    fn rejects_incomplete_or_malformed_handshake() {
        assert!(parse_bridge_config_line("").is_err());
        assert!(parse_bridge_config_line(r#"{"url":"http://127.0.0.1:1"}"#).is_err());
        assert!(parse_bridge_config_line("not json").is_err());
    }

    #[test]
    fn orders_binary_candidates_correctly() {
        let exe = Path::new("/opt/modex/modex-desktop");
        let home = Path::new("/home/tester");
        let list = candidate_modex_paths(Some("/custom/modex"), Some(exe), Some(home));
        assert_eq!(list[0], PathBuf::from("/custom/modex"));
        assert_eq!(
            list[1],
            PathBuf::from(if cfg!(windows) {
                "/opt/modex/modex-bridge.exe"
            } else {
                "/opt/modex/modex-bridge"
            })
        );
        assert_eq!(
            list[2],
            PathBuf::from(if cfg!(windows) {
                "/opt/modex/modex.exe"
            } else {
                "/opt/modex/modex"
            })
        );
        assert_eq!(
            list[3],
            home.join(".local")
                .join("bin")
                .join(if cfg!(windows) { "modex.exe" } else { "modex" })
        );
        assert_eq!(
            list.last(),
            Some(&PathBuf::from(if cfg!(windows) {
                "modex.exe"
            } else {
                "modex"
            }))
        );
    }

    #[test]
    fn includes_macos_homebrew_fallbacks_before_bare_path() {
        let list = candidate_modex_paths_for_os(None, None, None, true, false);
        assert_eq!(
            list,
            vec![
                PathBuf::from("/opt/homebrew/bin/modex"),
                PathBuf::from("/usr/local/bin/modex"),
                PathBuf::from("modex"),
            ]
        );
    }

    #[test]
    fn filters_modex_deep_links_safely() {
        let args = vec![
            "--flag",
            "https://example.com",
            "modex://pair/v1?h=1.2.3.4",
            "MODEX://open?host=local&thread=cx-1",
            "modex://bad\nline",
        ];
        assert_eq!(
            extract_modex_deep_links(&args),
            vec![
                "modex://pair/v1?h=1.2.3.4".to_string(),
                "MODEX://open?host=local&thread=cx-1".to_string(),
            ]
        );
        let too_long = format!("modex://pair/v1?h={}", "a".repeat(MAX_DEEP_LINK_LEN));
        assert!(!is_valid_modex_deep_link(&too_long));
    }

    #[test]
    fn accepts_tray_new_chat_deep_link() {
        assert_eq!(TRAY_NEW_CHAT_URI, "modex://new-chat");
        assert!(is_valid_modex_deep_link(TRAY_NEW_CHAT_URI));
        assert!(is_valid_modex_deep_link("MODEX://new-chat"));
        assert_eq!(
            extract_modex_deep_links(&["--flag", TRAY_NEW_CHAT_URI, "https://example.com"]),
            vec!["modex://new-chat".to_string()]
        );
    }

    #[test]
    fn truncates_utf8_stderr_tail_without_panicking() {
        let mut buf = "ệ".repeat(800); // 2400 bytes, every char is 3 bytes
        append_stderr_tail(&mut buf, "final line");
        assert!(buf.ends_with("final line"));
        assert!(buf.len() <= 1100);
    }

    #[test]
    fn validates_desktop_installer_path_strictly() {
        let unique = format!(
            "modex-installer-test-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        );
        let root = std::env::temp_dir().join(unique);
        let cache = root.join("cache");
        let outside = root.join("outside");
        std::fs::create_dir_all(&cache).unwrap();
        std::fs::create_dir_all(&outside).unwrap();

        let good = cache.join("modex-desktop_0.1.0-dev.114_linux_amd64.deb");
        std::fs::write(&good, b"deb").unwrap();
        let ok = validate_desktop_installer_path(&good.to_string_lossy(), &cache).unwrap();
        assert_eq!(ok, good.canonicalize().unwrap());

        let wrong_ext = cache.join("modex-desktop_0.1.0-dev.114_linux_amd64.sh");
        std::fs::write(&wrong_ext, b"echo hi").unwrap();
        assert!(validate_desktop_installer_path(&wrong_ext.to_string_lossy(), &cache).is_err());

        let wrong_prefix = cache.join("evil.deb");
        std::fs::write(&wrong_prefix, b"deb").unwrap();
        assert!(validate_desktop_installer_path(&wrong_prefix.to_string_lossy(), &cache).is_err());

        let external = outside.join("modex-desktop_0.1.0-dev.114_linux_amd64.deb");
        std::fs::write(&external, b"deb").unwrap();
        assert!(validate_desktop_installer_path(&external.to_string_lossy(), &cache).is_err());

        let traversal = cache.join("../outside/modex-desktop_0.1.0-dev.114_linux_amd64.deb");
        assert!(validate_desktop_installer_path(&traversal.to_string_lossy(), &cache).is_err());

        let nested = cache.join("sub");
        std::fs::create_dir_all(&nested).unwrap();
        let nested_file = nested.join("modex-desktop_0.1.0-dev.114_linux_amd64.deb");
        std::fs::write(&nested_file, b"deb").unwrap();
        assert!(validate_desktop_installer_path(&nested_file.to_string_lossy(), &cache).is_err());

        assert!(validate_desktop_installer_path("", &cache).is_err());
        assert!(validate_desktop_installer_path(&format!(" {}", good.to_string_lossy()), &cache).is_err());
        assert_eq!(simplify_windows_verbatim_path(r"\\?\C:\Users\me\AppData\modex-desktop_x.exe"), r"C:\Users\me\AppData\modex-desktop_x.exe");
        assert_eq!(simplify_windows_verbatim_path(r"\\?\UNC\srv\share\x.exe"), r"\\srv\share\x.exe");

        #[cfg(unix)]
        {
            let link = cache.join("modex-desktop_0.1.0-dev.114_linux_amd64.rpm");
            std::os::unix::fs::symlink(&external, &link).unwrap();
            assert!(validate_desktop_installer_path(&link.to_string_lossy(), &cache).is_err());

            let symlink_root = root.join("cache-link");
            std::os::unix::fs::symlink(&cache, &symlink_root).unwrap();
            assert!(validate_desktop_installer_path(&good.to_string_lossy(), &symlink_root).is_err());
        }

        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn composites_tray_badge_preserving_dimensions_and_transparent_corners() {
        let base_img = tauri::image::Image::from_bytes(TRAY_ICON_PNG).expect("valid 32x32 icon");
        assert_eq!(base_img.width(), 32);
        assert_eq!(base_img.height(), 32);
        let base = base_img.rgba();
        let badged = composite_tray_badge_rgba(base, 32, 32);
        assert_eq!(badged.len(), base.len());

        let px = |buf: &[u8], x: usize, y: usize| -> [u8; 4] {
            let i = (y * 32 + x) * 4;
            [buf[i], buf[i + 1], buf[i + 2], buf[i + 3]]
        };

        // Transparent rounded corners stay completely untouched.
        for &(x, y) in &[(0, 0), (31, 0), (0, 31), (31, 31)] {
            assert_eq!(px(&badged, x, y), px(base, x, y), "corner ({x},{y}) altered");
            assert_eq!(px(&badged, x, y)[3], 0, "corner ({x},{y}) should stay transparent");
        }

        // Top-right badge center (25, 7) is solid coral (#FF5C77).
        assert_eq!(px(&badged, 25, 7), [0xFF, 0x5C, 0x77, 0xFF]);
        // Surrounding outline ring around the dot uses dark #1E1E2E.
        assert_eq!(px(&badged, 25, 2), [0x1E, 0x1E, 0x2E, 0xFF]);
        // Bottom-left quadrant remains byte-identical.
        assert_eq!(px(&badged, 6, 24), px(base, 6, 24));

        // Blank transparent canvas also composites cleanly without edge halos.
        let blank = vec![0u8; 32 * 32 * 4];
        let blank_badged = composite_tray_badge_rgba(&blank, 32, 32);
        assert_eq!(px(&blank_badged, 31, 0)[3], 0);
        assert_eq!(px(&blank_badged, 25, 7), [0xFF, 0x5C, 0x77, 0xFF]);

        // Mismatched buffer lengths return unchanged bytes without panicking.
        let short = vec![1u8, 2, 3];
        assert_eq!(composite_tray_badge_rgba(&short, 32, 32), short);
    }

    #[test]
    fn sanitizes_and_truncates_utf8_tray_labels_safely() {
        assert_eq!(
            sanitize_tray_label("  Sửa\n\tlỗi\r\n   đăng nhập  ", 48),
            "Sửa lỗi đăng nhập"
        );
        let long_vi = "Điều phối đa tác tử tiếng Việt có dấu rất dài";
        let truncated = sanitize_tray_label(long_vi, 12);
        assert_eq!(truncated.chars().count(), 12);
        assert!(truncated.ends_with('…'));
        assert_eq!(sanitize_tray_label("x", 1), "x");
        assert_eq!(sanitize_tray_label("xy", 1), "…");
        assert_eq!(sanitize_tray_label("abc", 0), "");
        assert_eq!(sanitize_tray_label("\u{0000}\n\t ", 20), "");

        let waiting = TrayRecentChat {
            host_id: "h1".into(),
            host_name: "Máy\nchính".into(),
            thread_id: "t1".into(),
            title: "Cập nhật giao diện\tđiện thoại".into(),
            status: "waiting".into(),
            ..Default::default()
        };
        assert_eq!(
            format_recent_chat_label(&waiting),
            "● Cập nhật giao diện điện thoại · Máy chính"
        );

        let running = TrayRecentChat {
            status: "running".into(),
            title: "   ".into(),
            host_name: String::new(),
            ..waiting.clone()
        };
        assert_eq!(format_recent_chat_label(&running), "◐ t1");

        let idle = TrayRecentChat {
            status: "idle".into(),
            title: "\u{0007}".into(),
            thread_id: String::new(),
            host_name: String::new(),
            host_id: "h1".into(),
            ..Default::default()
        };
        assert_eq!(format_recent_chat_label(&idle), "Untitled");

        // Exact frontend shape from tauriNative.ts (booleans, no `status`, extra fields ignored).
        let fe_json = r#"{
            "recent_chats": [
                {
                    "host_id": "local",
                    "host_name": "This computer",
                    "thread_id": "cx-1",
                    "title": "Fix tray",
                    "agent": "codex",
                    "workspace": "/home/me/app",
                    "updated_at": 1735000000,
                    "running": true,
                    "unread": true
                },
                {
                    "host_id": "vps",
                    "host_name": "VPS",
                    "thread_id": "cx-2",
                    "title": "Run tests",
                    "agent": "codex",
                    "workspace": "/srv/app",
                    "updated_at": 1735000001,
                    "running": true,
                    "unread": false
                }
            ],
            "unread_count": 1,
            "waiting_count": 2,
            "running_count": 1
        }"#;
        let payload: TrayStatePayload = serde_json::from_str(fe_json).expect("valid FE payload");
        assert_eq!(payload.unread_count, 1);
        assert_eq!(payload.waiting_count, 2);
        assert_eq!(payload.running_count, 1);
        assert_eq!(
            format_recent_chat_label(&payload.recent_chats[0]),
            "● Fix tray · This computer"
        );
        assert_eq!(
            format_recent_chat_label(&payload.recent_chats[1]),
            "◐ Run tests · VPS"
        );
    }

    #[test]
    fn builds_percent_encoded_tray_deep_link_uris() {
        let uri = build_tray_open_uri("vps 1/a&b=c", "tiếng việt#2?x%y")
            .expect("valid uri");
        assert_eq!(
            uri,
            "modex://open?host=vps%201%2Fa%26b%3Dc&thread=ti%E1%BA%BFng%20vi%E1%BB%87t%232%3Fx%25y"
        );
        assert!(is_valid_modex_deep_link(&uri));

        assert_eq!(
            build_tray_open_uri("host-1.local_2~x", "cx-9"),
            Some("modex://open?host=host-1.local_2~x&thread=cx-9".to_string())
        );
        assert!(build_tray_open_uri("  ", "cx-9").is_none());
        assert!(build_tray_open_uri("local", "\t").is_none());
    }

    #[test]
    fn formats_tray_tooltip_from_nonzero_counts() {
        assert_eq!(format_tray_tooltip(0, 0, 0), "Modex");
        assert_eq!(
            format_tray_tooltip(2, 1, 3),
            "Modex — 1 waiting · 2 unread · 3 running"
        );
        assert_eq!(format_tray_tooltip(0, 0, 4), "Modex — 4 running");
    }

    #[test]
    fn decides_left_click_hide_with_focus_loss_grace_window() {
        let now = Instant::now();
        let just_lost = Some(now - Duration::from_millis(120));
        let stale_lost = Some(now - Duration::from_millis(400));

        assert!(should_hide_on_tray_click(true, false, true, false, None, now));
        assert!(should_hide_on_tray_click(true, false, false, true, None, now));
        assert!(should_hide_on_tray_click(true, false, false, false, just_lost, now));
        assert!(!should_hide_on_tray_click(true, false, false, false, stale_lost, now));
        assert!(!should_hide_on_tray_click(true, true, true, true, just_lost, now));
        assert!(!should_hide_on_tray_click(false, false, true, true, just_lost, now));
    }

    #[test]
    fn selects_linux_wm_focus_command_and_parses_wmctrl_pid_exactly() {
        assert_eq!(
            linux_wm_focus_commands(42, Some("sig"), Some("/tmp/sway"), Some("/tmp/i3"), Some(":0"), Some("wayland-0")),
            vec![("hyprctl", vec!["dispatch".into(), "focuswindow".into(), "pid:42".into()])]
        );
        assert_eq!(
            linux_wm_focus_commands(42, None, Some("/tmp/sway"), Some("/tmp/i3"), Some(":0"), Some("wayland-0")),
            vec![("swaymsg", vec!["[pid=42]".into(), "focus".into()])]
        );
        assert_eq!(
            linux_wm_focus_commands(42, Some(" "), None, Some("/tmp/i3"), Some(":0"), None),
            vec![("i3-msg", vec!["[pid=42]".into(), "focus".into()])]
        );
        assert!(
            linux_wm_focus_commands(42, None, None, None, Some(":0"), Some("wayland-0")).is_empty()
        );
        assert_eq!(
            linux_wm_focus_commands(42, None, None, None, Some(":0"), None),
            vec![("xdotool", vec!["search".into(), "--pid".into(), "42".into(), "windowactivate".into()])]
        );

        let wmctrl_out = "\
0x01000001  0 4200 host Other
0x02000002  0 42   host Modex
";
        assert_eq!(parse_wmctrl_window_id(wmctrl_out, 42), Some("0x02000002".to_string()));
        assert_eq!(parse_wmctrl_window_id(wmctrl_out, 99), None);
    }

    #[test]
    fn caps_recent_chats_and_diffs_tray_dynamic_state() {
        let make_chat = |n: usize, status: &str| TrayRecentChat {
            host_id: format!("h{n}"),
            host_name: format!("Host {n}"),
            thread_id: format!("t{n}"),
            title: format!("Chat {n}"),
            status: status.to_string(),
            ..Default::default()
        };
        let mut state = TrayDynamicState::default();
        let chats = vec![
            make_chat(0, "waiting"),
            make_chat(1, "running"),
            make_chat(2, "idle"),
            make_chat(3, "unread"),
        ];
        let first = state.apply_update(chats.clone(), 0, 1, 1);
        assert!(first.badge_changed);
        assert!(first.tooltip_changed);
        assert!(first.menu_changed);
        assert!(first.has_badge);
        assert_eq!(first.recent_chats.len(), 3);
        assert_eq!(first.recent_chats[2].thread_id, "t2");

        // Identical update triggers no redundant tray icon/tooltip/menu writes.
        let second = state.apply_update(chats.clone(), 0, 1, 1);
        assert!(!second.badge_changed);
        assert!(!second.tooltip_changed);
        assert!(!second.menu_changed);

        // Changing only running_count updates tooltip only (no icon badge or menu churn).
        let third = state.apply_update(chats.clone(), 0, 1, 2);
        assert!(!third.badge_changed);
        assert!(third.tooltip_changed);
        assert!(!third.menu_changed);

        // Clearing waiting/unread clears the badge dot and updates tooltip.
        let fourth = state.apply_update(chats, 0, 0, 0);
        assert!(fourth.badge_changed);
        assert!(fourth.tooltip_changed);
        assert!(!fourth.menu_changed);
        assert!(!fourth.has_badge);
        assert_eq!(fourth.tooltip, "Modex");
    }

    #[test]
    fn defaults_close_to_tray_on_and_guards_quit_and_missing_tray() {
        let behavior = TrayBehavior::default();
        assert!(behavior.close_to_tray.load(Ordering::SeqCst));
        assert!(!behavior.quitting.load(Ordering::SeqCst));

        assert!(should_hide_on_close(true, false, true));
        assert!(!should_hide_on_close(false, false, true));
        assert!(!should_hide_on_close(true, true, true));
        assert!(!should_hide_on_close(true, false, false));
    }

    #[test]
    fn parses_niri_window_id_for_matching_pid() {
        let json = r#"[
            {"id": 280, "pid": 4002181, "app_id": "google-chrome"},
            {"id": 312, "pid": 9999, "app_id": "modex-desktop"},
            {"id": 400, "pid": null, "app_id": "orphan"}
        ]"#;
        assert_eq!(parse_niri_window_id(json, 9999), Some(312));
        assert_eq!(parse_niri_window_id(json, 12345), None);
        assert_eq!(parse_niri_window_id("not-json", 9999), None);
        assert_eq!(parse_niri_window_id(r#"{"id": 312, "pid": 9999}"#, 9999), None);
    }

    #[test]
    fn resolves_restart_executable_preferring_appimage_and_stripping_deleted_suffix() {
        let dir = std::env::temp_dir().join(format!("modex-restart-exe-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let real_bin = dir.join("modex-desktop");
        let appimage_bin = dir.join("Modex.AppImage");
        std::fs::write(&real_bin, b"bin").unwrap();
        std::fs::write(&appimage_bin, b"appimage").unwrap();

        // APPIMAGE wins when valid.
        assert_eq!(
            resolve_restart_executable(
                Some(real_bin.clone()),
                Some(appimage_bin.as_os_str().to_os_string()),
                None
            ),
            Some(appimage_bin)
        );

        // Linux replaced-in-place `(deleted)` suffix strips cleanly back to the new binary.
        let deleted_exe = PathBuf::from(format!("{} (deleted)", real_bin.display()));
        assert_eq!(
            resolve_restart_executable(Some(deleted_exe), None, None),
            Some(real_bin.clone())
        );

        // Missing paths fall back cleanly to argv0 or None.
        let missing = dir.join("missing-bin");
        assert_eq!(
            resolve_restart_executable(
                Some(missing.clone()),
                Some(missing.as_os_str().to_os_string()),
                Some(real_bin.as_os_str().to_os_string())
            ),
            Some(real_bin)
        );
        assert_eq!(resolve_restart_executable(Some(missing), None, None), None);

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn builds_relaunch_command_with_positional_args_and_no_shell_interpolation() {
        let weird = PathBuf::from("/tmp/modex 'quoted' $(touch pwn)/modex-desktop");
        let (program, args, envs) = build_relaunch_command(&weird, 4242);
        assert!(!program.is_empty());
        #[cfg(unix)]
        {
            assert!(envs.is_empty());
            assert_eq!(program, "sh");
            assert_eq!(args[0], "-c");
            assert!(!args[1].to_string_lossy().contains("quoted"));
            assert!(!args[1].to_string_lossy().contains("touch pwn"));
            assert_eq!(args[3], "4242");
            assert_eq!(args[4], weird.as_os_str());
        }
        let (wprog, wargs, wenvs) = build_windows_relaunch_command(&weird, 4242);
        assert_eq!(wprog, "powershell");
        assert!(wargs.iter().all(|a| !a.to_string_lossy().contains("quoted") && !a.to_string_lossy().contains("touch pwn")));
        assert_eq!(wargs.last().unwrap(), "Wait-Process -Id ([int]$env:MODEX_RESTART_PID) -Timeout 5 -ErrorAction SilentlyContinue; Start-Sleep -Milliseconds 150; Start-Process -FilePath $env:MODEX_RESTART_EXE");
        assert_eq!(wenvs[0], (OsString::from("MODEX_RESTART_PID"), OsString::from("4242")));
        assert_eq!(wenvs[1], (OsString::from("MODEX_RESTART_EXE"), weird.as_os_str().to_os_string()));
    }

    #[test]
    fn validates_external_http_urls_strictly() {
        assert!(validate_external_http_url("https://modex.io.vn/docs").is_ok());
        assert!(validate_external_http_url("http://127.0.0.1:3000/test").is_ok());
        assert!(validate_external_http_url("file:///etc/passwd").is_err());
        assert!(validate_external_http_url("javascript:alert(1)").is_err());
        assert!(validate_external_http_url("smb://evil.example/share").is_err());
        assert!(validate_external_http_url("https://example.com/\nfoo").is_err());
    }

    #[cfg(unix)]
    #[test]
    fn detached_relaunch_waits_for_pid_exit_before_exec() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!("modex-relaunch-proc-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let marker = dir.join("relaunched.ok");
        let script = dir.join("marker.sh");
        std::fs::write(
            &script,
            format!("#!/bin/sh\nprintf ok > '{}'\n", marker.display()),
        )
        .unwrap();
        let mut perms = std::fs::metadata(&script).unwrap().permissions();
        perms.set_mode(0o755);
        std::fs::set_permissions(&script, perms).unwrap();

        let mut dummy = Command::new("sleep").arg("0.25").spawn().unwrap();
        spawn_detached_relaunch(&script, dummy.id()).unwrap();

        std::thread::sleep(Duration::from_millis(80));
        assert!(
            !marker.exists(),
            "relaunch helper must wait until old PID exits"
        );

        let _ = dummy.wait();
        let deadline = Instant::now() + Duration::from_secs(3);
        while Instant::now() < deadline && !marker.exists() {
            std::thread::sleep(Duration::from_millis(40));
        }
        assert!(
            marker.exists(),
            "relaunch helper did not execute target after old PID exited"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }
}
