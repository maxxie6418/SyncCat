use serde::Serialize;
use std::{path::Path, sync::Mutex};
use tauri::{State, WebviewWindow};

const RESELECT: &str = "所选同步目录已失效，请重新选择。";

// The WebView can refer to a selection, but cannot provide a path to Go.
// Keep only the most recent picker result for this page and this invitation.
#[derive(Default)]
pub struct InviteFolders(Mutex<Picker>);

#[derive(Default)]
struct Picker {
    page: u64,
    next: u64,
    current: Option<(String, Selection)>,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Selection {
    selection_id: u64,
    path: String,
}

fn resolve(path: &Path) -> Result<String, String> {
    let path = dunce::canonicalize(path).map_err(|_| RESELECT)?;
    if !path.is_absolute() || !path.is_dir() || path.parent().is_none() {
        return Err("请选择已有文件夹，不能选择磁盘根目录。".into());
    }
    path.into_os_string()
        .into_string()
        .map_err(|_| "目录路径无法表示为 UTF-8。".into())
}

impl InviteFolders {
    pub fn reset(&self) {
        if let Ok(mut picker) = self.0.lock() {
            picker.page += 1;
            picker.current = None;
        }
    }

    fn page(&self) -> Result<u64, String> {
        Ok(self.0.lock().map_err(|_| RESELECT)?.page)
    }

    fn save(&self, page: u64, link: String, path: &Path) -> Result<Selection, String> {
        let path = resolve(path)?;
        let mut picker = self.0.lock().map_err(|_| RESELECT)?;
        if picker.page != page {
            return Err(RESELECT.into());
        }
        picker.next += 1;
        let selection = Selection {
            selection_id: picker.next,
            path,
        };
        picker.current = Some((link, selection.clone()));
        Ok(selection)
    }

    fn release(&self, id: u64) {
        if let Ok(mut picker) = self.0.lock() {
            if matches!(picker.current.as_ref(), Some((_, s)) if s.selection_id == id) {
                picker.current = None;
            }
        }
    }

    pub fn path(&self, link: &str, id: u64) -> Result<String, String> {
        let picker = self.0.lock().map_err(|_| RESELECT)?;
        let (owner, selection) = picker.current.as_ref().ok_or(RESELECT)?;
        if selection.selection_id != id || link != owner {
            return Err(RESELECT.into());
        }
        let checked = resolve(Path::new(&selection.path))?;
        if checked != selection.path {
            return Err(RESELECT.into());
        }
        Ok(checked)
    }
}

pub fn check_window(window: &WebviewWindow) -> Result<(), String> {
    if window.label() == "main" && window.is_visible().unwrap_or(false) {
        Ok(())
    } else {
        Err("请在 SyncCat 主窗口确认同步目录。".into())
    }
}

#[tauri::command]
pub async fn pick_invite_folder(
    link: String,
    window: WebviewWindow,
    folders: State<'_, InviteFolders>,
) -> Result<Option<Selection>, String> {
    check_window(&window)?;
    let page = folders.page()?;
    let Some(folder) = rfd::AsyncFileDialog::new()
        .set_parent(&window)
        .set_title("选择空文件夹或新建文件夹以加入同步空间")
        .pick_folder()
        .await
    else {
        return Ok(None);
    };
    check_window(&window)?;
    folders.save(page, link, folder.path()).map(Some)
}

#[tauri::command]
pub fn release_invite_folder(selection_id: u64, folders: State<'_, InviteFolders>) {
    folders.release(selection_id);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_current_picker_result_can_be_confirmed_or_retried() {
        let a = tempfile::tempdir().unwrap();
        let b = tempfile::tempdir().unwrap();
        let folders = InviteFolders::default();
        let page = folders.page().unwrap();
        assert!(folders.path("one", 0).is_err());
        let first = folders.save(page, "one".into(), a.path()).unwrap();
        assert!(folders.path("two", first.selection_id).is_err());
        for _ in 0..2 {
            assert_eq!(folders.path("one", first.selection_id).unwrap(), first.path);
        }
        let second = folders.save(page, "one".into(), b.path()).unwrap();
        folders.release(first.selection_id);
        assert!(folders.path("one", first.selection_id).is_err());
        assert_eq!(
            folders.path("one", second.selection_id).unwrap(),
            second.path
        );
        folders.release(second.selection_id);
        assert!(folders.path("one", second.selection_id).is_err());
        let active = folders.save(page, "two".into(), b.path()).unwrap();
        folders.reset();
        assert!(folders.path("two", active.selection_id).is_err());
        assert!(folders.save(page, "two".into(), b.path()).is_err());
    }

    #[test]
    fn a_removed_directory_is_not_accepted() {
        let folder = tempfile::tempdir().unwrap();
        let picker = InviteFolders::default();
        let picked = picker.save(0, "link".into(), folder.path()).unwrap();
        folder.close().unwrap();
        assert!(picker.path("link", picked.selection_id).is_err());
    }

    #[cfg(unix)]
    #[test]
    fn the_preview_resolves_aliases_and_catches_a_changed_destination() {
        use std::os::unix::fs::symlink;
        let root = tempfile::tempdir().unwrap();
        let alias = root.path().join("alias");
        let original = root.path().join("original");
        std::fs::create_dir(&original).unwrap();
        symlink(&original, &alias).unwrap();
        let picker = InviteFolders::default();
        let picked = picker.save(0, "link".into(), &alias).unwrap();
        assert_eq!(picked.path, resolve(&original).unwrap());
        std::fs::remove_dir(&original).unwrap();
        symlink(root.path(), &original).unwrap();
        assert!(picker.path("link", picked.selection_id).is_err());
    }
}
