use std::sync::{
    atomic::{AtomicBool, Ordering},
    Mutex,
};

use serde::Deserialize;
use serde_json::json;
use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Emitter, Manager, PhysicalPosition, PhysicalSize, Position, Rect, State, WebviewUrl,
    WebviewWindow, WebviewWindowBuilder, WindowEvent,
};

use crate::{reopen_window, sidecar::Backend, CommandResult};

const LABEL: &str = "tray";
const WIDTH: f64 = 310.0;
const HEIGHT: f64 = 455.0;

#[derive(Default)]
pub struct Tray {
    opening: Mutex<()>,
    destination: Mutex<Option<String>>,
}

pub fn install(app: &AppHandle) -> Result<(), Box<dyn std::error::Error>> {
    let show = MenuItem::with_id(app, "open", "打开主窗口", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, "exit", "退出 SyncCat", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&show, &quit])?;
    TrayIconBuilder::with_id("synccat")
        .icon(app.default_window_icon().ok_or("缺少应用图标")?.clone())
        .tooltip(&app.package_info().name)
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id.as_ref() {
            "open" => reopen_window(app),
            "exit" => {
                let app = app.clone();
                tauri::async_runtime::spawn(async move {
                    let result = rfd::AsyncMessageDialog::new()
                        .set_title("退出 SyncCat")
                        .set_description(
                            "退出后，本机后台同步会停止。重新打开 SyncCat 后继续同步。",
                        )
                        .set_buttons(rfd::MessageButtons::YesNo)
                        .show()
                        .await;
                    if result == rfd::MessageDialogResult::Yes {
                        app.exit(0);
                    }
                });
            }
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                position,
                rect,
                ..
            } = event
            {
                let app = tray.app_handle().clone();
                // WebView2 creation must be outside the native tray callback.
                tauri::async_runtime::spawn_blocking(move || {
                    let tray = app.state::<Tray>();
                    let _opening = tray.opening.lock().unwrap_or_else(|err| err.into_inner());
                    if let Err(error) = toggle(&app, position, rect) {
                        eprintln!("无法打开托盘菜单：{error}");
                        reopen_window(&app);
                    }
                });
            }
        })
        .build(app)?;
    Ok(())
}

fn toggle(app: &AppHandle, click: PhysicalPosition<f64>, rect: Rect) -> tauri::Result<()> {
    if let Some(window) = app.get_webview_window(LABEL) {
        return window.destroy();
    }
    let monitor = match app.monitor_from_point(click.x, click.y)? {
        Some(monitor) => Some(monitor),
        None => app.primary_monitor()?,
    };
    let window = WebviewWindowBuilder::new(app, LABEL, WebviewUrl::App("tray.html".into()))
        .title("SyncCat 托盘菜单")
        .inner_size(WIDTH, HEIGHT)
        .visible(false)
        .focused(false)
        .decorations(false)
        .resizable(false)
        .always_on_top(true)
        .skip_taskbar(true)
        .build()?;
    let result = (|| {
        if let Some(monitor) = monitor {
            let scale = monitor.scale_factor();
            let work = monitor.work_area();
            let origin = rect.position.to_physical::<f64>(scale);
            let icon = rect.size.to_physical::<f64>(scale);
            let size = PhysicalSize::new(
                ((WIDTH * scale).round() as u32).min(work.size.width),
                ((HEIGHT * scale).round() as u32).min(work.size.height),
            );
            let (left, top) = (f64::from(work.position.x), f64::from(work.position.y));
            let right = left + f64::from(work.size.width);
            let bottom = top + f64::from(work.size.height);
            let gap = 6.0 * scale;
            let width = f64::from(size.width);
            let height = f64::from(size.height);
            let (mut x, mut y) = (origin.x + icon.width - width, origin.y - gap - height);
            if origin.y + icon.height <= top + gap {
                y = top + gap;
            } else if origin.x + icon.width <= left + gap {
                x = left + gap;
            } else if origin.x >= right - gap {
                x = right - gap - width;
            }
            let position = PhysicalPosition::new(
                x.clamp(left, right - width).round() as i32,
                y.clamp(top, bottom - height).round() as i32,
            );
            window.set_position(Position::Physical(position))?;
            window.set_size(size)?;
        }
        let popup = window.clone();
        let took_focus = AtomicBool::new(false);
        window.on_window_event(move |event| match event {
            WindowEvent::Focused(true) => took_focus.store(true, Ordering::Relaxed),
            WindowEvent::Focused(false) if took_focus.swap(false, Ordering::Relaxed) => {
                let _ = popup.destroy();
            }
            _ => {}
        });
        window.show()?;
        window.set_focus()
    })();
    if result.is_err() {
        let _ = window.destroy();
    }
    result
}

#[tauri::command]
pub async fn tray_state(window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    check_window(&window)?;
    backend.request(json!({"action":"tray_state"})).await
}

#[derive(Deserialize)]
#[serde(tag = "action", rename_all = "snake_case")]
pub enum TrayAction {
    Dismiss,
    Open { space: Option<String> },
    Pause { paused: bool },
    Quit,
}

#[tauri::command]
pub async fn tray_action(
    window: WebviewWindow,
    app: AppHandle,
    action: TrayAction,
) -> CommandResult {
    check_window(&window)?;
    match action {
        TrayAction::Dismiss => window.destroy().map_err(|error| error.to_string())?,
        TrayAction::Open { space } => {
            if let Some(space) = space {
                let state = app.state::<Tray>();
                *state
                    .destination
                    .lock()
                    .unwrap_or_else(|err| err.into_inner()) = Some(space);
                let _ = app.emit_to("main", "tray-open-space", ());
            }
            let _ = window.destroy();
            reopen_window(&app);
        }
        TrayAction::Pause { paused } => {
            return app
                .state::<Backend>()
                .request(json!({"action":"set_transfer_paused","paused":paused}))
                .await;
        }
        TrayAction::Quit => app.exit(0),
    }
    Ok(serde_json::Value::Null)
}

#[tauri::command]
pub fn take_tray_destination(window: WebviewWindow, tray: State<'_, Tray>) -> Option<String> {
    if window.label() != "main" {
        return None;
    }
    tray.destination
        .lock()
        .ok()
        .and_then(|mut space| space.take())
}

fn check_window(window: &WebviewWindow) -> Result<(), String> {
    if window.label() == LABEL {
        Ok(())
    } else {
        Err("此操作仅可从系统托盘执行。".into())
    }
}
