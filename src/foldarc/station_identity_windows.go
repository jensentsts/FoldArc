package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

// The volume and file index survive a rename. Creation time guards against
// recycled indices. Read attributes only and never follow reparse points.
func stationIdentity(path string, _ os.FileInfo) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var i windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &i); err != nil {
		return "", err
	}
	if i.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || i.FileIndexHigh == 0 && i.FileIndexLow == 0 {
		return "", errBrokenReference
	}
	return fmt.Sprintf("%x:%x:%x:%x", i.VolumeSerialNumber, i.FileIndexHigh, i.FileIndexLow, i.CreationTime.Nanoseconds()), nil
}
