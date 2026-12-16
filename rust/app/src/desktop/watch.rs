//! Monitor only the folder on screen. The message loop never waits for
//! changes. A burst of writes is coalesced into a single refresh per tick.
use super::api::wide;
use windows_sys::Win32::{
    Foundation::{HANDLE, INVALID_HANDLE_VALUE, WAIT_OBJECT_0},
    Storage::FileSystem::*,
    System::Threading::WaitForSingleObject,
};
pub struct Watch(HANDLE);
impl Watch {
    pub fn folder(path: &str) -> Option<Self> {
        if path.as_bytes().get(1) != Some(&b':') {
            return None;
        }
        unsafe {
            let drive = wide(&format!("{}:\\", &path[..1]));
            if GetDriveTypeW(drive.as_ptr()) != 3 {
                return None;
            }
            let h = FindFirstChangeNotificationW(
                wide(path).as_ptr(),
                0,
                FILE_NOTIFY_CHANGE_FILE_NAME
                    | FILE_NOTIFY_CHANGE_DIR_NAME
                    | FILE_NOTIFY_CHANGE_SIZE
                    | FILE_NOTIFY_CHANGE_LAST_WRITE,
            );
            if h == INVALID_HANDLE_VALUE || h.is_null() {
                None
            } else {
                Some(Self(h))
            }
        }
    }
    pub fn changed(&self) -> bool {
        unsafe {
            WaitForSingleObject(self.0, 0) == WAIT_OBJECT_0
                && FindNextChangeNotification(self.0) != 0
        }
    }
}
impl Drop for Watch {
    fn drop(&mut self) {
        unsafe {
            FindCloseChangeNotification(self.0);
        }
    }
}
