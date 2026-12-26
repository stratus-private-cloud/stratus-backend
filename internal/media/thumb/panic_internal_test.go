package thumb

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// What this file is about: a file that panics a decoder, or a reader handed
// its picture, is that file's problem and nobody else's (#659). The pass's
// loop used to be the only recover, and it started again with the same
// photograph at the head of the queue.

// tripping panics when it is read, which is what a decoder does over bytes it
// was not written for.
type tripping struct{}

func (tripping) Read([]byte) (int, error)       { panic("index out of range") }
func (tripping) Seek(int64, int) (int64, error) { return 0, nil }

// clumsy is a reader that panics over every picture.
type clumsy struct{}

func (clumsy) Wants(context.Context, db.File) (bool, error)     { return true, nil }
func (clumsy) Size() int                                        { return GridSize }
func (clumsy) Read(context.Context, db.File, image.Image) error { panic("nil map") }

func photograph(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, gradientImage(40, 40), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAFileThatPanicsTheDecoderIsRefused(t *testing.T) {
	t.Parallel()
	th, service, blobs := thumbs(t)
	f := write(t, service, "photos/trips.jpg", photograph(t), "image/jpeg")

	state, err := th.PrepareFrom(t.Context(), f, tripping{})
	if err != nil || state != db.ThumbRefused {
		t.Fatalf("PrepareFrom = %v, %v, want the file refused", state, err)
	}
	if _, err := blobs.Stat(t.Context(), verdictKey(f.BlobKey)); err != nil {
		t.Errorf("the refusal was not written down: %v", err)
	}
}

func TestAReaderThatPanicsCostsNobodyTheirThumbnail(t *testing.T) {
	t.Parallel()
	th, service, _ := thumbs(t)
	th.Also(clumsy{})
	f := write(t, service, "photos/fine.jpg", photograph(t), "image/jpeg")

	if state, err := th.Prepare(t.Context(), f); err != nil || state != db.ThumbMade {
		t.Fatalf("Prepare = %v, %v, want the pictures made", state, err)
	}
}

func TestAPanicLookingAtAPictureIsNotAVerdictOnIt(t *testing.T) {
	t.Parallel()
	th, service, _ := thumbs(t)
	f := write(t, service, "photos/fine.jpg", photograph(t), "image/jpeg")

	err := th.Look(t.Context(), f, GridSize, func(image.Image) error { panic("nil map") })
	if err == nil || errors.Is(err, ErrNoThumbnail) {
		t.Fatalf("Look = %v, want the reader's failure and not the file's", err)
	}
}
