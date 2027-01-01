# internal/web

The server-rendered UI: a convenience for when rclone or DAVx5 is overkill,
not the primary way to use Stratus. It consumes the same features the
protocol adapters do and **answers nothing in JSON for itself** (principle 2).

## Hard constraints

- **No JavaScript build step.** No npm, bundler or transpiler. A feature that
  needs one waits.
- **`html/template`, served from `//go:embed`.** Bootstrap 5.3.8 and htmx
  2.0.10 vendored byte for byte, checksums beside the embed, version in the
  asset path so the cache header can say `immutable`. Never a CDN: the UI must
  work with no route out. Costs 4 MB of binary (three of them
  `html/template`), which is why `scripts/smoke.sh` has a size budget.
- **No stylesheet of our own beyond one font.** `static/stratus/stratus.css`
  is an `@font-face` and `.sym`: the marks are codepoints of `stratus-app`'s
  Material Symbols subset, copied byte for byte (stratus-app#195), so a kind
  looks the same in both. The font file is named by the first eight hex of its
  SHA-256 (`TestTheSymbolsFontIsNamedByItsBytes`, `TestEveryMarkIsInTheFont`).
  Anything Bootstrap's utilities cannot express is a conversation first.
- **Default to a plain form and a full page.** htmx only where the page also
  works without it and the fragment is the same URL answering a piece of the
  same HTML: the listing's next page (#138), the info dialog (#249), the
  status numbers, the music player bar (#212).
- **Every script gets a paragraph or it is a form.** All degrade by
  construction -- without JavaScript the page is what it was before:

  | file | why it cannot be markup |
  |---|---|
  | `copy.js` | share first (`navigator.share`, #619), copy second; the button ships `d-none` |
  | `play.js` + hls.js 1.7.3 (light, vendored) | Chrome and Firefox play no HLS (#50) |
  | `dialog.js` | `<dialog>` is modal only through `showModal()` (#249) |
  | `register.js` | a service worker cannot be declared (#129) |
  | `media.js` | Media Session has no markup form (#618) |
  | `select.js` | select-all over the rows loaded (#295) |
  | `passkey.js` | fills a form field with the browser's answer and submits (#532) |

## Language

- **The English sentence is the key** (#738, `i18n/`): a template says
  `{{t "Settings saved."}}`, Go says `tr(r, "…")`, and `i18n/es.json` maps
  the sentence to its own. No names to invent, a page still reads as what it
  draws, and a sentence nobody translated shows in English. Stdlib only:
  `x/text` would be the first dependency taken for the UI's words.
- **`TestEverySentenceIsInEveryLanguage` reads the sentences out of the
  source** -- the literal after `t`, `th`, `tn`, `tr(r,` and `trn(r,`, and the
  settings' own words from `internal/config` -- so one has to be a literal
  there, every catalogue has to hold every one with the same verbs, and a
  catalogue holds nothing the source stopped saying. Rewording English
  therefore fails the test until the translation follows.
- **A set of templates per language**, parsed at start: a template's functions
  are bound when it is parsed. `th` is for a sentence with markup in it and
  escapes everything but what `a`, `code` and `b` made.
- **The language is decided once per request** (`localized`):
  `STRATUS_LANGUAGE` when it names one, else `Accept-Language`, else English,
  and then the page says `Vary: Accept-Language`.
- **A date in words goes through `dated`**: the layout is a sentence, so a
  language orders it (`2 de January de 2006`), and the month and day names
  are replaced after `time.Format`, which only knows English.
- **A script's words are attributes the page sets** (`data-show`,
  `data-copied`), and a script finds a button by `data-media`, never by its
  label.
- Not translated: what a protocol answers, the log, and an error's own text
  where a page shows one (a sweep's, a backup's, the import folder's).
- **The worker's bytes carry the language**, a constant nothing reads, so a
  change of language installs it again and the offline page it keeps is in
  the new one (`TestTheWorkerIsInstalledAgainWhenTheLanguageChanges`). The
  manifest is `max-age=3600`, so an installed app's shortcuts follow within
  the hour.

## Content policy

Pages are served under `default-src 'none'` with `style-src 'self'`,
`script-src 'self'`, `connect-src 'self'`, `font-src 'self'`,
`manifest-src 'self'`; `media-src 'self'` on library pages and
`media-src 'self' blob:` on the player.

**Every bug this policy causes has one shape: the markup is right, the server
is happy, and the browser quietly does less.** So each directive that matters
has an assertion (`scripts/smoke.sh` for `connect-src` and `manifest-src`).

- `connect-src` is the whole price of htmx: its `hx-get` is an XHR.
  `'unsafe-eval'` is not needed, since the `htmx-config` meta turns eval off.
- No `'unsafe-inline'` means **every `style` attribute is dropped silently**.
  Sizes go in `width`/`height` attributes; the progress bar is `<progress>`.
  `TestNoTemplateWritesAnInlineStyle` guards it. This is also why Bootstrap's
  modal is unusable (it writes `display:block` inline) and `.modal-dialog`
  cannot size a `<dialog>` (#254, `TestTheDialogIsSizedByItself`).
- **A file is served `inline` under its own policy** (`filePolicy` in
  `files.go`): CSP `sandbox` on everything except images, video, audio, plain
  text and PDF (Chrome will not render a sandboxed PDF). SVG is sandboxed, and
  so is a file with no recorded type. An uploaded page would otherwise run as
  the owner, since `script-src 'self'` is satisfied by an uploaded `.js`.
- BREACH does not apply to the compression in `internal/app`: no page carries
  a secret. The day a form grows a token, it does.

## Authentication and gates

- **The session is signed, not stored** (`internal/auth`): user and expiry
  under an HMAC derived from the credentials. No state, and a password change
  revokes every session; signing out only clears the cookie. The window
  **slides fourteen days from the last use, re-signed once a day** (#334), by
  the UI's gate only. A copied cookie in use lives until the password changes.
- **A passkey is the second way in** (#532, `go-webauthn/webauthn`, 2.2 MB).
  Same session. Relying party is the request's host, kept with each passkey;
  challenges in memory, taken once; failures count against the login throttle;
  adding one asks for the password again.
- **Read-only is which gate a route goes through.** `readable` takes a
  session, Basic or a share link and wraps the reads; `signedIn` takes a
  session or Basic and wraps the writes. A new writing route is safe by
  default.
- **`signedIn` tells a browser from a client by `Sec-Fetch-Mode`** (#279): a
  navigation gets `303` to `/login`, anything else the `401` challenge. The
  `401` body carries a meta refresh and a link to the login page, a floor for
  a browser that sent no such header.
- **The session opens every protocol surface and Basic opens the UI** (#234),
  so a page calls `/rest/scrobble` instead of growing an endpoint. On those
  surfaces the cookie counts only with `Sec-Fetch-Site` `same-origin` or
  `none`, because OpenSubsonic changes state over `GET`. Basic follows the
  same rule, except that no header means a client.
- **CSRF is `SameSite=Lax` plus `http.CrossOriginProtection`, wired inside
  this package** so a caller cannot forget it. No synchroniser token.
- **Every `POST` is read whole, up to 1 MiB, before its handler** (#662);
  past that is `413`. The upload and the share target are the two named
  exceptions, told apart by the pattern the mux matched.
- **Post/redirect/get is one middleware** (#501, `prg.go`): a drawn answer to
  a navigated form is held and replaced by a `303` to `?flash=<id>`. Fifteen
  minutes, thirty-two per session, in memory. Tests go through `submit`.

## Share links

**A share link is the ordinary `/files/` URL with `?k=` on it** (#169). It
authorises `GET` and `HEAD` and nothing else; a `PROPFIND` carrying one is
asked for a password.

- The signature is checked against **the path requested**, and a subtree
  match is on `path + "/"` (or `album` opens `album2`).
- Every link a shared page emits carries the token, thumbnails included.
- A refused link is `403`, not a redirect.
- A shared page shows no owner, no Sign out, and breadcrumbs from the share.
- **`?zip` on a folder is the folder as one stored, streamed zip** (#683),
  inside `browse` and so behind `readable`. A file failing after the first
  byte aborts the connection (`http.ErrAbortHandler`) rather than closing a
  short archive.
- **The key is the server's** (#661): thirty-two random bytes in a settings
  row (`STRATUS_SHARE_SECRET`), so a link is no oracle for the password, and
  it travels with the backup. The app reads it as the WebDAV property
  `share-key` on `/`, only when named. `k1` is refused.

The format is shared with `stratus-app`; `TestShareFormat` pins a key and a
token its tests assert too:

    key     = HMAC-SHA256(key: secret, msg: "stratus share link v2\x00" + username + "\x00" + password)
    share-key = b64url(key)
    payload = "k2" "." b64url(owner) "." b64url(path) "." ("f" | "d") "." unix-expiry-or-0
    token   = payload "." b64url(HMAC-SHA256(key: key, msg: payload))

`f` is one file, `d` a path and everything under it, expiry `0` is none.

## Files

- **One URL per directory and the same one per file** under `/files/`, which
  is also the WebDAV collection (split by method in `internal/app`).
- **A listing is a hundred rows and a keyset cursor**, never `OFFSET`. The
  cursor is the last row, in the URL, with a letter for which group
  (directories first) it had reached.
- **Ordering is the query's** (#251): `sort` and `order` in the URL, the
  `stratus_list` cookie only a default (unsigned, never written on a share
  link). Directories stay first, which makes `is_dir` an equality and lets one
  index serve both directions. Page 900 of 100k files: 44 ms with the
  spelled-out `OR`, 0.78 ms with a row comparison. Details in `internal/db`.
- **Bytes go out through `http.ServeContent`**, so ranges and conditionals
  are the stdlib's.
- **An upload streams part by part** (`r.MultipartReader`, size `-1`) and
  **replaces**, as a `PUT` does. The filename is reduced to its last element.
- **A new folder posts to `/folders/<parent>`**: two forms, two endpoints.
- **Rename and delete are pages that ask** (GET asks, POST does). A rename is
  one path element, never a move.
- **Several at once is the listing's checkboxes** (#295, #684):
  `/delete-selected/` and `/move-selected/`, each name its own `Remove` or
  `Move`, so its own line in the trash. Moving never uses `MoveOver`.
- **A square with no picture draws a mark under it** (#324): the glyph is the
  first child and the picture the second, so a thumbnail that never arrives
  leaves the mark. **A picture over a mark carries `alt=""`**
  (`TestThePictureOverTheMarkIsDecorative`), or a failed image draws a broken
  icon on top. Which rows are pictures is `media.IsImage`/`IsVideo`, by name.
- **A page stops offering a thumbnail that was refused** (#341), from the
  batched `MediaStates`, believed for a week.
- **A track's row draws its folder's cover**, found once per page by
  `folderCover` over `db.Files.FilesNamed` (#568).
- **Details are `/info/<path>`** (#249), fetched lazily into one dialog.
  Unknown fields are dropped, stale extractor versions are labelled, facts
  for a validator that no longer matches are not shown.

## Trash

- **A page of deletions, not files** (`/trash/`): one line per `Remove`.
  Two sections (#276): deletions come back, blobs the sweep could not account
  for do not, so they get no restore button.
- `/destroy/<batch>` and `/restore/<batch>` live beside `/delete/`, because
  everything under `/trash/` is a name somebody deleted (and the WebDAV
  collection, #323). Restore is a form with no question and redirects to
  where the tree landed. `/empty-trash` is `files.DestroyAllTrashed`.
- A GET of a deleted file under `/trash/` is its bytes; of a deleted folder,
  a redirect to the list.

## Libraries

- **Photos at `/photos/`, videos at `/videos/`** (#211, #279, #215): one
  handler over `internal/timeline`, newest first by `media.sort_at`, grouped
  by month in UTC. `?view` on a photograph is its page; a video's page is the
  player. Every video is in the library and none in the gallery. A search
  tile goes through `/photos/?file=<path>`.
- **Music at `/music/`** (#212): artists, albums, an album page. Names are
  `internal/music`'s, a tag escaped per segment. The cover is `?cover=<px>`;
  a `404` is normal for half a library.
- **The player bar is htmx and no script of ours**: the `<audio autoplay>`
  swaps in the next bar on `ended` (`?track=<n>`), and a hidden span calls
  `scrobble` (`TestAPlayFromTheWebUICounts`). iOS will not start the next
  element by itself (#617).
- **A film a browser cannot take plays as HLS** at the file's own URL
  (`?hls=`). The `<video>` has two sources, playlist first, so Safari needs no
  script; `play.js` must leave alone an element that took one. **What the
  element points at is signed for a day** (#305), since a cast receiver sends
  no cookie; where that cannot be true `play.js` sets
  `disableRemotePlayback`. No cast button of our own.
- **A film's poster is its thumbnail and its subtitles the file beside it**
  (#689): `<stem>.vtt` or `.srt` by exact name (`files.Named`), served as
  WebVTT at the film's own URL with `?subs`, because that is the one path the
  film's signature names. SubRip is converted per request, 1 MiB at most, and
  what is not UTF-8 is read as Windows-1252 from a table of our own. No
  script. `TestSubtitlesBesideAFilmAreServedAsWebVTT`.
- **A track is transcoded at its own URL** (#433): `?format=`, `maxBitRate`,
  `estimateContentLength`, decided by `stream.Decide`. What could be done and
  cannot right now is `503`, not the original.

## Search

`/search?q=` is a GET form (#259), `signedIn` only: a share link to one
folder does not authorise a search of the library.

- Five buckets from `db.Finder` under three headings (#262); each pages on
  its own, and "more" narrows the page to that bucket (`in=`, one `after`).
- **Events, contacts and people are matched in Go** (#449, #526) over what
  the services list, twenty each, no cursor. **Decoded once per sync token**
  (#667, `summaries`): a thousand contacts with photographs were 150-225 ms
  per search.
- The semantic bucket is the one ranked part.

## Calendar and contacts pages

- **A month at the calendar's own address** (#111), no script, drawn in the
  server's zone `TZ`. The grid is rows of seven `.col`, not a table.
  Instances come from `calendar.Occurrences`.
- **An event is three forms under `/event/`** (#444). The posted form is
  compared with the stored event drawn as a form and **only what differs is
  written**; the ETag is the precondition. A new time is UTC unless the event
  already has a `TZID` Go can load. One occurrence is `?instance=` (#445):
  an override or an `EXDATE`, in the form the series' `DTSTART` is written
  in. A rule is `FREQ` and at most `UNTIL`. **A series with exceptions
  refuses a new start or rule.**
- **An address book is a list at its own address** (#423). **A contact is
  three forms under `/contact/`** (#442), edited onto the stored vCard the
  same way, saved through `contacts.Service.Put` with the ETag. New contacts
  are vCard 3.0. A `tel:` link is built from digits and a leading plus.
- **`/connect` hands a phone to what already syncs** (#485): a
  `.mobileconfig` and a `davx5://` link, **no password in either**.

## Status and settings

- **`/status` reports and does not drive**: no button starts or hurries
  anything. Indexed, pending, unreadable; pictures made (#341); the machine,
  read from `/proc`; the last sweep; the trash and what is unaccounted for.
  Calendars and address books are on the full page only, not the fragment.
- **`/settings` is one form, all or nothing** (#397): an empty field is the
  default, a setting the environment fixes is drawn disabled. The password is
  shown as twelve asterisks with no name. `TZ` is a list read from the
  machine's zone database.

## Installable

- **`/manifest.webmanifest` and `/sw.js` answer in front of the session**
  (#129): a browser fetches both without credentials. The manifest is a
  handler because every address in it carries the build.
- **The worker caches only while it installs** and answers `/offline`
  (`TestTheWorkerCachesOnlyWhileItInstalls`): an installable shell, not an
  offline library. **It never re-issues a navigation**
  (`TestTheWorkerDoesNotReissueNavigations`): Firefox drops `Sec-Fetch-Mode`
  on a re-fetch, and `signedIn` reads it. What it precaches is written by
  `sw.go`.
- **`share_target` posts to `/share-target`** (#312), `upload`'s twin: lands
  in `shared/<year>/<month>/`, never replaces. The browser sends the session
  with it (measured on a phone).
- `display_override` is `tabbed`, `standalone`, `window-controls-overlay`, in
  that order (#621, `TestWhatAnInstallerIsTold`). Android prefers the app
  (#620). Four shortcuts (#311). Screenshots are JPEG for the size budget.
- `/robots.txt` disallows everything and every page says `noindex`, for the
  one URL no login protects.
