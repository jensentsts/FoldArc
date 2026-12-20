import { common } from '@kit.AbilityKit';
import { fileIo, fileUri, picker } from '@kit.CoreFileKit';

// The host keeps the picker URI. Never reconstruct access from a path
// copied out of a prior selection. No persistent permission by default.
export interface Selection {
  uri: string;
  folder: boolean;
}

export async function selectLocation(context: common.UIAbilityContext): Promise<Selection | undefined> {
  const options = new picker.DocumentSelectOptions();
  options.maxSelectNumber = 1;
  const folders = canIUse('SystemCapability.FileManagement.UserFileService.FolderSelection');
  if (folders) {
    options.selectMode = picker.DocumentSelectMode.FOLDER;
  }
  const urls = await new picker.DocumentViewPicker(context).select(options);
  if (urls.length === 0) {
    return undefined;
  }
  const selected: Selection = { uri: urls[0], folder: folders };
  return selected;
}

// The callback runs only within the current grant. File-only devices
// return the chosen item directly. A revoked grant is surfaced to the host.
export async function visitLocation(selected: Selection, cancelled: () => boolean,
  visit: (uri: string, name: string, directory: boolean, size: number, modified: number) => boolean): Promise<void> {
  if (cancelled()) { return; }
  const root = new fileUri.FileUri(selected.uri);
  if (!selected.folder) {
    const file = await fileIo.open(selected.uri, fileIo.OpenMode.READ_ONLY);
    try {
      const stat = await fileIo.stat(file.fd);
      if (!cancelled()) { visit(selected.uri, root.name, false, stat.size, stat.mtime); }
    } finally {
      await fileIo.close(file);
    }
    return;
  }
  const names = await fileIo.listFile(root.path, { recursion: false });
  for (const name of names) {
    if (cancelled()) { return; }
    if (!name || name === '.' || name === '..' || name.includes('/')) { continue; }
    const path = root.path + '/' + name;
    const stat = await fileIo.lstat(path);
    if (stat.isSymbolicLink()) { continue; }
    if (cancelled() || !visit(fileUri.getUriFromPath(path), name, stat.isDirectory(), stat.size, stat.mtime)) {
      return;
    }
  }
}
