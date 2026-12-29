package vaultr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// LockFileName is the single-flight lock file inside a vault root directory.
const LockFileName = ".vaultr.lock"

// ErrLocked is returned when another ingestion or move holds .vaultr.lock.
var ErrLocked = errors.New("vaultr: vault ingestion lock already held")

// Lock represents an acquired single-flight .vaultr.lock guard.
type Lock struct {
	path     string
	released bool
}

// AcquireLock exclusively creates <vaultDir>/.vaultr.lock using O_CREATE|O_EXCL.
func AcquireLock(vaultDir string) (*Lock, error) {
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(vaultDir, LockFileName)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, lockPath)
		}
		return nil, err
	}
	_, _ = fmt.Fprintf(f, "pid=%d\ntime=%s\n", os.Getpid(), time.Now().In(PacificLocation()).Format(time.RFC3339))
	if err := f.Close(); err != nil {
		_ = os.Remove(lockPath)
		return nil, err
	}
	return &Lock{path: lockPath}, nil
}

// Release removes .vaultr.lock idempotently.
func (l *Lock) Release() error {
	if l == nil || l.released {
		return nil
	}
	l.released = true
	if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
