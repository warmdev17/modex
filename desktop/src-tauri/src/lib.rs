use serde::{Deserialize, Serialize};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Arc, Mutex};
use std::time::Duration;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{Emitter, Manager, RunEvent, State, WindowEvent};
use tauri_plugin_deep_link::DeepLinkExt;
use tauri_plugin_opener::OpenerExt;

const MAX_DEEP_LINK_QUEUE: usize = 16;
const MAX_DEEP_LINK_LEN: usize = 4096;
const DEEP_LINK_EVENT: &str = "modex://deep-link";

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

#[derive(Default)]
pub struct TrayBehavior {
    close_to_tray: AtomicBool,
    quitting: AtomicBool,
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

fn show_and_focus_main(app: &tauri::AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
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

fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let show_item = MenuItem::with_id(app, "show", "Show Modex", true, None::<&str>)?;
    let hide_item = MenuItem::with_id(app, "hide", "Hide to Tray", true, None::<&str>)?;
    let sep = PredefinedMenuItem::separator(app)?;
    let quit_item = MenuItem::with_id(app, "quit", "Quit Modex", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&show_item, &hide_item, &sep, &quit_item])?;

    let mut builder = TrayIconBuilder::with_id("modex-tray")
        .tooltip("Modex")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app_handle, event| match event.id.as_ref() {
            "show" => show_and_focus_main(app_handle),
            "hide" => {
                if let Some(win) = app_handle.get_webview_window("main") {
                    let _ = win.hide();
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
                    if visible {
                        let _ = win.set_focus();
                    } else {
                        show_and_focus_main(app_handle);
                    }
                }
            }
        });

    if let Some(icon) = app.default_window_icon() {
        builder = builder.icon(icon.clone());
    }
    let _tray = builder.build(app)?;
    Ok(())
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
fn focus_main_window(app: tauri::AppHandle) -> Result<(), String> {
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "main window unavailable".to_string())?;
    let _ = win.unminimize();
    let _ = win.show();
    win.set_focus()
        .map_err(|e| format!("failed focusing main window: {e}"))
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
        .on_window_event(|window, event| {
            if window.label() != "main" {
                return;
            }
            if let WindowEvent::CloseRequested { api, .. } = event {
                let tray = window.app_handle().state::<TrayBehavior>();
                if tray.close_to_tray.load(Ordering::SeqCst)
                    && !tray.quitting.load(Ordering::SeqCst)
                {
                    api.prevent_close();
                    let _ = window.hide();
                }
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
            focus_main_window,
            set_close_to_tray,
            take_pending_deep_links,
            open_downloaded_installer
        ])
        .build(tauri::generate_context!())
        .expect("error building Modex Desktop application");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            app_handle.state::<BridgeManager>().stop();
        }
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
}
