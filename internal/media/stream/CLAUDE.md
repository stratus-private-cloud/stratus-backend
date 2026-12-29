# internal/media/stream

What plays: the transcode decision, the loopback ffmpeg reads from, HLS (#50).

## Audio

- **`stream.Decide` decides and nothing else does.** File facts in, request
  in, a `Plan` out: the original whenever it satisfies the request,
  `format=raw` always, and never more than the file has (no higher bitrate,
  no lossless from lossy). OpenSubsonic's `stream`, its `transcoding`
  extension (`DecideFor`) and the web's `?format=` all call it.
- Where the extension's specification leaves room it does what Navidrome
  does. `transcodeParams` is the Plan written out, **unsigned**;
  `PlanFromParams` refuses what the decision could not have produced.
- **ffmpeg reads the blob over HTTP from `127.0.0.1`** (`stream.Loopback`): a
  pipe cannot seek and an m4a with `moov` last cannot be read from one. One
  file per token, alive as long as the transcode, loopback only,
  `-protocol_whitelist http,tcp`.
- **A transcode cannot be ranged**: `Accept-Ranges: none`, `timeOffset` seeks
  (`-ss` before `-i`), `estimateContentLength` cuts the body to the length
  announced. An MP4 target is fragmented.
- **Four at once per CPU, 32 MiB each.** When every slot is taken Subsonic's
  `stream` sends the original, since its errors are XML no player reads; the
  web's `?format=` answers `503`.

## Video: HLS

- **Remuxed and never re-encoded by default**: the picture is copied into
  MPEG-TS and only sound a television will not decode becomes stereo AAC.
  `RemuxFor` takes H.264 and HEVC.
- **Every segment is its own ffmpeg and there is no session.** The VOD
  playlist is written whole from the container's keyframe index
  (`media/keyframes.go`), and a segment's name carries everything needed to
  make it. Three things make segments meet exactly
  (`TestSegmentsAreContiguous`): a segment ends on a **frame count**; the
  seek is **aimed past the keyframe** by up to 150 ms; **every segment is
  offset by the same ten seconds**. TS, because a TS segment stands alone.
- **A picture a player cannot decode is also offered re-encoded**
  (`stream.Encoder`, 1080p 8-bit H.264): `index.m3u8` becomes a master over
  `copy.m3u8` and `h264.m3u8`, and the player picks. Six-second segments,
  kept as `cache-` derived blobs for a week. HDR is tone-mapped, with colour
  declared by `setparams`; Dolby Vision profile 5 is not offered.
  `STRATUS_VIDEO_TRANSCODE` is auto: on from four CPUs.
- **Only what an ffmpeg that finished wrote is kept** (#660): the end of its
  output is an error unless the exit status agrees.
- **Served at the file's own URL**, `?hls=index.m3u8`, behind the file's
  gate. The playlist writes a share link's signature onto every segment, and
  both carry `Access-Control-Allow-Origin: *`, which a Chromecast requires.
