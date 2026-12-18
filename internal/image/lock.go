package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const lockPollInterval = 200 * time.Millisecond

// ErrBusy means that another process holds the lock.
var ErrBusy = errors.New("lock is busy")

// HeldLock is a held lock of one image.
type HeldLock struct{ file *os.File }

// Unlock releases the lock. The release holds even when a forked child still shares the file.
func (l *HeldLock) Unlock() {
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}

// TryLock takes the lock of the image. It returns ErrBusy when another process holds it.
// A caller that locks more than one image must lock the lowest layer first.
// The lock is a flock on one file in the lock directory. The file name is
// the image name in slug form with .lock added.
func (i image) TryLock() (*HeldLock, error) {
	f, err := i.openLockFile()
	if err != nil {
		return nil, err
	}
	if err := tryFlock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &HeldLock{file: f}, nil
}

// Lock waits for the lock of the image until it is free or ctx ends.
// It returns the error of ctx when ctx ends first.
// A caller that locks more than one image must lock the lowest layer first.
func (i image) Lock(ctx context.Context) (*HeldLock, error) {
	ticker := time.NewTicker(lockPollInterval)
	defer ticker.Stop()
	for {
		lock, err := i.TryLock()
		if !errors.Is(err, ErrBusy) {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (i image) openLockFile() (*os.File, error) {
	if err := os.MkdirAll(i.lockDir, 0o777); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(i.lockDir, slug(i.name)+".lock")
	return os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o666)
}

func tryFlock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EWOULDBLOCK):
		return ErrBusy
	default:
		return fmt.Errorf("lock %s: %w", f.Name(), err)
	}
}
