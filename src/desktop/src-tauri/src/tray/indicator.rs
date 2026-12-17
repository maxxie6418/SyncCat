use crate::sidecar::Backend;
use std::time::Duration;
use tauri::{image::Image, AppHandle, Manager};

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
        let frames = [icon.clone(), accent(icon, DIM), accent(icon, ORANGE)];
        let mut last = 0;
        let mut state = String::from("idle");
        let mut missed = 0;
        loop {
            let next = app.state::<Backend>().tray_indicator().await;
            if let Some(value) = next.as_ref().and_then(|v| v.as_str()) {
                state = value.to_owned();
                missed = 0;
            } else {
                missed += 1;
                if missed >= 2 {
                    state = "idle".into();
                }
            }
            let Some(tray) = app.tray_by_id("synccat") else {
                return;
            };
            let active = state == "active" && motion();
            let sequence: &[usize] = if state == "error" {
                &[2]
            } else if active {
                &[1, 0, 1, 0]
            } else {
                &[0]
            };
            for &index in sequence {
                if index != last && tray.set_icon(Some(frames[index].clone())).is_ok() {
                    last = index;
                }
                tokio::time::sleep(Duration::from_millis(if active { 500 } else { 2000 })).await;
            }
        }
    });
}

#[cfg(windows)]
#[test]
fn tray_frames_preserve_shape_and_left_stroke() {
    let icon = tauri::image::default_window_icon_from_app_icon_resource().expect("Windows icon");
    let frames = [icon.clone(), accent(&icon, DIM), accent(&icon, ORANGE)];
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
            assert_eq!(frames[1].rgba()[4 * i..4 * i + 3], DIM);
            assert_eq!(frames[2].rgba()[4 * i..4 * i + 3], ORANGE);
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
