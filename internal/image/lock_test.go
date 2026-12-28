package image

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLockFileInMissingDir(t *testing.T) {
	t.Parallel()
	lockDir := filepath.Join(t.TempDir(), "state", "curb2")
	c, ti := newTestImages(newFakeEngine(), lockDir)
	for _, tt := range []struct {
		lock         func() (*HeldLock, error)
		lockFileName string
	}{
		{c.TryLock, "curb2-common-uid-1000-node-lts-slim-wsbaampr7y5iau2p.lock"},
		{ti.TryLock, "curb2-x-uid-1000-node-lts-slim-wsbaampr7y5iau2p.lock"},
	} {
		l, err := tt.lock()
		if err != nil {
			t.Fatalf("TryLock: %v", err)
		}
		if _, err := os.Stat(filepath.Join(lockDir, tt.lockFileName)); err != nil {
			t.Errorf("lock file: %v", err)
		}
		l.Unlock()
	}
}

func TestLockDirError(t *testing.T) {
	t.Parallel()
	filePath := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(filePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := newTestImages(newFakeEngine(), filepath.Join(filePath, "curb2"))
	if _, err := c.TryLock(); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("TryLock error = %v, want a directory error", err)
	}
	if _, err := c.Lock(context.Background()); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("Lock error = %v, want a directory error", err)
	}
}

func TestTryLockBusy(t *testing.T) {
	t.Parallel()
	c, _ := newTestImages(newFakeEngine(), t.TempDir())
	held, err := c.TryLock()
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	if _, err := c.TryLock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second TryLock error = %v, want ErrBusy", err)
	}
	held.Unlock()
	again, err := c.TryLock()
	if err != nil {
		t.Fatalf("TryLock after Unlock: %v", err)
	}
	again.Unlock()
}

func TestLocksPerImage(t *testing.T) {
	t.Parallel()
	c, ti := newTestImages(newFakeEngine(), t.TempDir())
	cl, err := c.TryLock()
	if err != nil {
		t.Fatalf("common TryLock: %v", err)
	}
	defer cl.Unlock()
	tl, err := ti.TryLock()
	if err != nil {
		t.Fatalf("tool TryLock with common held: %v", err)
	}
	tl.Unlock()
}

func TestLockFree(t *testing.T) {
	t.Parallel()
	c, _ := newTestImages(newFakeEngine(), t.TempDir())
	l, err := c.Lock(context.Background())
	if err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if _, err := c.TryLock(); !errors.Is(err, ErrBusy) {
		t.Errorf("TryLock error = %v, want ErrBusy", err)
	}
	l.Unlock()
}

func TestLockWaits(t *testing.T) {
	t.Parallel()
	c, _ := newTestImages(newFakeEngine(), t.TempDir())
	held, err := c.TryLock()
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	done := make(chan error, 1)
	var got *HeldLock
	go func() {
		l, err := c.Lock(context.Background())
		got = l
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Lock returned %v while the lock was held", err)
	case <-time.After(3 * lockPollInterval / 2):
	}
	held.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Lock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Lock did not return after Unlock")
	}
	if _, err := c.TryLock(); !errors.Is(err, ErrBusy) {
		t.Errorf("TryLock error = %v, want ErrBusy", err)
	}
	got.Unlock()
}

func TestLockCancel(t *testing.T) {
	t.Parallel()
	c, _ := newTestImages(newFakeEngine(), t.TempDir())
	held, err := c.TryLock()
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	defer held.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Lock(ctx)
		done <- err
	}()
	time.Sleep(lockPollInterval / 2)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Lock error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Lock did not return after cancel")
	}
}

func TestLockCloseOnExec(t *testing.T) {
	t.Parallel()
	c, _ := newTestImages(newFakeEngine(), t.TempDir())
	l, err := c.TryLock()
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	defer l.Unlock()
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, l.file.Fd(), syscall.F_GETFD, 0)
	if errno != 0 {
		t.Fatalf("fcntl: %v", errno)
	}
	if flags&syscall.FD_CLOEXEC == 0 {
		t.Error("lock file is not close-on-exec")
	}
}
