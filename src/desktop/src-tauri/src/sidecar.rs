use serde::Deserialize;
use serde_json::Value;
use std::{
    io,
    path::{Path, PathBuf},
    process::Stdio,
    sync::atomic::{AtomicBool, Ordering},
    time::Duration,
};
use tokio::{
    io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader},
    process::{Child, ChildStdin, ChildStdout, Command},
    sync::Mutex,
    time::timeout,
};

const WAIT: Duration = Duration::from_secs(35);
const MAX_REPLY: u64 = 8 * 1024 * 1024;

#[derive(Deserialize)]
struct Reply {
    ok: bool,
    data: Option<Value>,
    error: Option<String>,
}

struct Session {
    child: Child,
    input: Option<ChildStdin>,
    output: BufReader<ChildStdout>,
    #[cfg(windows)]
    job: std::os::windows::io::OwnedHandle,
}

impl Session {
    fn start(bin_dir: &Path, data_dir: &Path) -> io::Result<Self> {
        let exe = |name: &str| bin_dir.join(format!("{name}{}", std::env::consts::EXE_SUFFIX));
        let mut cmd = Command::new(exe("synccat-agent"));
        cmd.arg("--engine")
            .arg(exe("syncthing"))
            .arg("--data")
            .arg(data_dir)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .kill_on_drop(true);
        #[cfg(windows)]
        cmd.creation_flags(windows_sys::Win32::System::Threading::CREATE_NO_WINDOW);
        #[cfg(unix)]
        cmd.process_group(0);
        let mut child = cmd.spawn()?;
        #[cfg(windows)]
        let job = attach_cleanup_job(&child)?;
        Ok(Self {
            input: child.stdin.take(),
            output: BufReader::new(child.stdout.take().expect("configured stdout pipe")),
            child,
            #[cfg(windows)]
            job,
        })
    }

    async fn exchange(&mut self, request: Value) -> io::Result<Reply> {
        let mut message = serde_json::to_vec(&request)?;
        message.push(b'\n');
        let pipe = self.input.as_mut().ok_or(io::ErrorKind::BrokenPipe)?;
        pipe.write_all(&message).await?;
        pipe.flush().await?;
        let mut line = Vec::new();
        (&mut self.output)
            .take(MAX_REPLY)
            .read_until(b'\n', &mut line)
            .await?;
        if line.last() != Some(&b'\n') {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "响应未完整结束",
            ));
        }
        Ok(serde_json::from_slice(&line)?)
    }

    async fn stop(mut self) {
        // EOF gives Go an opportunity to stop its managed engine normally.
        drop(self.input.take());
        if matches!(
            timeout(Duration::from_secs(8), self.child.wait()).await,
            Ok(Ok(_))
        ) {
            return;
        }
        #[cfg(windows)]
        drop(self.job);
        #[cfg(unix)]
        if let Some(pid) = self.child.id() {
            // A dedicated process group includes both Go and its engine.
            unsafe { libc::kill(-(pid as i32), libc::SIGKILL) };
        }
        let _ = self.child.start_kill();
        let _ = timeout(Duration::from_secs(2), self.child.wait()).await;
    }
}

#[cfg(windows)]
fn attach_cleanup_job(child: &Child) -> io::Result<std::os::windows::io::OwnedHandle> {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::System::JobObjects::*;
    let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
    limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
    unsafe {
        let raw = CreateJobObjectW(std::ptr::null(), std::ptr::null());
        if raw.is_null() {
            return Err(io::Error::last_os_error());
        }
        let job = OwnedHandle::from_raw_handle(raw);
        let child_handle = child.raw_handle().ok_or(io::ErrorKind::BrokenPipe)?;
        if SetInformationJobObject(
            job.as_raw_handle(),
            JobObjectExtendedLimitInformation,
            (&limits as *const JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast(),
            std::mem::size_of_val(&limits) as u32,
        ) == 0
            || AssignProcessToJobObject(job.as_raw_handle(), child_handle) == 0
        {
            return Err(io::Error::last_os_error());
        }
        Ok(job)
    }
}

pub struct Backend {
    bin_dir: PathBuf,
    data_dir: PathBuf,
    session: Mutex<Option<Session>>,
    closing: AtomicBool,
}

impl Backend {
    pub fn new(bin_dir: PathBuf, data_dir: PathBuf) -> Self {
        // The desktop owns the agent even if the first WebView closes before
        // making a request. A failed start can still be retried from the UI.
        let initial = tauri::async_runtime::block_on(async { Session::start(&bin_dir, &data_dir) });
        Self {
            bin_dir,
            data_dir,
            session: Mutex::new(initial.ok()),
            closing: AtomicBool::new(false),
        }
    }

    pub async fn request(&self, request: Value) -> Result<Value, String> {
        let session = timeout(WAIT, self.session.lock())
            .await
            .map_err(|_| "后台正在处理其他请求，请稍后重试".to_owned())?;
        if self.closing.load(Ordering::Acquire) {
            return Err("应用正在退出".into());
        }
        self.exchange(session, request).await
    }

    // Closing a WebView must not start a stopped agent. Queue after the
    // in-flight exchange even if the command itself is near its timeout.
    pub async fn lock_notes(&self) -> Result<(), String> {
        let session = self.session.lock().await;
        if session.is_none() || self.closing.load(Ordering::Acquire) {
            return Ok(());
        }
        self.exchange(
            session,
            serde_json::json!({"action":"private_note","note":{"op":"lock_all"}}),
        )
        .await
        .map(|_| ())
    }

    // Never queue behind a command or restart a stopped agent during an update.
    pub async fn tray_indicator(&self) -> Option<Value> {
        let session = self.session.try_lock().ok()?;
        if self.closing.load(Ordering::Acquire) {
            return None;
        }
        if session.is_none() {
            return Some(Value::from("error"));
        }
        Some(
            self.exchange(session, serde_json::json!({"action":"tray_indicator"}))
                .await
                .unwrap_or_else(|_| Value::from("error")),
        )
    }

    async fn exchange(
        &self,
        mut session: tokio::sync::MutexGuard<'_, Option<Session>>,
        request: Value,
    ) -> Result<Value, String> {
        if session.is_none() {
            *session = Some(
                Session::start(&self.bin_dir, &self.data_dir)
                    .map_err(|err| format!("无法启动本机后台：{err}"))?,
            );
        }
        let connection = session.as_mut().expect("started session");
        let failure = match timeout(WAIT, connection.exchange(request)).await {
            Ok(Ok(reply)) if reply.ok => return Ok(reply.data.unwrap_or(Value::Null)),
            Ok(Ok(reply)) => return Err(reply.error.unwrap_or_else(|| "后台操作失败".into())),
            Ok(Err(err)) => format!("后台通信中断：{err}"),
            Err(_) => "后台响应超时".to_owned(),
        };
        // A partial or late reply cannot be assigned to any later operation.
        if let Some(broken) = session.take() {
            broken.stop().await;
        }
        Err(format!("{failure}。请刷新状态后重试。"))
    }

    pub async fn shutdown(&self) {
        self.closing.store(true, Ordering::Release);
        if let Some(session) = self.session.lock().await.take() {
            session.stop().await;
        }
    }

    pub async fn prepare_update(&self) -> Result<bool, String> {
        let mut session = timeout(WAIT, self.session.lock())
            .await
            .map_err(|_| "后台仍在处理其他操作".to_owned())?;
        if self.closing.load(Ordering::Acquire) {
            return Err("应用正在退出".into());
        }
        if let Some(connection) = session.as_mut() {
            // The agent bounds its own observation. Keep the live pipe if it
            // cannot prove idleness so a missing reply never stops a transfer.
            let observation = connection
                .exchange(serde_json::json!({"action":"prepare_update"}))
                .await;
            match observation {
                Ok(reply) if reply.ok && reply.data == Some(Value::Bool(false)) => {
                    return Ok(false)
                }
                Ok(reply) if reply.ok && reply.data == Some(Value::Bool(true)) => {}
                Ok(reply) if !reply.ok => {
                    return Err(reply.error.unwrap_or_else(|| "无法确认同步状态".into()))
                }
                _ => return Err("无法确认同步状态，暂缓安装".into()),
            }
        }
        self.closing.store(true, Ordering::Release);
        if let Some(connection) = session.take() {
            connection.stop().await;
        }
        Ok(true)
    }

    pub fn resume_after_update_error(&self) {
        self.closing.store(false, Ordering::Release);
    }
}
