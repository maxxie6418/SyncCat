use crate::sidecar::Backend;
use std::{
    fs, io,
    path::{Path, PathBuf},
    time::Duration,
};
use tauri::{image::Image, AppHandle, Manager};
use tokio::sync::watch;

// A missing opt-out marker keeps existing installations enabled. This lives
// beside the desktop data, independent of the main WebView and sync engine.
pub struct Preference {
    marker: PathBuf,
    enabled: watch::Sender<bool>,
}

impl Preference {
    pub fn load(dir: &Path) -> Self {
        let marker = dir.join("tray-status.disabled");
        let enabled = watch::Sender::new(!marker.exists());
        Self { marker, enabled }
    }

    fn save(&self, enabled: bool) -> io::Result<bool> {
        if enabled {
            match fs::remove_file(&self.marker) {
                Err(e) if e.kind() != io::ErrorKind::NotFound => return Err(e),
                _ => {}
            }
        } else {
            if let Some(parent) = self.marker.parent() {
                fs::create_dir_all(parent)?;
            }
            fs::write(&self.marker, [])?;
        }
        self.enabled.send_replace(enabled);
        Ok(enabled)
    }
}

#[tauri::command]
pub fn tray_status_enabled(pref: tauri::State<'_, Preference>) -> bool {
    *pref.enabled.borrow()
}

#[tauri::command]
pub fn set_tray_status_enabled(
    pref: tauri::State<'_, Preference>,
    enabled: bool,
) -> Result<bool, String> {
    pref.save(enabled)
        .map_err(|_| "无法保存托盘图标设置".to_owned())
}

const RED: [u8; 3] = [220, 38, 38];
const WAITING: [u8; 3] = [166, 188, 216];
const UNKNOWN: [u8; 3] = [148, 163, 184];
const BLUE: [u8; 3] = [37, 99, 235];
const DIM: [u8; 3] = [140, 190, 255];
const ORANGE: [u8; 3] = [242, 120, 24];

// Reuse the DPI-selected taskbar resource. Antialiasing may round the colors,
// so classify by blue dominance rather than exact RGB equality.
fn accent(icon: &Image<'_>, color: [u8; 3]) -> Image<'static> {
    let mut rgba = icon.rgba().to_vec();
    for pixel in rgba.chunks_exact_mut(4) {
        if pixel[3] != 0 && pixel[2].saturating_sub(pixel[1]) > 40 {
            pixel[..3].copy_from_slice(&color);
        }
    }
    Image::new_owned(rgba, icon.width(), icon.height())
}

// One round trip per agent poll. Cache the rising half and play it backwards.
const HALF: usize = 20;
const POLL: Duration = Duration::from_secs(2);

fn pulse_color(step: usize) -> [u8; 3] {
    let t = step as f32 / HALF as f32;
    let mix = t * t * (3.0 - 2.0 * t);
    std::array::from_fn(|i| (BLUE[i] as f32 + (DIM[i] - BLUE[i]) as f32 * mix).round() as u8)
}

const FLOW_STEPS: usize = 30; // 1.5 s at 50 ms/frame
const FLOW_START: usize = HALF + 5;

// Equal arc-length samples of synccat-logo.svg's right stroke, forehead to jaw.
// Same coordinates as the master; windows-icons.mjs only trims the left stroke.
const STROKE: [(f32, f32); 25] = [
    (30.80, 21.00),
    (33.29, 21.00),
    (35.79, 21.00),
    (38.28, 21.00),
    (40.67, 20.49),
    (42.65, 18.97),
    (44.62, 17.44),
    (46.59, 15.91),
    (48.56, 14.38),
    (50.66, 14.27),
    (50.73, 16.74),
    (50.53, 19.23),
    (50.34, 21.71),
    (50.14, 24.20),
    (50.00, 26.69),
    (50.54, 29.11),
    (51.26, 31.50),
    (51.72, 33.95),
    (51.77, 36.44),
    (51.33, 38.89),
    (50.41, 41.20),
    (49.05, 43.29),
    (47.35, 45.11),
    (45.41, 46.68),
    (43.30, 48.00),
];

fn stroke_position(x: f32, y: f32) -> f32 {
    let mut nearest = f32::INFINITY;
    let mut position = 0.0;
    for (i, pair) in STROKE.windows(2).enumerate() {
        let (a, b) = pair[0];
        let (dx, dy) = (pair[1].0 - a, pair[1].1 - b);
        let t = (((x - a) * dx + (y - b) * dy) / (dx * dx + dy * dy)).clamp(0.0, 1.0);
        let distance = (x - a - t * dx).powi(2) + (y - b - t * dy).powi(2);
        if distance < nearest {
            nearest = distance;
            position = (i as f32 + t) / (STROKE.len() - 1) as f32;
        }
    }
    position
}

fn flow_color(position: f32, step: usize) -> [u8; 3] {
    // F: gray-blue highlight with a short leading edge and a longer tail.
    let period = 1.425;
    let head = step as f32 / FLOW_STEPS as f32 * period - 0.105;
    let distance = (position - head + period / 2.0).rem_euclid(period) - period / 2.0;
    let width = 1.10 * if distance > 0.0 { 0.105 } else { 0.32 };
    let t = (1.0 - distance.abs() / width).max(0.0);
    let mix = t * t * (3.0 - 2.0 * t);
    std::array::from_fn(|i| {
        (BLUE[i] as f32 + (WAITING[i] as f32 - BLUE[i] as f32) * mix).round() as u8
    })
}

fn frames<'a>(icon: &Image<'a>) -> Vec<Image<'a>> {
    let mut frames = vec![icon.clone()];
    frames.extend((1..=HALF).map(|step| accent(icon, pulse_color(step))));
    frames.extend([ORANGE, UNKNOWN, RED, WAITING].map(|color| accent(icon, color)));
    let width = icon.width() as usize;
    let span = if width <= 40 { 45.25 } else { 48.0 };
    let coord = |v: usize| 32.0 + ((v as f32 + 0.5) / width as f32 - 0.5) * span;
    let positions: Vec<_> = icon
        .rgba()
        .chunks_exact(4)
        .enumerate()
        .filter(|(_, p)| p[3] != 0 && p[2].saturating_sub(p[1]) > 40)
        .map(|(i, _)| (4 * i, stroke_position(coord(i % width), coord(i / width))))
        .collect();
    for upload in [false, true] {
        for step in 0..FLOW_STEPS {
            let mut rgba = icon.rgba().to_vec();
            for &(offset, s) in &positions {
                let color = flow_color(if upload { 1.0 - s } else { s }, step);
                rgba[offset..offset + 3].copy_from_slice(&color);
            }
            frames.push(Image::new_owned(rgba, icon.width(), icon.height()));
        }
    }
    frames
}

fn frame_index(state: &str, step: usize) -> usize {
    match state {
        "offline" | "error" => HALF + 3,
        "limited" | "issue" => HALF + 1,
        "waiting" => HALF + 4,
        "unknown" => HALF + 2,
        "download" => FLOW_START + step % FLOW_STEPS,
        "upload" => FLOW_START + FLOW_STEPS + step % FLOW_STEPS,
        "active" => HALF - step.abs_diff(HALF),
        _ => 0,
    }
}

#[cfg(windows)]
fn motion() -> bool {
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        SystemParametersInfoW, SPI_GETCLIENTAREAANIMATION,
    };
    let mut enabled = 0i32;
    unsafe {
        SystemParametersInfoW(
            SPI_GETCLIENTAREAANIMATION,
            0,
            (&mut enabled as *mut i32).cast(),
            0,
        ) != 0
            && enabled != 0
    }
}
#[cfg(not(windows))]
fn motion() -> bool {
    true
}

pub(super) fn start(app: AppHandle) {
    tauri::async_runtime::spawn(async move {
        let Some(icon) = app.default_window_icon() else {
            return;
        };
        let frames = frames(icon);
        let mut enabled = app.state::<Preference>().enabled.subscribe();
        let mut last = 0;
        let mut state = String::from("idle");
        let mut missed = 0;
        let mut phase = 0;
        let mut tooltip = "";
        loop {
            if !*enabled.borrow_and_update() {
                let Some(tray) = app.tray_by_id("synccat") else {
                    return;
                };
                if last != 0 && tray.set_icon(Some(frames[0].clone())).is_ok() {
                    last = 0;
                }
                if tray.set_tooltip(Some("SyncCat")).is_ok() {
                    tooltip = "SyncCat";
                }
                phase = 0;
                state = "idle".into();
                missed = 0;
                if enabled.changed().await.is_err() {
                    return;
                }
                continue;
            }
            // Finish any in-flight IPC exchange before checking the new preference.
            let next = app.state::<Backend>().tray_indicator().await;
            if enabled.has_changed().unwrap_or(true) {
                continue;
            }
            if let Some(value) = next.as_ref().and_then(|v| v.as_str()) {
                if value != state {
                    phase = 0;
                }
                state = value.to_owned();
                missed = 0;
            } else {
                missed += 1;
                if missed >= 2 {
                    state = "unknown".into();
                }
            }
            let Some(tray) = app.tray_by_id("synccat") else {
                return;
            };
            let label = match state.as_str() {
                "offline" => "SyncCat · 网络已断开",
                "limited" => "SyncCat · 外网异常",
                "unknown" => "SyncCat · 状态未知",
                "error" => "SyncCat · 引擎异常",
                "issue" => "SyncCat · 空间异常",
                "upload" => "SyncCat · 上传中",
                "download" => "SyncCat · 下载中",
                "active" => "SyncCat · 双向同步中",
                "waiting" => "SyncCat · 等待连接",
                _ => "SyncCat",
            };
            if label != tooltip && tray.set_tooltip(Some(label)).is_ok() {
                tooltip = label;
            }
            let transfer = matches!(state.as_str(), "upload" | "download" | "active");
            let active = transfer && motion();
            let count = if active { HALF * 2 } else { 1 };
            let start = tokio::time::Instant::now();
            for step in 0..count {
                let index = if transfer && !active {
                    0
                } else {
                    frame_index(&state, phase + step)
                };
                if index != last && tray.set_icon(Some(frames[index].clone())).is_ok() {
                    last = index;
                }
                let deadline = start + POLL * (step + 1) as u32 / count as u32;
                if tokio::time::timeout_at(deadline, enabled.changed())
                    .await
                    .is_ok()
                {
                    break;
                }
            }
            phase = if active && state != "active" {
                (phase + count) % FLOW_STEPS
            } else {
                0
            };
        }
    });
}

#[test]
fn directional_flow_matches_preview() {
    assert_eq!(stroke_position(30.8, 21.0), 0.0);
    assert_eq!(stroke_position(43.3, 48.0), 1.0);
    for step in 0..FLOW_STEPS {
        let head = step as f32 / FLOW_STEPS as f32 * 1.425 - 0.105;
        assert_eq!(flow_color(head, step), WAITING);
        assert_eq!(flow_color(head - 0.32 * 1.1, step), BLUE);
        assert_eq!(flow_color(head + 0.105 * 1.1, step), BLUE);
    }
    assert_eq!(frame_index("upload", 40), frame_index("upload", 10));
    assert_eq!(frame_index("download", 30), frame_index("download", 0));
}

#[test]
fn pulse_eases_at_both_ends_and_returns_to_blue() {
    let color = |step| pulse_color(frame_index("active", step));
    assert_eq!(color(0), BLUE);
    assert_eq!(color(HALF), DIM);
    assert_eq!(color(HALF * 2), BLUE);
    for step in 1..=HALF {
        assert_eq!(color(step), color(HALF * 2 - step));
        for channel in 0..3 {
            let delta = color(step)[channel] - color(step - 1)[channel];
            assert!(delta <= 8);
            if step == 1 || step == HALF {
                assert!(delta <= 1);
            }
        }
    }
}

#[cfg(windows)]
#[test]
fn tray_frames_preserve_shape_and_left_stroke() {
    let icon = tauri::image::default_window_icon_from_app_icon_resource().expect("Windows icon");
    let frames = frames(&icon);
    // Compare the location of the brightest pixels in real Windows frames.
    let height = |state, step| {
        let mut y = 0.0;
        let mut weight = 0.0;
        for (i, p) in frames[frame_index(state, step)]
            .rgba()
            .chunks_exact(4)
            .enumerate()
        {
            let w = p[0].saturating_sub(BLUE[0]) as f64 * p[3] as f64;
            y += (i / icon.width() as usize) as f64 * w;
            weight += w;
        }
        y / weight
    };
    assert!(height("upload", 6) > height("upload", 22));
    assert!(height("download", 6) < height("download", 22));
    let mut pixels = 0;
    for (i, p) in frames[0].rgba().chunks_exact(4).enumerate() {
        for frame in &frames[1..] {
            let q = &frame.rgba()[4 * i..4 * i + 4];
            assert_eq!(p[3], q[3]);
            if p[2].saturating_sub(p[1]) <= 40 {
                assert_eq!(p, q);
            }
        }
        if p[2].saturating_sub(p[1]) > 40 && p[3] > 128 {
            assert_eq!(frames[HALF].rgba()[4 * i..4 * i + 3], DIM);
            assert_eq!(frames[HALF + 1].rgba()[4 * i..4 * i + 3], ORANGE);
            for (state, color) in [
                ("offline", RED),
                ("error", RED),
                ("issue", ORANGE),
                ("limited", ORANGE),
                ("waiting", WAITING),
                ("unknown", UNKNOWN),
            ] {
                let index = frame_index(state, 0);
                assert_eq!(frames[index].rgba()[4 * i..4 * i + 3], color);
            }
            pixels += 1;
        }
    }
    assert!(pixels > (icon.width() * icon.height() / 10) as usize);
    if let Some(path) = std::env::var_os("SYNCCAT_TRAY_PREVIEW") {
        for (i, f) in frames.iter().enumerate() {
            std::fs::write(
                std::path::Path::new(&path).join(format!("tray-{i}.rgba")),
                f.rgba(),
            )
            .unwrap();
        }
    }
}

#[test]
fn tray_preference_survives_restart_and_failed_writes() {
    let dir = tempfile::tempdir().unwrap();
    let pref = Preference::load(dir.path());
    let mut updates = pref.enabled.subscribe();
    assert!(*updates.borrow());
    pref.save(false).unwrap();
    assert!(updates.has_changed().unwrap());
    assert!(!*updates.borrow_and_update());
    let reopened = Preference::load(dir.path());
    assert!(!*reopened.enabled.borrow());
    reopened.save(true).unwrap();
    assert!(*Preference::load(dir.path()).enabled.borrow());
    fs::create_dir(&pref.marker).unwrap();
    assert!(pref.save(true).is_err());
    assert!(!*updates.borrow());
    assert!(!updates.has_changed().unwrap());
}
