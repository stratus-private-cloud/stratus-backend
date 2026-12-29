# internal/faces

Faces found and grouped into people, opt-in (#519). Biometric data: nothing
leaves the machine.

- **A third `thumb.Reader`**, so a photograph still costs one read of the
  store. YuNet finds faces in the decode fitted in its 640 square; each is
  aligned on SFace's five-point template in Go, sampled from the 1,600-pixel
  picture; SFace's 128 numbers are kept int8. Agrees with OpenCV's pipeline
  to a median cosine of 0.998 on LFW, once the picture is enlarged to the
  square as OpenCV does (0.957 without).
- A face's 160-pixel crop is a derived blob beside the thumbnails.
- **Grouping is a round of its own** (`Group`): when the pass finishes or
  every 256 new faces. A loose face joins the person whose **average** face
  is nearest at 0.5 or more; the rest link pair by pair at 0.55; three make a
  person. On LFW: 7 of 604 groups mixed, a stranger joined somebody once in
  250. It only fills `person_id IS NULL`, so a merge or a name made by hand
  is never undone.
- **A wrong face is taken out and kept out** (#525): `face_exclusions` holds
  a face and a person it is not. A table, because it can happen twice; a
  merge carries them over.
- **Off means deleted**: `faces.Forget` runs whenever the loop finds the
  switch off, startup included, and takes pictures, faces, scans, people and
  names.
- **A person is one path segment** (`faces.Names`): the name when unique,
  name and id when shared, `Person <id>` unnamed. `faces.Tree` is what the
  WebDAV mount, SFTP and the pages all resolve through. `?cover` on a
  person's address is their picture; its ETag names the face.
