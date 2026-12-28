package files_test

import (
	"context"
	"errors"
	"iter"
	"slices"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/db/dbtest"
	"github.com/stratus-private-cloud/stratus-backend/internal/files"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
	"github.com/stratus-private-cloud/stratus-backend/internal/storage/storagetest"
)

// listed is a store whose listing can be made to lie or to take its time.
type listed struct {
	storage.Storage
	hide   string
	before func()
}

func (l listed) List(ctx context.Context, prefix string) iter.Seq2[storage.ObjectInfo, error] {
	return func(yield func(storage.ObjectInfo, error) bool) {
		if l.before != nil {
			l.before()
		}
		for info, err := range l.Storage.List(ctx, prefix) {
			if err == nil && info.Key == l.hide {
				continue
			}
			if !yield(info, err) {
				return
			}
		}
	}
}

// TestCollectReportsAFileWhoseBlobIsGone: the sweep holds both halves, so a
// row over nothing is found by it and not by whoever opens the file (#685).
func TestCollectReportsAFileWhoseBlobIsGone(t *testing.T) {
	t.Parallel()
	s, blobs := service(t)
	write(t, s, "kept.txt", "kept")
	lost := write(t, s, "lost.txt", "lost")
	also := write(t, s, "also lost.txt", "also")
	for _, f := range []string{lost.BlobKey, also.BlobKey} {
		if err := blobs.Delete(t.Context(), f); err != nil {
			t.Fatal(err)
		}
	}

	done, err := s.Collect(t.Context(), 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	slices.Sort(done.MissingPaths)
	if want := []string{"also lost.txt", "lost.txt"}; done.Missing != 2 || !slices.Equal(done.MissingPaths, want) {
		t.Errorf("Missing = %d %q, want 2 %q", done.Missing, done.MissingPaths, want)
	}
	if _, err := s.Stat(t.Context(), owner, "lost.txt"); err != nil {
		t.Errorf("the sweep touched a row it only reports: %v", err)
	}
}

func TestCollectNamesOnlySoManyMissingFiles(t *testing.T) {
	t.Parallel()
	s, blobs := service(t)
	write(t, s, "kept.txt", "kept")
	for i := range 25 {
		f := write(t, s, "lost "+string(rune('a'+i))+".txt", "lost")
		if err := blobs.Delete(t.Context(), f.BlobKey); err != nil {
			t.Fatal(err)
		}
	}
	done, err := s.Collect(t.Context(), 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if done.Missing != 25 || len(done.MissingPaths) != 20 {
		t.Errorf("Missing = %d, %d named; want 25 and 20", done.Missing, len(done.MissingPaths))
	}
}

// TestCollectAsksAgainBeforeItCallsAFileMissing: a listing takes minutes, so
// a key it did not show is only a question.
func TestCollectAsksAgainBeforeItCallsAFileMissing(t *testing.T) {
	t.Parallel()

	t.Run("a blob the listing skipped is still there", func(t *testing.T) {
		t.Parallel()
		s, blobs, meta := serviceOver(t)
		f := write(t, s, "here.txt", "here")
		write(t, s, "other.txt", "other")
		done, err := files.New(listed{Storage: blobs, hide: f.BlobKey}, meta).Collect(t.Context(), 0)
		if err != nil || done.Missing != 0 {
			t.Errorf("Collect = %+v, %v; want nothing missing", done, err)
		}
	})

	t.Run("a file deleted meanwhile is nobody's loss", func(t *testing.T) {
		t.Parallel()
		s, blobs, meta := serviceOver(t)
		f := write(t, s, "going.txt", "going")
		write(t, s, "other.txt", "other")
		slow := listed{Storage: blobs, before: func() {
			if err := meta.DeleteFile(t.Context(), owner, "going.txt"); err != nil {
				t.Error(err)
			}
			if err := blobs.Delete(t.Context(), f.BlobKey); err != nil {
				t.Error(err)
			}
		}}
		done, err := files.New(slow, meta).Collect(t.Context(), 0)
		if err != nil || done.Missing != 0 {
			t.Errorf("Collect = %+v, %v; want nothing missing", done, err)
		}
	})
}

func TestCollectSaysWhenItCouldNotLookForMissingFiles(t *testing.T) {
	t.Parallel()
	blobs, meta := breakable(t)
	f := write(t, files.New(blobs, meta), "lost.txt", "lost")
	write(t, files.New(blobs, meta), "kept.txt", "kept")
	if err := blobs.Delete(t.Context(), f.BlobKey); err != nil {
		t.Fatal(err)
	}

	t.Run("the database will not name the file", func(t *testing.T) {
		broken := files.New(blobs, dbtest.FailOn(t, meta, "FilesHolding"))
		if _, err := broken.Collect(t.Context(), 0); !errors.Is(err, dbtest.ErrInjected) {
			t.Errorf("Collect = %v, want the injected failure", err)
		}
	})
	t.Run("the store will not say whether the blob is there", func(t *testing.T) {
		broken := files.New(storagetest.FailOn(t, blobs, "Stat"), meta)
		done, err := broken.Collect(t.Context(), 0)
		if !errors.Is(err, storagetest.ErrInjected) || done.Missing != 0 {
			t.Errorf("Collect = %+v, %v; want the injected failure and nothing called missing", done, err)
		}
	})
}
