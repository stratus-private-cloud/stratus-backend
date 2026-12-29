# internal/media

Three packages under one directory (#361): `media` extracts (probe, readers
over ranges, indexer, limits read off the machine), `thumb` makes pictures,
`stream` plays. **`thumb` and `stream` import `media` and not each other;
`media` knows neither.** `media.ErrBusy` is the one "at capacity" sentinel
all three share.

## FFmpeg is required

Both `ffprobe` and `ffmpeg` are looked up at startup and their absence is a
refusal to start: half a media library is worse. That is also what keeps
`thumb.CanThumbnail` a function of the name.

**We build both**, static, into the distroless image
(`build/ffprobe`, `build/ffmpeg`, published by `media-tools.yml`).

- **`ffprobe`, 2.4 MB.** Demuxers mirror `byExtension`, and a test holds the
  two together. Three decoders (flac, alac, aac) because it learns a lossless
  depth and an AAC profile by opening one (#207). `--enable-small` prints
  profiles as numbers; `profileName` maps them back. **A test fed a full
  ffprobe's output cannot see what this build lacks** (#197): the captured
  reports are this build's.
- **`ffmpeg`, 13.2 MB amd64.** Pictures only for what Go cannot decode (HEIC,
  a video frame); it decodes and scales and Go writes the JPEG. AV1 and
  camera raw are out on purpose. Audio out: AAC, FLAC, MP3, Opus. Video:
  `libx264`, `zscale`, `tonemap`. **So that binary is GPLv3**; Stratus runs
  it as a program and stays MIT, and `/licenses/NOTICE` in the image says
  where each pinned source is. It reads http and https; **anything pointing
  it at `https` passes `-tls_verify 1`**.
- Each recipe asserts what it built: ffmpeg's decodes a committed HEIC and
  transcodes a committed FLAC to every target.
- **`decodableByFFmpeg` mirrors the recipe's decoders** as `byExtension`
  mirrors the demuxers: an extension added on one side only breaks in
  production, not in the build.

## Reading without downloading

- **Nothing large is downloaded to be read** (#145): a file that states what
  it is near its head is read there over ranges; anything else is copied only
  under `MaxSpool`, 64 MB, and above that keeps its kind and a reason on the
  row.
- **An MP4 or QuickTime is read in place** (`mp4.go`, three ranged reads,
  #48), and a Matroska or WebM (`mkv.go`). They answer only for `.mp4`,
  `.m4v`, `.mov`, `.mp`, `.mkv`, `.webm`, and **never guess**: an unknown
  fourcc, a missing duration or a box that does not parse sends the file to
  ffprobe. A test compares the two paths wherever there is an ffprobe.
- **Stream facts are the exception** (#207, #50): profile, level, depth,
  frame rate, colour, Dolby Vision profile come from the codec's
  configuration record, and what is not stated is zero, meaning unknown
  (`TestInPlaceStreamFacts`).
- AVI, WMV and MPEG-TS over the spool limit get no duration: a partial file
  would give a wrong one.
- **An Ogg's tags are on the stream** (#349): the reader falls back to the
  audio stream's tags when the format states none, for audio only.
- **A cover is not a picture** (#395): a stream with
  `disposition.attached_pic` is skipped, and a "video" with sound and no
  other picture is a track.
- **A picture inside a track is read in Go** over ranges: FLAC PICTURE, ID3v2
  APIC, MP4 `covr`, Ogg `METADATA_BLOCK_PICTURE` (walked across pages).

`internal/sniff` decides what a file is from its first 512 bytes (#146); see
its own file.

## The indexer

- **What is pending is a query, not a queue**: a `LEFT JOIN` over file rows.
  Nothing is enqueued, a restart loses nothing, an import is picked up. It
  costs 82 ms on 100k rows, so it is not what runs every time.
- **A write says which file** (`IndexFile`); the watcher's channel never
  blocks a write, and **a dropped notice raises a second signal that brings
  the query forward**. The hourly `Ticker` is the safety net and the
  resolution of the retry clock.
- **A media row records the validator it was extracted from.**
- **A failure to understand bytes is a verdict; a failure to reach them is
  not** (#157): the second leaves a `retry_at`, an hour, flat. The row is
  written either way, or a deferred file would block the head of the queue.
  `storeReader` remembers what the store actually did, because extractors
  rephrase a failed read as "not my format"; a process ended by a signal is
  unreachable too.
- **"The object is not there" is a verdict on the file, unless it is the
  answer for the whole batch**, which is a database pointed at an empty
  bucket and is deferred whole.
- **A file that panics a reader is a verdict on that file** (#659,
  `Indexer.read`), not a loop restarted with the same file at its head.
- **`media.Version`** is how a change to extraction reaches rows already
  written. It does not regenerate pictures.
- The pictures, the vectors and the faces are this loop's second half, on
  the same goroutine, so the halves do not bid for one CPU. See `thumb`.

## Limits read off the machine (`slots.go`)

CPUs are `GOMAXPROCS`; memory is the cgroup's `memory.max` or `MemTotal`.
Everything bounded here derives from those and is logged at startup.
