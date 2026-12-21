use serde::{Deserialize, Serialize};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::{mpsc, Arc, Mutex};
use std::time::Duration;
use tauri::{Manager, RunEvent, State};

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

pub fn candidate_modex_paths(
    env_bin: Option<&str>,
    current_exe: Option<&Path>,
    home_dir: Option<&Path>,
) -> Vec<PathBuf> {
    let mut candidates = Vec::new();
    if let Some(explicit) = env_bin.map(str::trim).filter(|s| !s.is_empty()) {
        candidates.push(PathBuf::from(explicit));
    }
    let bin_name = if cfg!(windows) { "modex.exe" } else { "modex" };
    let sidecar_name = if cfg!(windows) {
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
    candidates.push(PathBuf::from(bin_name));
    candidates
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

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .manage(BridgeManager::default())
        .invoke_handler(tauri::generate_handler![
            get_bridge_config,
            restart_bridge,
            focus_main_window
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
            list[4],
            PathBuf::from(if cfg!(windows) { "modex.exe" } else { "modex" })
        );
    }

    #[test]
    fn truncates_utf8_stderr_tail_without_panicking() {
        let mut buf = "ệ".repeat(800); // 2400 bytes, every char is 3 bytes
        append_stderr_tail(&mut buf, "final line");
        assert!(buf.ends_with("final line"));
        assert!(buf.len() <= 1100);
    }
}
