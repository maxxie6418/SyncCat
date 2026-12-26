use serde::{Deserialize, Serialize};
use std::{
    ffi::OsStr,
    fs,
    path::{Path, PathBuf},
    process::Stdio,
    sync::Mutex,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};
use tauri::{AppHandle, Manager, State, WebviewWindow};
use tempfile::TempDir;
use tokio::{
    io::{AsyncBufReadExt, BufReader},
    process::Command,
    time::{sleep, timeout},
};

use crate::{sidecar::Backend, update_credentials as credentials};

const CHECK_TTL: Duration = Duration::from_secs(60);
const BUSY: &str = "已有更新操作正在进行，请稍后重试";

fn unix_now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs() as i64
}

#[derive(Clone, Copy, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
enum Phase {
    Idle,
    Checking,
    Current,
    Downloading,
    Waiting,
    Installing,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct UpdateStatus {
    supported: bool,
    offline_import: bool,
    kind: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    retry_at: Option<i64>,
    phase: Phase,
    version: String,
    downloaded: u64,
    total: u64,
    error: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Reply {
    #[serde(rename = "retryAt")]
    retry_at: Option<i64>,
    version: String,
    downloaded: u64,
    total: u64,
    ready: bool,
    error: String,
}

struct UpdateState {
    status: UpdateStatus,
    stage: Option<TempDir>,
    checked: Option<Instant>,
}

impl UpdateState {
    fn available(&self) -> bool {
        self.status.supported && matches!(self.status.phase, Phase::Idle | Phase::Current)
    }

    // The desktop helper is a fresh process for every invocation. Keep the
    // negative result and any server-imposed retry deadline in the app.
    fn begin_check(&mut self, refresh: bool) -> bool {
        if !self.available()
            || self.status.retry_at.is_some_and(|until| until > unix_now())
            || (!refresh
                && self.status.phase == Phase::Current
                && self.checked.is_some_and(|at| at.elapsed() < CHECK_TTL))
        {
            return false;
        }
        self.reset_check();
        self.status.phase = Phase::Checking;
        true
    }

    fn reset_check(&mut self) {
        self.checked = None;
        self.status.retry_at = None;
        self.status.phase = Phase::Idle;
        self.status.error.clear();
        self.status.version.clear();
        self.status.downloaded = 0;
        self.status.total = 0;
    }

    fn begin_import(&mut self) -> Result<UpdateStatus, String> {
        if !self.status.offline_import {
            return Err("当前安装暂不支持离线导入".into());
        }
        if !self.available() {
            return Err(BUSY.into());
        }
        // Block new edits and online tasks while the native picker is open.
        // An online cooldown never blocks an offline import.
        let previous = self.status.clone();
        self.status.phase = Phase::Checking;
        self.status.error.clear();
        self.status.retry_at = None;
        Ok(previous)
    }

    fn ready(&mut self, version: String, stage: TempDir) {
        self.stage = Some(stage);
        self.status.version = version;
        self.status.phase = Phase::Waiting;
        self.status.error.clear();
        self.status.retry_at = None;
    }
}

pub struct Updater {
    helper: PathBuf,
    root: PathBuf,
    kind: &'static str,
    state: Mutex<UpdateState>,
    operation: tokio::sync::Mutex<()>,
}

impl Updater {
    pub fn new(bin_dir: &Path, data_dir: &Path) -> Self {
        let helper = bin_dir.join(format!("synccat-updater{}", std::env::consts::EXE_SUFFIX));
        let root = data_dir.join("updates");
        let supported =
            cfg!(all(target_os = "windows", target_arch = "x86_64")) && helper.is_file();
        let kind = if bin_dir.join(".synccat-installed").is_file() {
            "installer"
        } else {
            "portable"
        };
        let previous = root.join("result.json");
        let error = fs::read(&previous)
            .ok()
            .and_then(|raw| serde_json::from_slice::<Reply>(&raw).ok())
            .map_or_else(String::new, |reply| reply.error);
        let _ = fs::remove_file(previous);
        Self {
            root,
            kind,
            state: Mutex::new(UpdateState {
                status: UpdateStatus {
                    supported,
                    offline_import: supported,
                    kind,
                    retry_at: None,
                    phase: Phase::Idle,
                    version: String::new(),
                    downloaded: 0,
                    total: 0,
                    error,
                },
                stage: None,
                checked: None,
            }),
            helper,
            operation: tokio::sync::Mutex::new(()),
        }
    }

    fn state(&self) -> std::sync::MutexGuard<'_, UpdateState> {
        self.state.lock().unwrap_or_else(|error| error.into_inner())
    }

    fn fail(&self, phase: Phase, error: impl Into<String>) {
        let mut state = self.state();
        state.status.phase = phase;
        state.status.error = error.into();
    }

    fn command(&self, exe: &Path, action: &str) -> Command {
        let mut command = Command::new(exe);
        command
            .arg(action)
            .arg("--kind")
            .arg(self.kind)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .kill_on_drop(true);
        #[cfg(windows)]
        command.creation_flags(windows_sys::Win32::System::Threading::CREATE_NO_WINDOW);
        command
    }

    fn release_command(&self, action: &str, token: Option<&OsStr>) -> Command {
        let mut command = self.command(&self.helper, action);
        if let Some(token) = token {
            command.env(credentials::UPDATE_TOKEN, token);
        }
        command
    }

    async fn check(&self, action: &str, token: Option<&OsStr>) -> Result<Reply, String> {
        let result = timeout(
            Duration::from_secs(35),
            self.release_command(action, token).output(),
        )
        .await
        .map_err(|_| "检查更新超时".to_owned())?
        .map_err(|_| "无法启动更新程序".to_owned())?;
        let reply = serde_json::from_slice::<Reply>(&result.stdout)
            .map_err(|_| "无法读取更新检查结果".to_owned())?;
        if result.status.success() && reply.error.is_empty() {
            Ok(reply)
        } else {
            if action == "check" {
                self.state().status.retry_at = reply.retry_at;
            }
            Err(if reply.error.is_empty() {
                "检查更新失败".into()
            } else {
                reply.error
            })
        }
    }

    fn new_stage(&self) -> Result<TempDir, String> {
        fs::create_dir_all(&self.root).map_err(|_| "无法创建更新目录")?;
        tempfile::Builder::new()
            .prefix("download-")
            .tempdir_in(&self.root)
            .map_err(|_| "无法创建独立的更新暂存目录".to_owned())
    }

    async fn download(&self, version: &str, token: Option<&OsStr>) -> Result<TempDir, String> {
        let stage = self.new_stage()?;
        let mut child = self
            .release_command("download", token)
            .arg("--version")
            .arg(version)
            .arg("--stage")
            .arg(stage.path())
            .spawn()
            .map_err(|_| "无法启动更新下载".to_owned())?;
        let stdout = child.stdout.take().ok_or("无法读取更新下载进度")?;
        let mut lines = BufReader::new(stdout).lines();
        let mut error = String::new();
        while let Some(line) = lines.next_line().await.map_err(|e| e.to_string())? {
            let report =
                serde_json::from_str::<Reply>(&line).map_err(|_| "更新下载进度异常".to_owned())?;
            if !report.error.is_empty() {
                self.state().status.retry_at = report.retry_at;
                error = report.error;
            } else {
                let mut state = self.state();
                state.status.downloaded = report.downloaded.min(report.total);
                state.status.total = report.total;
            }
        }
        if !child.wait().await.map_err(|e| e.to_string())?.success() || !error.is_empty() {
            return Err(if error.is_empty() {
                "下载更新失败".into()
            } else {
                error
            });
        }
        Ok(stage)
    }

    async fn import(&self, manifest: &Path, package: &Path) -> Result<(String, TempDir), String> {
        let stage = self.new_stage()?;
        let result = timeout(
            Duration::from_secs(120),
            self.command(&self.helper, "import")
                .env_remove(credentials::UPDATE_TOKEN)
                .arg("--stage")
                .arg(stage.path())
                .arg("--manifest")
                .arg(manifest)
                .arg("--package")
                .arg(package)
                .output(),
        )
        .await
        .map_err(|_| "校验离线更新包超时")?
        .map_err(|_| "无法启动离线更新校验")?;
        let reply = serde_json::from_slice::<Reply>(&result.stdout)
            .map_err(|_| "无法读取离线更新校验结果")?;
        if !reply.error.is_empty() {
            return Err(reply.error);
        }
        if !result.status.success() || reply.version.is_empty() {
            return Err("离线更新包校验失败".into());
        }
        Ok((reply.version, stage))
    }

    // Paths come from native dialogs only and never cross the WebView bridge.
    async fn pick_offline(&self, window: &WebviewWindow) -> Option<(PathBuf, PathBuf)> {
        let manifest = rfd::AsyncFileDialog::new()
            .set_parent(window)
            .set_title("选择同一正式版的签名清单 synccat-update.json")
            .add_filter("SyncCat 签名清单", &["json"])
            .pick_file()
            .await?;
        if !window.is_visible().unwrap_or(false) {
            return None;
        }
        let (title, extension) = if self.kind == "installer" {
            ("选择 Windows 安装版更新包", "exe")
        } else {
            ("选择 Windows 免安装版完整压缩包", "zip")
        };
        let package = rfd::AsyncFileDialog::new()
            .set_parent(window)
            .set_title(title)
            .set_directory(manifest.path().parent()?)
            .add_filter(title, &[extension])
            .pick_file()
            .await?;
        window
            .is_visible()
            .unwrap_or(false)
            .then(|| (manifest.path().to_owned(), package.path().to_owned()))
    }

    async fn handoff(&self, stage: &Path, version: &str) -> Result<(), String> {
        // This copy runs outside the application directory while all installed
        // binaries are replaced.
        let runner = self.root.join("update-runner.exe");
        fs::copy(&self.helper, &runner).map_err(|_| "无法暂存独立更新程序".to_owned())?;
        let exe = std::env::current_exe().map_err(|e| e.to_string())?;
        let mut child = self
            .command(&runner, "apply")
            .arg("--version")
            .arg(version)
            .arg("--stage")
            .arg(stage)
            .arg("--app")
            .arg(exe)
            .arg("--pid")
            .arg(std::process::id().to_string())
            .kill_on_drop(false)
            .spawn()
            .map_err(|_| "无法启动安装进程".to_owned())?;
        let stdout = child.stdout.take().ok_or("无法读取安装程序响应")?;
        let mut lines = BufReader::new(stdout).lines();
        let handshake = timeout(Duration::from_secs(30), lines.next_line()).await;
        if let Ok(Ok(Some(line))) = handshake {
            if let Ok(reply) = serde_json::from_str::<Reply>(&line) {
                if reply.ready {
                    return Ok(());
                }
                if !reply.error.is_empty() {
                    return Err(reply.error);
                }
            }
        }
        let _ = child.start_kill();
        Err("安装程序未就绪，当前版本可以继续使用".into())
    }
}

fn install_when_idle(app: AppHandle) {
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        let backend = app.state::<Backend>();
        loop {
            match backend.prepare_update().await {
                Ok(true) => break,
                Ok(false) => {}
                Err(error) => {
                    updater.state().status.error = error;
                }
            }
            sleep(Duration::from_secs(3)).await;
        }
        let (path, version) = {
            let mut current = updater.state();
            current.status.phase = Phase::Installing;
            current.status.error.clear();
            (
                current.stage.as_ref().map(|dir| dir.path().to_owned()),
                current.status.version.clone(),
            )
        };
        let Some(path) = path else {
            backend.resume_after_update_error();
            updater.fail(Phase::Idle, "下载的更新包已失效，请重新下载");
            return;
        };
        if let Err(error) = updater.handoff(&path, &version).await {
            backend.resume_after_update_error();
            let stage = updater.state().stage.take();
            drop(stage);
            updater.fail(Phase::Idle, error);
            return;
        }
        if let Some(stage) = updater.state().stage.take() {
            let _ = stage.keep();
        }
        app.exit(0);
    });
}

#[tauri::command]
pub fn update_status(updater: State<'_, Updater>) -> UpdateStatus {
    updater.state().status.clone()
}

#[tauri::command]
pub fn update_credential_status() -> Result<credentials::Source, String> {
    credentials::source()
}

#[tauri::command]
pub async fn update_credential_save(
    updater: State<'_, Updater>,
    token: String,
) -> Result<credentials::Source, String> {
    if !updater.state().status.supported {
        return Err("当前环境未接入桌面更新".into());
    }
    let token = credentials::validate(&token)?;
    let _edit = updater.operation.try_lock().map_err(|_| BUSY)?;
    if !updater.state().available() {
        return Err(BUSY.into());
    }
    updater
        .check("check-credential", Some(OsStr::new(token)))
        .await?;
    credentials::persist(token)?;
    updater.state().reset_check();
    Ok(credentials::Source::Saved)
}

#[tauri::command]
pub async fn update_credential_clear(
    updater: State<'_, Updater>,
) -> Result<credentials::Source, String> {
    let _edit = updater.operation.try_lock().map_err(|_| BUSY)?;
    if !updater.state().available() {
        return Err(BUSY.into());
    }
    credentials::clear()?;
    updater.state().reset_check();
    credentials::source()
}

#[tauri::command]
pub fn update_start(app: AppHandle, refresh: Option<bool>) -> UpdateStatus {
    let updater = app.state::<Updater>();
    let status = {
        let Ok(_operation) = updater.operation.try_lock() else {
            return updater.state().status.clone();
        };
        let mut state = updater.state();
        if !state.begin_check(refresh.unwrap_or_default()) {
            return state.status.clone();
        }
        state.status.clone()
    };
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        let token = match credentials::token() {
            Ok(token) => token,
            Err(error) => {
                updater.fail(Phase::Idle, error);
                return;
            }
        };
        let version = match updater.check("check", token.as_deref()).await {
            Ok(reply) if reply.version.is_empty() => {
                let mut state = updater.state();
                state.checked = Some(Instant::now());
                state.status.phase = Phase::Current;
                return;
            }
            Ok(reply) => reply.version,
            Err(error) => {
                updater.fail(Phase::Idle, error);
                return;
            }
        };
        {
            let mut state = updater.state();
            state.status.version.clone_from(&version);
            state.status.phase = Phase::Downloading;
        }
        match updater.download(&version, token.as_deref()).await {
            Ok(stage) => {
                updater.state().ready(version, stage);
                install_when_idle(app);
            }
            Err(error) => updater.fail(Phase::Idle, error),
        }
    });
    status
}

#[tauri::command]
pub async fn update_import(app: AppHandle, window: WebviewWindow) -> Result<UpdateStatus, String> {
    if window.label() != "main" || !window.is_visible().unwrap_or(false) {
        return Err("请从桌面主窗口导入离线更新包".into());
    }
    let updater = app.state::<Updater>();
    let operation = updater.operation.try_lock().map_err(|_| BUSY)?;
    let previous = updater.state().begin_import()?;
    let Some((manifest, package)) = updater.pick_offline(&window).await else {
        updater.state().status = previous.clone();
        return Ok(previous);
    };
    let (version, stage) = match updater.import(&manifest, &package).await {
        Ok(verified) => verified,
        Err(error) => {
            updater.state().status = previous;
            return Err(error);
        }
    };
    let status = {
        let mut state = updater.state();
        state.ready(version, stage);
        state.status.clone()
    };
    drop(operation);
    install_when_idle(app);
    Ok(status)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn fixture(path: &Path) -> Updater {
        let updater = Updater::new(path, path);
        {
            let mut state = updater.state();
            state.status.supported = true;
            state.status.offline_import = true;
        }
        updater
    }

    #[test]
    fn repeated_checks_share_the_running_task_and_recent_result() {
        let dir = tempfile::tempdir().unwrap();
        let updater = fixture(dir.path());
        let mut state = updater.state();
        assert!(state.begin_check(false));
        assert!(!state.begin_check(true));
        assert!(state.begin_import().is_err());
        state.status.phase = Phase::Current;
        state.checked = Some(Instant::now());
        assert!(!state.begin_check(false));
        assert!(state.begin_check(true));
        state.status.phase = Phase::Current;
        state.checked = Instant::now().checked_sub(CHECK_TTL);
        assert!(state.begin_check(false));
        state.status.phase = Phase::Idle;
        state.status.error = "检查失败".into();
        assert!(state.begin_check(false));
    }

    #[test]
    fn cooldown_stops_network_retries_but_allows_offline_and_new_credentials() {
        let dir = tempfile::tempdir().unwrap();
        let updater = fixture(dir.path());
        let mut state = updater.state();
        let deadline = unix_now() + 3600;
        let reply: Reply = serde_json::from_value(serde_json::json!({
            "retryAt": deadline, "error": "稍后重试"
        }))
        .unwrap();
        state.status.retry_at = reply.retry_at;
        state.status.error = reply.error;
        assert_eq!(
            serde_json::to_value(&state.status).unwrap()["retryAt"],
            deadline
        );
        assert!(!state.begin_check(false));
        assert!(!state.begin_check(true));
        let previous = state.begin_import().unwrap();
        assert!(state.begin_import().is_err());
        assert!(!state.begin_check(false));
        state.status = previous;
        assert_eq!(state.status.error, "稍后重试");
        assert!(!state.begin_check(true));
        state.reset_check();
        assert!(state.begin_check(false));
        state.status.phase = Phase::Idle;
        state.status.retry_at = Some(unix_now() - 1);
        assert!(state.begin_check(false));
        assert!(state.status.retry_at.is_none());
    }

    #[test]
    fn offline_update_uses_the_installed_kind_and_an_isolated_stage() {
        let dir = tempfile::tempdir().unwrap();
        assert_eq!(fixture(dir.path()).state().status.kind, "portable");
        fs::write(dir.path().join(".synccat-installed"), b"").unwrap();
        let updater = fixture(dir.path());
        let stage = updater.new_stage().unwrap();
        let path = stage.path().to_owned();
        assert_eq!(path.parent(), Some(updater.root.as_path()));
        {
            let mut state = updater.state();
            assert_eq!(state.status.kind, "installer");
            state.begin_import().unwrap();
            state.ready("v1.2.3".into(), stage);
            assert!(state.status.phase == Phase::Waiting);
            assert_eq!(state.status.version, "v1.2.3");
            assert!(!state.begin_check(true));
            assert!(state.begin_import().is_err());
        }
        assert!(path.is_dir());
        drop(updater);
        assert!(!path.exists());
    }

    #[cfg(unix)]
    #[test]
    fn failed_import_discards_partial_files_and_never_reports_ready() {
        use std::os::unix::fs::PermissionsExt;
        let dir = tempfile::tempdir().unwrap();
        let updater = fixture(dir.path());
        fs::write(
            &updater.helper,
            r#"#!/bin/sh
set -eu
test "$1" = import
test "$2" = --kind
test "$3" = portable
test "$4" = --stage
test "$6" = --manifest
test "$8" = --package
test -z "${SYNCCAT_UPDATE_GITHUB_TOKEN-}"
echo partial > "$5/partial"
echo '{"error":"更新清单验签失败"}'
exit 1
"#,
        )
        .unwrap();
        fs::set_permissions(&updater.helper, fs::Permissions::from_mode(0o700)).unwrap();
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap();
        let result = runtime.block_on(updater.import(
            &dir.path().join("synccat-update.json"),
            &dir.path().join("路径 含空格.zip"),
        ));
        assert_eq!(result.unwrap_err(), "更新清单验签失败");
        assert!(updater.state().stage.is_none());
        assert_eq!(fs::read_dir(&updater.root).unwrap().count(), 0);
    }
}
