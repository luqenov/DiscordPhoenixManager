//go:build windows

package installer

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func InstallationLock(root string) (func(), error) {
	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(parent, "."+filepath.Base(root)+".phoenix.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	var ov windows.Overlapped
	handle := windows.Handle(f.Fd())
	err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
	if err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errors.New(lockBusyMessage)
		}
		return nil, err
	}
	return func() {
		var uov windows.Overlapped
		_ = windows.UnlockFileEx(handle, 0, 1, 0, &uov)
		_ = f.Close()
	}, nil
}
