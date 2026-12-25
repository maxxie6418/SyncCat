use crate::{sidecar::Backend, CommandResult};
use serde_json::{json, Value};
use std::sync::atomic::{AtomicU64, Ordering};
use tauri::{AppHandle, Manager};
use tokio::sync::Mutex;

const CLOSED: &str = "笔记窗口已关闭，请重新打开。";

// No plaintext, token or key is retained in the lifecycle state. Each page
// owns one generation even when Tauri reuses the same "main" window label.
#[derive(Default)]
pub struct Notes {
    next: AtomicU64,
    active: AtomicU64,
    owner: Mutex<Option<u64>>,
}

impl Notes {
    fn open(&self) -> u64 {
        let id = self.next.fetch_add(1, Ordering::Relaxed) + 1;
        self.active.store(id, Ordering::Release);
        id
    }

    fn close(&self, id: u64) -> bool {
        id != 0
            && self
                .active
                .compare_exchange(id, 0, Ordering::AcqRel, Ordering::Acquire)
                .is_ok()
    }

    fn check(&self, id: u64) -> Result<(), String> {
        if id == 0 || self.active.load(Ordering::Acquire) != id {
            return Err(CLOSED.into());
        }
        Ok(())
    }

    // Serialize note IPC, including close. A fast reopen first clears the old
    // owner. A delayed cleanup task never locks an already reopened notebook.
    async fn clear_stale(
        &self,
        owner: &mut Option<u64>,
        lock: impl std::future::Future<Output = Result<(), String>>,
    ) -> Result<(), String> {
        if owner.is_some_and(|id| self.check(id).is_err()) {
            lock.await?;
            *owner = None;
        }
        Ok(())
    }

    pub async fn request(&self, backend: &Backend, note: Value) -> CommandResult {
        let id = self.active.load(Ordering::Acquire);
        self.check(id)?;
        let mut owner = self.owner.lock().await;
        self.clear_stale(&mut owner, backend.lock_notes()).await?;
        self.check(id)?;
        *owner = Some(id);
        let reply = backend
            .request(json!({"action":"private_note","note":note}))
            .await;
        self.check(id)?;
        reply
    }

    async fn flush(&self, backend: &Backend) {
        let mut owner = self.owner.lock().await;
        if self
            .clear_stale(&mut owner, backend.lock_notes())
            .await
            .is_err()
        {
            eprintln!("无法确认笔记已锁定，将在下次访问前重试。");
        }
    }

    pub async fn exit(&self, backend: &Backend) {
        self.active.store(0, Ordering::Release);
        self.flush(backend).await;
    }
}

fn schedule_flush(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        app.state::<Notes>().flush(&app.state::<Backend>()).await;
    });
}

pub fn loaded(app: &AppHandle, page: &AtomicU64) {
    let id = app.state::<Notes>().open();
    if page.swap(id, Ordering::AcqRel) != 0 {
        schedule_flush(app);
    }
}

pub fn destroyed(app: &AppHandle, page: &AtomicU64) {
    if app.state::<Notes>().close(page.load(Ordering::Acquire)) {
        schedule_flush(app);
    }
}

// WebView2 may lose its renderer while the native window is still alive.
// Ignore unrelated GPU/utility failures and temporary hangs.
#[cfg(windows)]
pub fn watch_renderer(
    window: &tauri::WebviewWindow,
    page: std::sync::Arc<AtomicU64>,
) -> tauri::Result<()> {
    use webview2_com::{Microsoft::Web::WebView2::Win32::*, ProcessFailedEventHandler};
    let app = window.app_handle().clone();
    window.with_webview(move |view| unsafe {
        let handler = ProcessFailedEventHandler::create(Box::new(move |_, args| {
            let mut kind = COREWEBVIEW2_PROCESS_FAILED_KIND::default();
            if let Some(args) = args {
                args.ProcessFailedKind(&mut kind)?;
            }
            if matches!(
                kind,
                COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED
                    | COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED
            ) {
                destroyed(&app, &page);
            }
            Ok(())
        }));
        // WebView2 releases its handlers with the controller.
        let mut token = 0;
        if view
            .controller()
            .CoreWebView2()
            .and_then(|web| web.add_ProcessFailed(&handler, &mut token))
            .is_err()
        {
            eprintln!("无法监听笔记窗口的渲染进程。");
        }
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_active_page_can_revoke_sessions() {
        let notes = Notes::default();
        assert!(notes.check(0).is_err());
        let first = notes.open();
        assert!(notes.check(first).is_ok());
        assert!(notes.close(first));
        assert!(!notes.close(first)); // renderer exit and Destroyed can both arrive
        let second = notes.open();
        assert!(!notes.close(first));
        assert!(notes.check(first).is_err());
        assert!(notes.check(second).is_ok());
        let reloaded = notes.open();
        assert!(notes.check(second).is_err());
        assert!(notes.check(reloaded).is_ok());
    }

    #[test]
    fn reopen_requires_successful_cleanup_once() {
        tauri::async_runtime::block_on(async {
            let notes = Notes::default();
            let first = notes.open();
            let mut owner = notes.owner.lock().await;
            *owner = Some(first);
            assert!(notes.close(first));
            let second = notes.open();
            let mut calls = 0;
            let failure = notes
                .clear_stale(&mut owner, async {
                    calls += 1;
                    Err("offline".into())
                })
                .await;
            assert!(failure.is_err());
            assert_eq!(*owner, Some(first));
            notes
                .clear_stale(&mut owner, async {
                    calls += 1;
                    Ok(())
                })
                .await
                .unwrap();
            assert_eq!(*owner, None);
            *owner = Some(second);
            // The scheduled cleanup from the first window finally runs.
            notes
                .clear_stale(&mut owner, async {
                    calls += 1;
                    Ok(())
                })
                .await
                .unwrap();
            assert_eq!(*owner, Some(second));
            assert_eq!(calls, 2);
        });
    }

    #[test]
    fn closing_without_agent_does_not_launch_one() {
        let temp = tempfile::tempdir().unwrap();
        let backend = Backend::new(temp.path().to_owned(), temp.path().to_owned());
        let notes = Notes::default();
        tauri::async_runtime::block_on(async {
            let first = notes.open();
            *notes.owner.lock().await = Some(first);
            notes.exit(&backend).await;
            assert_eq!(*notes.owner.lock().await, None);
            assert!(notes.check(first).is_err());
            assert!(notes
                .request(&backend, json!({"op":"unlock"}))
                .await
                .is_err());
        });
    }
}
