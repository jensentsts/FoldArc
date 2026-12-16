//! A single Windows picker for Ctrl+O and adding sources. The extra button
//! selects the folder currently being browsed. No shell automation is needed.
use super::{Result, fileops, shell};
use std::{path::PathBuf, sync::mpsc};
use windows::{
    Win32::{
        Foundation::{ERROR_CANCELLED, HWND, S_OK},
        System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance},
        UI::Shell::{Common::COMDLG_FILTERSPEC, *},
    },
    core::{BOOL, HRESULT, HSTRING, Interface, PCWSTR, Ref, Result as ComResult, implement, w},
};
const CURRENT: u32 = 4101;

#[implement(IFileDialogEvents, IFileDialogControlEvents)]
struct Selection(mpsc::Sender<PathBuf>);
impl IFileDialogEvents_Impl for Selection_Impl {
    fn OnFileOk(&self, _: Ref<IFileDialog>) -> ComResult<()> {
        Ok(())
    }
    fn OnFolderChanging(&self, _: Ref<IFileDialog>, _: Ref<IShellItem>) -> ComResult<()> {
        Ok(())
    }
    fn OnFolderChange(&self, _: Ref<IFileDialog>) -> ComResult<()> {
        Ok(())
    }
    fn OnSelectionChange(&self, _: Ref<IFileDialog>) -> ComResult<()> {
        Ok(())
    }
    fn OnShareViolation(
        &self,
        _: Ref<IFileDialog>,
        _: Ref<IShellItem>,
    ) -> ComResult<FDE_SHAREVIOLATION_RESPONSE> {
        Ok(FDESVR_DEFAULT)
    }
    fn OnTypeChange(&self, _: Ref<IFileDialog>) -> ComResult<()> {
        Ok(())
    }
    fn OnOverwrite(
        &self,
        _: Ref<IFileDialog>,
        _: Ref<IShellItem>,
    ) -> ComResult<FDE_OVERWRITE_RESPONSE> {
        Ok(FDEOR_DEFAULT)
    }
}
impl IFileDialogControlEvents_Impl for Selection_Impl {
    fn OnItemSelected(&self, _: Ref<IFileDialogCustomize>, _: u32, _: u32) -> ComResult<()> {
        Ok(())
    }
    fn OnControlActivating(&self, _: Ref<IFileDialogCustomize>, _: u32) -> ComResult<()> {
        Ok(())
    }
    fn OnCheckButtonToggled(&self, _: Ref<IFileDialogCustomize>, _: u32, _: BOOL) -> ComResult<()> {
        Ok(())
    }
    fn OnButtonClicked(&self, control: Ref<IFileDialogCustomize>, id: u32) -> ComResult<()> {
        if id == CURRENT {
            let dialog: IFileDialog = control.ok()?.cast()?;
            unsafe {
                let folder = dialog.GetFolder()?;
                if let Some(path) = fileops::name(&folder, SIGDN_FILESYSPATH)
                    && self.0.send(path).is_ok()
                {
                    dialog.Close(S_OK)?;
                }
            }
        }
        Ok(())
    }
}

pub(super) struct Picker {
    dialog: IFileOpenDialog,
    folder: mpsc::Receiver<PathBuf>,
    cookie: u32,
}
impl Drop for Picker {
    fn drop(&mut self) {
        unsafe {
            let _ = self.dialog.Unadvise(self.cookie);
        }
    }
}
impl Picker {
    pub(super) fn new(add: bool) -> Result<Self> {
        unsafe {
            let dialog: IFileOpenDialog =
                CoCreateInstance(&FileOpenDialog, None, CLSCTX_INPROC_SERVER)?;
            dialog.SetOptions(
                dialog.GetOptions()?
                    | FOS_FORCEFILESYSTEM
                    | FOS_NOCHANGEDIR
                    | FOS_ALLOWMULTISELECT
                    | FOS_FILEMUSTEXIST
                    | FOS_PATHMUSTEXIST
                    | FOS_DONTADDTORECENT,
            )?;
            dialog.SetTitle(if add {
                w!("添加文件或文件夹")
            } else {
                w!("打开文件或文件夹")
            })?;
            if !add {
                let filter = shell::archive_filter();
                let strings: Vec<_> = filter.split_terminator('\0').map(HSTRING::from).collect();
                let filters: Vec<_> = strings
                    .as_chunks::<2>()
                    .0
                    .iter()
                    .map(|[name, pattern]| COMDLG_FILTERSPEC {
                        pszName: PCWSTR(name.as_ptr()),
                        pszSpec: PCWSTR(pattern.as_ptr()),
                    })
                    .collect();
                dialog.SetFileTypes(&filters)?;
            }
            let controls: IFileDialogCustomize = dialog.cast()?;
            controls.AddPushButton(
                CURRENT,
                if add {
                    w!("添加当前文件夹")
                } else {
                    w!("打开当前文件夹")
                },
            )?;
            let _ = controls.MakeProminent(CURRENT);
            let (tx, folder) = mpsc::channel();
            let listener: IFileDialogEvents = Selection(tx).into();
            let cookie = dialog.Advise(&listener)?;
            Ok(Self {
                dialog,
                folder,
                cookie,
            })
        }
    }
    fn show(&self, owner: HWND) -> Result<Vec<PathBuf>> {
        unsafe {
            if let Err(e) = self.dialog.Show(Some(owner)) {
                if e.code() == HRESULT::from_win32(ERROR_CANCELLED.0) {
                    return Ok(Vec::new());
                }
                return Err(e.into());
            }
            if let Ok(dir) = self.folder.try_recv() {
                return Ok(vec![dir]);
            }
            let items = self.dialog.GetResults()?;
            let mut paths = Vec::new();
            for i in 0..items.GetCount()? {
                paths.push(
                    fileops::name(&items.GetItemAt(i)?, SIGDN_FILESYSPATH)
                        .ok_or("所选项目没有文件系统路径")?,
                );
            }
            Ok(paths)
        }
    }
}
pub fn choose(owner: windows_sys::Win32::Foundation::HWND, add: bool) -> Result<Vec<PathBuf>> {
    if let Ok(picker) = Picker::new(add) {
        return picker.show(HWND(owner));
    }
    match shell::menu(owner, &["选择文件…", "选择文件夹…"]) {
        1 => shell::files(owner, None, add),
        2 => Ok(shell::folder(owner, "选择文件夹")?.into_iter().collect()),
        _ => Ok(Vec::new()),
    }
}
