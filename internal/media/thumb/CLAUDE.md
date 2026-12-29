# internal/media/thumb

Thumbnails, covers, and the pass that makes them ahead.

## Where they live

- **Thumbnails are blobs under `derived/<blobkey>/`, with no row and no cache
  of their own.** A third pluggable seam is what principle 3 forbids. The key
  carries its parent's, which is what makes them collectable: a derived
  object is garbage when its parent is. See the sweep in `internal/files`.
- **Sizes are a fixed ladder** (96, 300, 1200): the size is in the key.
- **`files.DerivedGeneration` is the generator's version** (#161): raising it
  changes the key and the sweep takes the old ones. It regenerates the whole
  library, paced by whoever browses, so "five per cent better" is not a
  reason. `TestTheGeneratorOutputHasNotMoved` digests the output.
- **Lazy on request, and ahead by a pass**; never in the upload path, where a
  client would wait on a decode per `PUT`.

## Decoding

- Go decodes JPEG, PNG, GIF; **ffmpeg decodes and scales what Go cannot, and
  nothing else** (#141): a rawvideo frame already reduced, and Go writes the
  JPEG. A frame whose height does not divide exactly is refused.
- **Both halves turn the picture upright** (#148): ffmpeg by the container's
  matrix, `reduceTo` by the EXIF tag after reducing.
- **A film's thumbnail needs only a window** (#149): the headers and first
  frames fetched into a sparse local file (2.1 MB on disk for a file claiming
  6.2). Matroska/WebM from the start, MP4 from the start plus `moov`
  wherever it is. No window, no picture, never a download. **The `moov`
  piece carries the atom's header** (`TestWindowIsEnoughForAFrame`).
- **The frame is chosen, not taken**: `thumbnail=5` after the scale, on one
  decoder thread (432 MB to 66 MB), **among keyframes** (`-skip_frame nokey`,
  #612: 5.5 s to 0.5 s for 12 s of 4K HEVC on one CPU). A page gets thirty
  seconds, the pass ahead two minutes.
- **The scaler is ours, `thumb.Scale`** (#530): x/image's Catmull-Rom to the
  bit, a row at a time (154 MB to 3 MB for a 12 MP photograph). A test
  compares the two pixel for pixel; x/image is a test dependency only.
- **Each size is reduced once per decode, and the 96 always from the 300**
  (#668).

## Bounding the work

- **One decode per CPU, 128 MiB each past a 128 MiB reserve** (`slots.go`).
  256 MB and one CPU is one slot.
- **The queue has a bottom and a deadline**: `decodeQueue` is four waiting
  per slot, ten seconds. Past either, `media.ErrBusy`, which the surfaces
  answer as `503` with `Retry-After` -- not `404`, which a browser never asks
  about again.
- **What cannot be made is remembered** (#338): a `cache-` note per blob,
  taken by the sweep after a week, so a build that gains a decoder un-refuses
  by itself. **Only a verdict is written**: a signal, a cancelled request, a
  store that stopped answering and a missing blob are not verdicts.
- **A decode that panics is a refusal of that file** (#659, `guarded`).

## The pass ahead (#341)

The indexer's second half, on its goroutine.

- **It loses to whoever is looking**: `Prepare` takes a decoder only when the
  counter in front of them is zero, and stands aside a minute when a request
  arrives. No second semaphore, no priority.
- Batches of eight, newest first by `sort_at`, photographs before films. A
  file just written gets its picture from the indexer's notice.
- **One decode, two sizes**: 96 and 300. 1200 stays lazy, and only for what a
  browser cannot open itself (#518).
- **One read of the store for everything made of a photograph** (#519):
  `thumb.Hold` reads it once, and every `thumb.Reader` (thumbnails, SigLIP at
  300, faces at 1,600) gets pixels from the same decode
  (`TestAPhotographIsReadOnce`). The row, not a HEAD, says a picture is
  wanted.
- **It writes a verdict for a file this build cannot read at all**, which a
  request does not: its queue is ordered and limited, and the file would head
  every batch.
- `STRATUS_THUMBS_AHEAD=off` turns it off; the lazy path still answers.

## Covers

`Thumbs.Cover` looks in the folder first, then the looked-up cover
(`internal/lookup`), then the tag: a picture inside a track is as often a
video's frame as the record's cover.
