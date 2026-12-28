# internal/sniff

What a file is, read from its first 512 bytes (#146): a MIME type and a
`db.Kind`, or nothing, which sends the question back to the name. A leaf
package, because the stored type, the extractor's kind and the blob key's
prefix all need the same answer.

- **ISOBMFF is told apart by the brand after `ftyp`**: HEIC, AVIF, MP4,
  QuickTime, M4A.
- **MPEG-TS has no header**: a sync byte every 188 bytes is the signature,
  which is why the window is 512 and `.ts` can be TypeScript.
- **It refuses rather than guesses**: an unknown brand, an ASF that could be
  either, noise the stdlib would call text.
- The listing's offer of a thumbnail is still `thumb.CanThumbnail` over the
  name: a page cannot read five hundred files.
