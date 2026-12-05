use std::{env, ffi::OsString};

use serde::Serialize;

pub const UPDATE_TOKEN: &str = "SYNCCAT_UPDATE_GITHUB_TOKEN";

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Source {
    Saved,
    Environment,
    None,
}

fn environment() -> Option<OsString> {
    env::var_os(UPDATE_TOKEN).filter(|token| !token.is_empty())
}

pub fn source() -> Result<Source, String> {
    Ok(if vault::read()?.is_some() {
        Source::Saved
    } else if environment().is_some() {
        Source::Environment
    } else {
        Source::None
    })
}

pub fn token() -> Result<Option<OsString>, String> {
    Ok(vault::read()?.map(OsString::from).or_else(environment))
}

pub fn persist(token: &str) -> Result<(), String> {
    vault::write(token)
}

pub fn clear() -> Result<(), String> {
    vault::delete()
}

pub fn validate(token: &str) -> Result<&str, String> {
    let token = token.trim();
    let suffix = token.strip_prefix("github_pat_").unwrap_or_default();
    if suffix.is_empty()
        || token.len() > 2560
        || !suffix
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || byte == b'_')
    {
        return Err("请输入完整的 GitHub 细粒度令牌".into());
    }
    Ok(token)
}

#[cfg(windows)]
mod vault {
    use std::{
        io,
        ptr::{self, NonNull},
        slice,
    };
    use windows_sys::Win32::{
        Foundation::ERROR_NOT_FOUND,
        Security::Credentials::{
            CredDeleteW, CredFree, CredReadW, CredWriteW, CREDENTIALW,
            CRED_MAX_CREDENTIAL_BLOB_SIZE, CRED_PERSIST_LOCAL_MACHINE, CRED_TYPE_GENERIC,
        },
    };

    const TARGET: &str = "SyncCat/UpdateGitHubToken";

    struct Credential(NonNull<CREDENTIALW>);

    impl Drop for Credential {
        fn drop(&mut self) {
            // CredReadW gives ownership of one allocation including the blob.
            unsafe { CredFree(self.0.as_ptr().cast()) };
        }
    }

    fn wide(value: &str) -> Vec<u16> {
        value.encode_utf16().chain(std::iter::once(0)).collect()
    }

    fn read_at(target: &str) -> Result<Option<String>, String> {
        let target = wide(target);
        let mut raw = ptr::null_mut();
        if unsafe { CredReadW(target.as_ptr(), CRED_TYPE_GENERIC, 0, &mut raw) } == 0 {
            if io::Error::last_os_error().raw_os_error() == Some(ERROR_NOT_FOUND as i32) {
                return Ok(None);
            }
            return Err("无法读取 Windows 凭据管理器，请打开「更新凭据」重试".into());
        }
        let credential = Credential(NonNull::new(raw).ok_or("Windows 凭据读取结果无效")?);
        let data = unsafe { credential.0.as_ref() };
        if data.CredentialBlob.is_null()
            || data.CredentialBlobSize == 0
            || data.CredentialBlobSize > CRED_MAX_CREDENTIAL_BLOB_SIZE
        {
            return Err("已保存的更新凭据无效，请重新保存".into());
        }
        // The blob remains valid until Credential is dropped at the end of this function.
        let bytes =
            unsafe { slice::from_raw_parts(data.CredentialBlob, data.CredentialBlobSize as usize) };
        String::from_utf8(bytes.to_vec())
            .map(Some)
            .map_err(|_| "已保存的更新凭据无效，请重新保存".into())
    }

    fn write_at(target: &str, token: &str) -> Result<(), String> {
        let mut target = wide(target);
        let mut account = wide("SyncCat");
        let mut secret = token.as_bytes().to_vec();
        let credential = CREDENTIALW {
            Type: CRED_TYPE_GENERIC,
            TargetName: target.as_mut_ptr(),
            UserName: account.as_mut_ptr(),
            CredentialBlobSize: secret.len() as u32,
            CredentialBlob: secret.as_mut_ptr(),
            Persist: CRED_PERSIST_LOCAL_MACHINE,
            ..CREDENTIALW::default()
        };
        // CredWriteW copies the fields synchronously into the current user's credential set.
        let written = unsafe { CredWriteW(&credential, 0) } != 0;
        secret.fill(0);
        if !written {
            return Err("无法保存到 Windows 凭据管理器".into());
        }
        Ok(())
    }

    fn delete_at(target: &str) -> Result<(), String> {
        let target = wide(target);
        if unsafe { CredDeleteW(target.as_ptr(), CRED_TYPE_GENERIC, 0) } == 0
            && io::Error::last_os_error().raw_os_error() != Some(ERROR_NOT_FOUND as i32)
        {
            return Err("无法清除已保存的更新凭据".into());
        }
        Ok(())
    }

    pub fn read() -> Result<Option<String>, String> {
        read_at(TARGET)
    }

    pub fn write(token: &str) -> Result<(), String> {
        write_at(TARGET, token)
    }

    pub fn delete() -> Result<(), String> {
        delete_at(TARGET)
    }

    #[cfg(test)]
    mod tests {
        use super::*;

        struct TestCredential(String);
        impl Drop for TestCredential {
            fn drop(&mut self) {
                let _ = delete_at(&self.0);
            }
        }

        #[test]
        fn saves_replaces_and_clears_a_credential() {
            let temp = tempfile::tempdir().unwrap();
            let target = TestCredential(format!(
                "SyncCat/Test/{}/{}",
                std::process::id(),
                temp.path().display()
            ));
            assert!(read_at(&target.0).unwrap().is_none());
            write_at(&target.0, "github_pat_test_one").unwrap();
            assert!(read_at(&target.0)
                .unwrap()
                .is_some_and(|token| token == "github_pat_test_one"));
            write_at(&target.0, "github_pat_test_two").unwrap();
            assert!(read_at(&target.0)
                .unwrap()
                .is_some_and(|token| token == "github_pat_test_two"));
            delete_at(&target.0).unwrap();
            assert!(read_at(&target.0).unwrap().is_none());
            delete_at(&target.0).unwrap();
        }
    }
}

#[cfg(not(windows))]
mod vault {
    pub fn read() -> Result<Option<String>, String> {
        Ok(None)
    }

    pub fn write(_: &str) -> Result<(), String> {
        Err("此平台未接入 Windows 凭据管理器".into())
    }

    pub fn delete() -> Result<(), String> {
        Err("此平台未接入 Windows 凭据管理器".into())
    }
}
