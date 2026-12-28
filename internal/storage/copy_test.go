package storage_test

import (
	"errors"
	"io"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/disk"
)

// TestCopyThrough is the copy a backend falls back on (#670).
func TestCopyThrough(t *testing.T) {
	t.Parallel()
	s, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err = s.Put(t.Context(), "a", io.LimitReader(zeros{}, 9), 9); err != nil {
		t.Fatal(err)
	}

	info, err := storage.CopyThrough(t.Context(), s, "a", "b")
	if err != nil || info.Key != "b" || info.Size != 9 {
		t.Errorf("CopyThrough = %+v, %v; want b of 9 bytes", info, err)
	}
	if _, err = storage.CopyThrough(t.Context(), s, "missing", "c"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("CopyThrough of what is not there = %v, want ErrNotFound", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
