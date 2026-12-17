use windows_sys::Win32::{
    Foundation::HWND,
    System::LibraryLoader::GetModuleHandleW,
    UI::WindowsAndMessaging::{LoadIconW, SendMessageW, ICON_BIG, WM_SETICON},
};

// Tauri sets ICON_SMALL. Give the taskbar its own static, system-sized
// application resource, including when reopening a destroyed main window.
pub(super) fn install(hwnd: HWND) {
    // LoadIconW returns a shared icon owned by the module for its lifetime.
    unsafe {
        let module = GetModuleHandleW(std::ptr::null());
        if module.is_null() {
            return;
        }
        let resource = tauri::utils::platform::WINDOWS_APP_ICON_RESOURCE_ID as *const u16;
        let icon = LoadIconW(module, resource);
        if !icon.is_null() {
            SendMessageW(hwnd, WM_SETICON, ICON_BIG as usize, icon as isize);
        }
    }
}

#[test]
fn taskbar_icon_survives_window_recreation() {
    use std::ptr::null_mut;
    use windows_sys::Win32::UI::WindowsAndMessaging::{CreateWindowExW, DestroyWindow, WM_GETICON};
    let class: Vec<u16> = "STATIC\0".encode_utf16().collect();
    for _ in 0..2 {
        unsafe {
            let hwnd = CreateWindowExW(
                0,
                class.as_ptr(),
                std::ptr::null(),
                0,
                0,
                0,
                10,
                10,
                null_mut(),
                null_mut(),
                null_mut(),
                std::ptr::null(),
            );
            assert!(!hwnd.is_null());
            install(hwnd);
            let icon = SendMessageW(hwnd, WM_GETICON, ICON_BIG as usize, 0);
            DestroyWindow(hwnd);
            assert_ne!(icon, 0);
        }
    }
}
