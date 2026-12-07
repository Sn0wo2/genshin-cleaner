package backend

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func gameRunning() (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}

	defer func() { _ = windows.CloseHandle(snapshot) }()

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return false, err
	}

	for {
		name := strings.ReplaceAll(strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])), " ", "")
		base := strings.TrimSuffix(name, ".exe")

		if base == "yuanshen" || base == "genshinimpact" {
			return true, nil
		}

		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return false, nil
			}

			return false, err
		}
	}
}
