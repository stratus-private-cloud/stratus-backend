# Stratus backend

The server: one Go binary, one container, no sidecars.

The principles this obeys, the protocol surface it has to answer and the working
agreements it is held to are one level up, in the workspace repo's `CLAUDE.md`.
Claude Code reads both. What is here is the backend's own half, in the repo whose
code it describes.

## Web UI

A small server-rendered UI, built up feature by feature: log in, browse and
download files, the calendar and the contacts.

- **Post/redirect/get is one middleware, not a rule every handler keeps**
  (#501, `prg.go`). A handler answers a form as it always did -- redirect
  when it worked, draw a page when it did not or when the page is the result,
  as a share's link is -- and a form a browser submitted (`Sec-Fetch-Mode:
  navigate`, behind a session, or the login) has a drawn answer held, kept
  and replaced by a `303` to its own path with `?flash=<id>`, which the GET
  answers from memory with the status it was drawn with. That is what let a
  form with its problems marked survive the redirect without each form
  learning to carry its values through one. Kept fifteen minutes, thirty-two
  at most, per session; a restart forgets them, and the address then answers
  as it would without the parameter. htmx and Basic clients are not
  navigations and get the page itself, and tests follow the redirect through
  `submit`, so a test of a form still reads the page the browser shows.

- **The calendar is a month at the calendar's own address**
  (#111): `/calendars/<owner>/<calendar>/?month=YYYY-MM` is the page, and the
  same address is the CalDAV collection, split by method in the composition
  root like the others -- with the one difference that a `GET` of an object
  stays CalDAV's, because a client fetches an `.ics` that way and there is no
  page for one event. No script: the month moves by links. **The grid is rows
  of seven `.col`, not a table**, because a table sizes its columns by what is
  in them and Bootstrap has no utility for a fixed layout, while seven `.col`
  are equal by construction; a phone gets the same month as a list of the
  days with something on them, both rendered and the breakpoint choosing.
  **Times are in the server's zone, `TZ`**: a page with no script cannot ask
  the browser for its own, and a month drawn in two zones would disagree with
  itself. The instances are `calendar.Occurrences`, which is `Expand` read
  back, so the page and a client asking for `expand` see the same ones.

  **An event is written by three forms under `/event/`** (#444), the
  contacts' twins below and by the same rules: the form is compared with the
  stored event drawn as a form and only what differs is written, so an alarm,
  the attendees and an `X-` property survive and a form saved untouched
  writes nothing; the ETag is the precondition. A change bumps `SEQUENCE`
  and moves `DTSTAMP` and `LAST-MODIFIED`, which is how a client tells which
  copy is newer. **A time is written in UTC unless the event already had a
  `TZID` Go can load**, because naming a zone for a new event means writing a
  `VTIMEZONE`, which is a table of rules to keep; a moved event keeps its zone
  and its `VTIMEZONE`. A repeating event is edited as a series -- its rule and
  its moved instances stay, and it cannot switch between all day and timed,
  since `UNTIL`, `EXDATE` and `RECURRENCE-ID` have to share `DTSTART`'s type.

  **One occurrence is the same form at `?instance=`** (#445), the
  `RECURRENCE-ID` `Expand` gave it, which `calendar.Occurrence` now carries
  so the month can link it. Saving writes an override -- the client's own if
  there is one, or the series copied, alarms included, with its rule taken
  off -- and deleting is an `EXDATE` on the series, both **in the form the
  series' `DTSTART` is written in**: a date, a time in its `TZID`, UTC or
  floating, since that is how a client pairs an override with its
  occurrence. An `?instance=` the series does not produce is a 404 rather
  than an override of nothing (`calendar.Occurs`). **A rule is `FREQ` and at
  most `UNTIL`**, `UNTIL` the end of the chosen day as a date, floating or
  UTC as RFC 5545 requires beside `DTSTART`; one with more in it is shown in
  words and never rewritten, and taking a rule away is not offered.
  **A series with exceptions refuses a new start or a new rule**, as it
  refuses switching between all day and timed: an override and an `EXDATE`
  name an occurrence by when it was, so either change leaves them naming
  nothing, and a moved occurrence shows twice. Carrying them along was
  weighed -- shifting each in its own zone's wall clock -- and left to the
  clients that already do it. It is a convenience for the cases where
reaching for rclone or DAVx5 is overkill, not the primary way to use Stratus.
- **An address book is a list at its own address** (#423), the
  calendar's twin: `/contacts/<owner>/<book>/` is the page and the CardDAV
  collection, split by `collectionOrBrowser` in the composition root -- the
  one function both prefixes go through now -- with a contact's address the
  vCard for a GET too. By name under a letter, the same list on every width,
  no script. **A number is a `tel:` link only when it is written like one**:
  html/template refuses the scheme, so the URL is built from the digits and a
  leading plus alone, and anything else in the field leaves it text. The
  photograph is not drawn: it lives inside the vCard, and serving it is a
  data: URI the policy refuses or an address of its own.

  **A contact is written by three forms under `/contact/`** (#442) -- new,
  edit, delete -- and not at its own address, which is CardDAV's for every
  method. **An edit is made to the stored vCard, not rebuilt from the form**:
  the posted form is compared with the same card drawn as a form, and only
  what differs is written, onto the field it came from, so a photograph, an
  `X-` property, a group label and the `PREF` on a number survive and a form
  saved untouched stores the same bytes. The display name follows N unless it
  was something of its own. The form carries the ETag and the save is
  `contacts.Service.Put` with it as the precondition, so a phone's change in
  between is a 409 that keeps what was typed rather than a lost write. A new
  contact is vCard 3.0 under a random UUID, since iOS reads 4.0 worst. A form
  with no script grows by posting itself back: the "add another" buttons
  re-render with one more row and save nothing, and a hidden save button
  comes first so that Enter saves.
- **A phone is set up from `/connect`, by handing it to what already syncs**
  (#485): a `.mobileconfig` with a CalDAV and a CardDAV account for iOS and
  macOS, and a `davx5://<user>@<host>/` link for Android -- DAVx5 registers
  that scheme as browsable and opens its login on it, `caldav://` for a
  server over plain http. Neither is a client of ours, so principle 2 is
  shortened rather than bent. **No password in either**: iOS asks as the
  profile installs, and a link or a file holding it would be a credential in
  the page or in Downloads. The profile is unsigned, so iOS calls it
  unverified, and its identifiers are derived from the host and the user so
  installing it again replaces the accounts. Both are built from the request,
  as a share link is. The link is a `template.URL` because html/template
  turns a scheme it does not know into `#ZgotmplZ`.

Hard constraints, in the same spirit as the rest of the project:

- **No JavaScript build step.** No npm, no bundler, no transpiler, no
  `node_modules`. If a feature needs a build to work, the feature waits.
- **`html/template` from the stdlib**, served from `//go:embed`.
- **Bootstrap for CSS, vendored and embedded** -- never from a CDN. A self-hosted
  cloud must work with no outbound network, and an embedded asset also keeps the
  CSP tight.
- **No hand-written stylesheet beyond one font.** Bootstrap's utility classes
  cover the layout we need. If something genuinely cannot be expressed with
  them, that is a conversation, not a new `.css` file that grows forever.

  **That conversation has been had once, for the marks**:
  `static/stratus/stratus.css` is an `@font-face` and a `.sym` class and
  nothing else, because the marks -- a file's kind, the actions on it, Details
  among them, and the search button -- are characters of `stratus-app`'s Material
  Symbols subset -- its `ui/symbols/MaterialSymbols.ttf` copied byte for byte
  -- so a kind looks the same in the app and in a browser, takes the theme's
  colour, and does not change with whoever drew the platform's emoji, which is
  why the app dropped them too (stratus-app#195). Codepoints rather than
  ligatures, because the subset carries no layout tables. The font is named by
  the first eight hex of its SHA-256, since the stylesheet cannot put the
  build's query on the URL it asks for and the cache header says immutable;
  `TestTheSymbolsFontIsNamedByItsBytes` fails on a copy that kept the old
  name, and `TestEveryMarkIsInTheFont` on a codepoint the app's subset does
  not have. `font-src 'self'` is the directive it costs.
- **A square with no picture in it draws a mark, and the mark is a layer
  rather than an alternative** (#324). Nothing in markup can say "if this
  image fails", and the only thing that can is a script -- so the glyph is the
  first child of the `.ratio` box and the picture is the second, Bootstrap
  stacks both over the whole square, and a thumbnail that arrives covers the
  glyph while one that never arrives leaves it showing. That one answer covers
  all three cases a grid has: a file this build cannot decode, one it refused
  and wrote down (#338), and one it refused with `503` because it was busy --
  which is the half of #321 that made a photo grid worse to look at. It also
  makes a scrolling grid draw marks waiting for pictures instead of grey holes.

  **The listing's little box is the same thing a size down**, since it has the
  same three cases and had the same blank: a row that is a photograph or a
  film draws the mark under its thumbnail, and every other row draws a symbol
  for its kind -- a folder, a PDF, an archive, a note -- inside an `<svg>` of
  the same 32, since a `div` could only be held at that size by a style
  attribute.
  **A track's note is under its folder's cover**: the cover file's own row
  thumbnail, found once per page by `folderCover` -- asked of the whole folder
  by the names a cover goes by (`db.Files.FilesNamed`, #568), because the cover
  need not be on the page and reading a folder of ten thousand tracks on every
  page was the alternative, and only when the page holds a track -- so a folder
  of tracks is one picture fetched once. A cover inside
  the tags is the album pages' and not the listing's: it is a ranged read per
  row. The glyph carries `width` and
  `height` attributes for it -- there is no `.ratio` there to take a size
  from, and `style-src 'self'` drops a style attribute -- and they are
  attributes rather than classes because `.ratio > *` has to win over them in
  the grids, which is the one contest a presentational attribute reliably
  loses. Which rows those are is `media.IsImage` and `media.IsVideo`, the
  name's answer and not the index's: a hundred rows cannot wait to be read.

  **And a page stops offering what has been tried and refused** (#341). The
  mark is what the square draws either way, so the request that would answer
  `404` buys nothing -- and now there is something to read in batch, since a
  page already asks `MediaStates` about its rows for the "waiting" badge. It
  is believed for a week, the one the pass and the sweep both give a verdict:
  a page that stopped offering for ever would be the reason nothing ever
  tried again after an upgrade that can read the format.

  **Which is why a picture over one of them carries `alt=""`.** An image that
  fails with an empty alt is decorative and a browser draws nothing for it,
  while one with alt text draws the text and a broken-image icon on top of the
  mark. The music pages had relied on that since they were written -- half a
  library has no cover and the square is simply empty -- and the tiles had
  not, which is why the gallery was the page that looked broken. The name a
  reader needs is text inside the link instead, so improving the alt is the
  one edit that would quietly bring the broken grid back and
  `TestThePictureOverTheMarkIsDecorative` is what fails when somebody does.

  The photograph's shape is the shortcut icon's own, from `brand/` in the
  workspace repo, inline per tile rather than an asset: three paths,
  `currentColor` for any theme, and a hundred identical copies of them is
  nothing once the response is compressed (#178). A film and a track are
  `movie` and `music_note` in the same symbol `<svg>` the listing uses for
  every other kind, its `viewBox` scaling it with a grid's square.
- **One script of our own, and this is the conversation about it.** The share
  page hands back a URL to send somebody, and copying it by hand out of a text
  field is the kind of small misery that makes a feature feel unfinished. There
  is no way to avoid script: the policy below is `script-src 'self'` with no
  `'unsafe-inline'`, so not even an `onclick` attribute would run, which is why
  `internal/web/static/stratus/copy.js` is a file rather than three characters
  in the markup.

  **It shares first and copies second** (#619): where the browser has
  `navigator.share` the button is Share and opens the system's sheet, with
  the file's name as the title, and copying is what is left for a browser
  without one or a sheet that would not open. Closing the sheet is an answer
  and copies nothing.

  Fifty lines, no build, no library. **It degrades by construction**: the
  button ships with `d-none` and the script is what removes it, so a browser
  with no JavaScript shows the field alone, which is what the page was before.
  Its URL carries the build version as a query, since it has no version of its
  own and the `immutable` header has to stay true.

  This is not permission for more. The next feature that wants script gets the
  same paragraph written about it, or it gets a form.
- **The third script is the one that opens a dialog, and this is its paragraph**
  (#249). A file's details are a modal, and there is no declarative way to open
  one: `<dialog>` becomes modal from `showModal()` and from nothing else.
  Bootstrap's own modal was the obvious alternative and is not usable here --
  it shows a box by writing `display: block` into a style attribute on the
  element and padding onto `<body>`, and `style-src 'self'` drops both, so it
  would open something the browser never displays. That is the same policy
  `TestNoTemplateWritesAnInlineStyle` exists to keep, and relaxing it for a
  dialog would have bought a wider hole than the script costs.

  Ten lines, in `internal/web/static/stratus/dialog.js`, and **it degrades by
  construction** like the other two: the button is a link to a page that renders
  the same facts, htmx is what turns that into a fetch, and with no JavaScript
  neither runs and the link is followed.

  The dialog needs no stylesheet either, but it took a second release to lay out
  (#254). A `<dialog>` is shrink-to-fit, so its width has to be given to it or
  the content takes it -- a long name made the box wider than the screen. It is
  `w-100` and then the container-and-column every other page here uses.
  Bootstrap's `.modal-dialog` is not usable for it, which is what shipped first:
  its cap is `max-width:var(--bs-modal-width)` and that variable is declared on
  `.modal`, so outside one it is invalid and caps nothing, and the
  `pointer-events:none` it also sets is re-enabled by `.modal-content` and not
  by a `.card` -- so the close button was dead as well as off the edge.
  `TestTheDialogIsSizedByItself` is there so it stays that way.
- **The second script is the film player's, and this is its paragraph** (#50).
  A film a browser cannot take as it is -- Matroska, AC-3 sound -- plays as the
  HLS the server remuxes it into, and Chrome and Firefox do not play HLS
  without help. Safari does, natively, off the element's first source, and the
  scripts it is served do nothing at all. The help is
  **hls.js 1.7.3**, the light build, vendored and embedded like htmx and
  checked against the copy in the npm tarball, and
  `internal/web/static/stratus/play.js`, which is twenty lines that hand it
  the playlist.

  **What the element points at is signed** (#305). A cast or AirPlay button
  hands the receiver whatever `currentSrc` is, and a receiver fetches by
  itself with no cookie to send, so an unsigned address is a film that plays
  here and a login page on the television. The player mints a share link for
  the film it is showing when the page arrived without one -- a day, because
  it has to outlast a sitting rather than a request, and a playlist whose
  segments stop being fetchable halfway is a film that stops. What it signs is
  the file's own `/files/` address even on a page in the video library, since
  a signature names a path and that is the only path there is a token for --
  which is where the playlist has always pointed from both pages. The link
  beside the player is for a person with a session and stays unsigned.

  **Where that cannot be true the button is turned off instead.** A browser
  that took neither source is one hls.js will drive through a MediaSource,
  which is not an address at all, and until then it has fallen back to the
  very container the film was remuxed out of because a receiver will not play
  it. `play.js` sets `disableRemotePlayback` there, so what a browser offers
  is either right or not offered. **A cast button of our own was decided
  against** (#305): the browser's is enough, and a film that needs HLS is
  cast from `stratus-app` instead.

  What keeps it on the right side of the line is the same as the first: **it
  degrades by construction.** The player is a `<video>` with two sources, the
  playlist and the file, and whichever the browser can play it plays with no
  script -- the page was a download link before and is at worst that now.
  **Offering the playlist as a source is what moved Safari out of the script**
  entirely: it used to be `play.js` that set the src, so a Matroska film there
  needed JavaScript to play at all and now does not. Nothing else changed
  hands, because every other browser skips that source by its type without
  fetching it, and `play.js` must leave alone the element that took it -- an
  hls.js attached over a film that is already playing would replace it with a
  MediaSource. The two scripts are on the player page
  only, and only for a film that needs HLS: an MP4 a browser plays gets a video
  element and nothing else. The page's policy grows `media-src 'self' blob:`,
  there alone -- `blob:` for the MediaSource hls.js feeds -- and hls.js is
  started with its worker off, so the policy needs no `worker-src`. It
  answers nothing in JSON and adds no endpoint: HLS is a protocol every player
  already speaks, served at the file's own URL (see Tech decisions).

  **A track is transcoded at its own URL the same way** (#433):
  `?format=` with `maxBitRate` and `estimateContentLength`, OpenSubsonic's
  names and `stream.Decide`'s decision, so the two surfaces cannot disagree
  about what a request gets. It is what `stratus-app` casts to a renderer
  that lists no Opus, behind the same gate and so the same signature as
  `?hls=`. What cannot be done answers the original, which the
  `Content-Type` tells apart; what could be done and cannot right now is a
  `503`, not the original Subsonic falls back to -- that fallback exists
  because a player does not read Subsonic's XML errors, and here the client
  asked for another format because the original is no use to it. Its headers
  and its estimate are `stream.Plan`'s, which is where they moved from
  `internal/subsonic` once a second adapter needed them; `web.Video` became
  `web.Playback` for the same reason.
- **A web app manifest and a service worker, which together make it installable** (#129). `/manifest.webmanifest`
  is a handler rather than a file, because every address in it carries the
  build: the icons and the screenshots sit under the same immutable cache
  header as the scripts with no version in their paths.

  **It answers in front of the session, and it has to.** A browser fetches a
  manifest with credentials omitted unless the link element says
  `crossorigin="use-credentials"`, so behind the login it would get the
  redirect to `/login` and end up with no manifest at all -- the same shape of
  silent failure the content policy keeps producing. There is nothing in it to
  protect, and the same goes for what it names, which is why those are under
  `/static/` with the rest of what a page is made of. The policy grew
  `manifest-src 'self'` for it, and `scripts/smoke.sh` asserts that directive
  the way it asserts `connect-src`.

  **It is JSON and it is not an API**: the format is the W3C's and the client
  is the browser, which is the standing `robots.txt` has.

  On iOS none of it is what puts the icon on a home screen -- Safari reads no
  manifest for that, which is what the `apple-touch-icon` in the layout is for.

  **The worker is served from the root, `/sw.js`, and that is not a detail**:
  a worker controls the directory it was served from, so one under
  `/static/stratus/` would control nothing worth controlling. It is answered in
  front of the session like the manifest -- a worker that got the redirect to
  `/login` would fail to register -- and under `no-cache`, because a browser
  decides there is a new version by comparing the bytes.

  **What it precaches is written by the handler rather than by the file.**
  Those addresses are the ones the layout links and `web.go` is where they are
  spelled; a second copy of them in JavaScript is the drift this project keeps
  tests for everywhere else. So `sw.go` writes the version and the list as two
  constants in front of the script, which also means the bytes change when the
  build does and a browser re-registers without being asked.

  **It caches nothing that needs a session, and that is the rule rather than a
  preference.** The worker writes to the cache while it installs and never
  again, so a listing cannot be left behind for whoever opens the browser next
  -- what it answers offline is `/offline`, a page of its own saying the server
  cannot be reached, and the precached shell that draws it. That is the scope
  #129 argued for: an installable shell and an offline page, **not** an offline
  library, which would need the listing as data and would be the private JSON
  API principle 2 forbids. `TestTheWorkerCachesOnlyWhileItInstalls` is a grep
  over the file, like the inline-style one, because what makes it true is a
  property of twenty lines of JavaScript and not of any handler.

  **A navigation is waited for, never re-issued.** The worker intercepts one
  only to answer `/offline` when the network cannot, and the obvious way to do
  that -- `fetch(event.request)` and a `.catch` -- makes a second request out
  of the first and loses what only the browser can put on it. Firefox drops
  `Sec-Fetch-Mode` on the way through, which is the header `signedIn` reads to
  tell a browser from a WebDAV client at the same URL, so a signed-out
  navigation through the worker was answered with the Basic challenge instead
  of the login page -- in a normal window and not in a private one, which is
  the shape of every bug this file will ever cause. Navigation preload is the
  mechanism for exactly this: the browser issues the navigation itself and the
  worker awaits `event.preloadResponse`, with the old `fetch` left behind it
  for anything that does not have it. `TestTheWorkerDoesNotReissueNavigations`
  is the grep, because what went wrong was a property of five lines of
  JavaScript and nothing on the server could see it.

  **And the share sheet is a door into the tree** (#312): `share_target` points
  at `POST /share-target`, which is `upload`'s twin. It invents no API --
  `share_target` is a manifest member and what it describes is the same
  multipart the UI's own form sends -- and it is a route of its own rather than
  a flag on the upload because all three of its differences answer the same
  fact, that a share carries no destination: it lands under
  `shared/<year>/<month>/`, it never replaces (`files.FreeName`, the import
  folder's rule), and a share with no filename is named for the moment it
  arrived. Then it redirects to the folder with `?added=` exactly as an upload
  does, so **the page somebody lands on is the answer to where it went**, with
  the file's row on it and the rename that row has always had: no page was
  designed for this feature at all.

  **Whether a browser sends the session with that POST was the open question,
  and it was measured on a phone: it does.** A share is same-site as far as the
  browser is concerned, so `SameSite=Lax` does not strip the cookie and
  `CrossOriginProtection` takes it -- which means no service worker re-posting
  it same-origin, and nothing exempted from the CSRF defence. The reason that
  is written down rather than simply working is that it was the fork the whole
  feature hung on, and the answer is a browser's behaviour rather than
  anything this server controls. What iOS does is not this: Safari supports no
  share target at all, and that door is `stratus-app`'s (stratus-app#128).

  **The icons are one picture, and not the app's.** `brand/app-icon-web.svg`
  is `stratus-app`'s icon inverted -- the favicon's blue on a pale square
  rather than white on the gradient -- because both installed on one phone
  were two identical icons on one launcher. It is full bleed with the mark
  inside Android's 66% safe circle, so both sizes are declared
  `any maskable` rather than carrying a second, padded drawing for launchers
  that mask. The apple-touch-icon is the same picture at 180.

  **And it prefers the app on Android** (#620): `related_applications`
  names `stratus-app` on Play and `prefer_related_applications` is true, so
  Chrome on Android offers that listing where it would have offered to
  install these pages. On a phone the app is what backs up, which is what a
  personal cloud is judged on, and it has its own share target
  (stratus-app#128) -- so what the phone gives up is this one's, and that was
  the trade. Only Chrome on Android reads it; a desktop installs as before.
  `getInstalledRelatedApps` stays out of reach on purpose: it needs the app to
  name every origin it trusts, and each server here is its own. The same
  listing is a card on `/connect`.

  **The rest of what it declares is what an installer reads**: the language and
  its direction, an orientation of `any` because a file browser reads both ways
  round, the categories a store would file this under, and a `launch_handler`
  of `navigate-existing` so that a second launch -- or a share arriving while
  the app is open -- goes to the window that is already there.

  **`display_override` is the one with an argument behind it, and the argument
  is the order.** A browser takes the first mode it supports. **`tabbed` is
  first** (#621), and that conversation was had: its tab strip is the
  browser's to draw, so the page is laid out exactly as in `standalone`, which
  comes next and is what every browser without tabs gets -- only Chrome has
  them, on ChromeOS and behind a flag on a desktop. What it buys is a track
  playing in one tab while another browses, since leaving the music library
  stops the bar. `tab_strip` opens `/files/` in a new tab and pins no home
  tab, because the root redirects and a home tab scoped to it would push every
  link out into a tab of its own. `launch_handler` stays `navigate-existing`,
  so a launch reuses the tab it lands in rather than adding one.
  `window-controls-overlay` is behind both, declared rather than used:
  honouring it would mean reading `env(titlebar-area-*)` from a stylesheet,
  because the overlay hands the title bar's strip to the page and the
  right-hand end of that strip is exactly where this bar keeps its menus --
  and a stylesheet of our own is the constraint at the top of this section.
  Moving it forward is a layout change and a conversation, not a line in a
  manifest, and `TestWhatAnInstallerIsTold` fails if somebody does it without
  one.

  **And it names the four libraries as shortcuts** (#311) -- the bar's own
  Gallery menu said a second time where a launcher can read it, which is a
  long press on the icon on Android and a right click on it on a desktop.
  Four, because four is what Android shows. A test follows each one, because a
  shortcut to an address that moved is the failure nobody sees.

  **Each carries a glyph of its own**, drawn in `brand/` beside the app icon
  and rasterised the same way: the same pale square, the mark behind at 12%
  and a folder, a photograph, a play triangle or a note in its blue in front.
  One size, 192, since everything draws them smaller -- which is also the
  known cost of putting the mark behind the glyph, because at the forty pixels
  a launcher menu gives them it reads as texture rather than as a mark. That
  was weighed against a corner badge and against no mark at all, and chosen.

  **The screenshots are JPEG, which is a decision about this binary.** A
  picture of a photo library is a photograph: the gallery one is 1.1 MB as a
  PNG and 151 KB here, and six of them as PNG would have moved the budget in
  `scripts/smoke.sh` on their own. They are taken against a seeded demo
  instance, so the photographs in them are the demo bundle's and CC0
  (`scripts/demo/CREDITS.md`) -- five photographs in five months are a column
  rather than a gallery, so the grid is twenty quarters of them with the EXIF
  stripped, uploaded to `Photos/Details/` so they share this month. Each is
  the viewport alone at 1280x800 and 412x915, scale 1, JPEG at 80.

- **The fourth script is the one that registers the worker, and this is its
  paragraph** (#129). Twelve lines in
  `internal/web/static/stratus/register.js`, because a manifest alone does not
  make a page installable and registration cannot be declared in markup. **It
  degrades by construction** like the other three: a browser with no JavaScript
  registers nothing and gets the server-rendered site every page here already
  is, which is also what a browser with no worker support gets.

- **The player bar has a script too, and this is its paragraph** (#618).
  A track playing in the bar was invisible to the system: no title on the
  lock screen or in Android's notification, and a headset's buttons or a
  keyboard's media keys could pause it but not skip it. The Media Session API
  is the only way to say what is playing and to answer next and previous, and
  it has no markup form. `internal/web/static/stratus/media.js`, thirty lines:
  the bar's `<audio>` carries the tags as `data-` attributes, and the script
  copies them into `navigator.mediaSession` on load and after every swap,
  with next and previous pressing the bar's own buttons -- so the queue stays
  the bar's URLs, and the last track offers no next because the button is not
  there. Play, pause and the position are the element's own.

  **It degrades by construction** like the others: without it the bar plays
  exactly as before. What it does not fix is iOS, where every track is a new
  element that may not start itself, so the lock screen shows the track and
  the queue still stops at its end (#617).

- **htmx only where it is genuinely required**, vendored and embedded like
  Bootstrap. Default to a plain form and a full page render. One page needs it
  so far: the file listing, which is paged by a cursor and extends itself as
  somebody scrolls (#138). What makes that acceptable rather than the thin end
  of a wedge is that the page works without it -- the row at the end of a page
  is a link to the next one, and htmx only turns that link into a swap -- and
  that the fragment it asks for is the same URL answering with a piece of the
  same HTML. A second endpoint, or one answering in JSON, would be the private
  API principle 2 forbids.

  **A file's details open in a dialog over the listing** (#249): the button is a
  link to `/info/<path>`, which answers with the whole page, and htmx turns the
  click into a swap of the same markup without the document around it. Lazily,
  and that is the decision: the row behind it is forty columns and a listing is
  a hundred rows, so a page that carried them would make every folder pay for
  what is almost never opened -- the only media query a listing makes is still
  the batched `MediaStates` behind the "waiting" badge. The dialog lands in one
  holder at the end of the page, so a second look replaces the first rather than
  stacking on it, and closing it is `<form method="dialog">`, which posts
  nowhere and needs nothing.

  **The music library uses it for a player bar** (#212): a track's title is
  a link to the file and an `hx-get` for the bar that plays it, at the foot of
  every library page. The bar's `<audio autoplay>` carries `hx-trigger="ended"`
  for the next bar, `?track=<n>` on the album's or the playlist's own address,
  so the queue is a URL and nothing on the server; a hidden span listens to the
  same event to call OpenSubsonic's own `scrobble`, authenticated by the
  session (#234). The next track is a new element starting itself, which is
  how it needs no `.play()` and therefore no script of ours -- and why iOS,
  which will not let one, gets one track at a time: that is a Subsonic
  client's job. Inside the library `<main>` is boosted and swapped on its own
  so the bar survives a click; a link out is an ordinary navigation and stops
  it, and every library page carries `media-src` because the document is
  whichever one was loaded first. The song id is written out in
  `internal/web/music.go` because adapters do not import each other, and
  `TestAPlayFromTheWebUICounts` in `internal/app` follows the page to the bar
  to the call to make sure the two agree.
- The UI authenticates with its own session cookie, and HTTP Basic as well.
  **The session is signed, not stored**: the value
  carries who it is for and when it expires, under an HMAC keyed by a derivation
  of the configured username and password. It lives in `internal/auth` beside
  the other two credential adapters, so the password does not leave that
  package.

  What that buys is no state and no migration, and a password change that
  revokes every session already issued. What it costs is the revocation in
  between: signing out clears the browser's cookie and there is nothing else to
  delete, so a copied cookie works until it expires. It expired on a hard
  seven-day ceiling at first, as the only bound a copied cookie had; that
  signed out a person using the UI daily on every seventh day, so the window
  **slides now, fourteen days from the last use and re-signed once a day**
  (#334), and it slides without a cap by decision -- a copied cookie in use
  lives until the password changes, which is the revocation that is actually
  reached for. The gate renews it, before the page writes a byte, and only the
  UI's own gate: `auth.Session` on the protocol surfaces reads the cookie and
  never sets one. A map in memory was the alternative: real revocation, at the
  price of a restart signing everybody out.

  **A passkey is the UI's second way in** (#532), with `go-webauthn/webauthn`
  doing the verifying -- 2.2 MB of binary on amd64, taken over a CBOR parser and
  signature checks of our own in front of the whole cloud. It issues the same
  session, so everything above holds for it too: removing a passkey revokes
  no session. The relying party is the request's host, kept with each
  passkey, rather than a variable naming the real one. A challenge is held in
  memory and taken once (principle 6), and the browser's answer is posted as
  a form field: `passkey.js` fills it and submits, and nothing answers in
  JSON. A failure counts against the same throttle as a password, and adding
  one asks for the password again, because a passkey made from a stolen
  cookie would outlive the password change that ends the cookie.
- **A share link is the ordinary URL with a signature on it, and that is the
  whole of the design** (#169). `internal/auth/share.go` is the fourth
  credential adapter beside the other three, derived from the same password with
  a context string of its own, so one password change revokes every link and
  every session together and neither value can be read as the other.

  It is not a surface. `/files/<path>` already streams a file's bytes through
  `http.ServeContent` -- ranges included, which is what casting turns on -- and
  renders a folder as HTML for the most universal client there is, so a link is
  that URL with `?k=` on the end and a browser is told nothing new. **A
  signature authorises a read and not a protocol**: the same URL answers
  WebDAV now (#279), and a link on it still opens what a person can read --
  `GET` and `HEAD` -- while a `PROPFIND` carrying one is simply not
  authenticated by it and is asked for a password like any other. A folder
  link opening onto a multistatus no receiver speaks was never the point.

  **Read-only is which gate the route goes through, not a check somebody
  remembers.** `readable` wraps the routes that read and accepts a
  session, Basic or a link; `signedIn` wraps the routes that write and accepts
  only a session or Basic. A new writing route is read-only-safe by default, because the wrong
  gate is the one that has to be chosen on purpose.

  Three details that are easy to get wrong and are all tested: the signature is
  checked against **the path the request asked for** rather than the one the
  token names, and a subtree match has to be on `path + "/"` or a link to
  `album` opens `album2`; every link a shared page emits carries the token, the
  thumbnails included, or the listing is a grid of broken images; and a link
  that was offered and refused is `403` rather than a redirect, because somebody
  sent a dead link needs to be told and a receiver needs a status code.

  **There is one address to present it at, which is what #279 settled.** The
  app speaks WebDAV and needs a URL a Chromecast can fetch -- a receiver gets
  the media itself and cannot send an `Authorization` header -- and it used to
  need a second gate on `/dav/` to get one. With the two surfaces on one URL
  the question is gone: `/files/<path>?k=` is the WebDAV address *and* the
  browser's, so `internal/dav/signed.go` was deleted rather than moved. The
  gate is `readable` in `internal/web`, which was always the one that verified
  a token, and the split by method is what keeps a link read-only: `GET` and
  `HEAD` go to it, and everything a write could be does not.

  The owner authorises the read and is not shown for it: a shared page carries
  no name, no Sign out and no way back to the share's own root -- the
  breadcrumbs start at the share, because a trail that climbed higher would
  offer a door the link does not open and one that stopped at the current
  folder would strand a visitor two levels down.

  **A folder's address with `?zip` is the folder as one file** (#683), in
  `browse` and so behind `readable`: no route of its own, which is what makes
  a subtree link download what it can read and nothing else. `archive/zip`,
  stored and streamed, walked a page of children at a time with one blob open
  -- so no `Content-Length` and no resume. **A file that fails after the
  first byte aborts the connection** (`http.ErrAbortHandler`) rather than
  closing the archive: a zip that opens and is short of a photograph is the
  failure nobody notices. The link carries `download`, so a browser does not
  navigate to an answer that may break.

  **The key is the server's, and a client that signs reads it** (#661). A
  token used to be a pure function of the credentials, which is how
  `stratus-app` got a URL a Chromecast can fetch without asking for one --
  and how anybody handed a link could test passwords against it at home, two
  HMACs a guess, past the login throttle: a link carries its payload and its
  signature, and nothing else went into the key. So the key is now keyed by
  thirty-two random bytes this server made, `STRATUS_SHARE_SECRET`, a row
  beside the settings as the SFTP host key is and for its reason -- it
  travels with the backup, so a restored server honours its links. The
  credentials stay in it, so a password change still revokes every link.
  Stretching the password was the alternative and only prices a guess.

  **The app reads the key as a property of the origin**: `share-key`, in the
  namespace `has-preview` is in, on `/` and only to a `PROPFIND` that names it
  -- it is a credential, so an allprop does not carry it. That is the
  extension principle 2 warns about, taken a third time on the same terms:
  against any other server the property is absent and the app offers no
  links, which is what it did there already. `k1` is refused; nothing was
  kept of it, since a link signed that way is the thing being closed.

  The format is shared across two repositories, so it is written down:

      key     = HMAC-SHA256(key: secret, msg: "stratus share link v2\x00" + username + "\x00" + password)
      share-key = b64url(key)
      payload = "k2" "." b64url(owner) "." b64url(path) "." ("f" | "d") "." unix-expiry-or-0
      token   = payload "." b64url(HMAC-SHA256(key: key, msg: payload))

  where `f` is one file and `d` is a path and everything under it, and the
  expiry is `0` for a link with none. The version is inside the signature, so
  a client minting an older shape is refused rather than misread.
  `TestShareFormat` pins a key and a token the app's tests assert too.

- CSRF is that cookie's `SameSite=Lax` plus `http.CrossOriginProtection` from
  the standard library, and it is wired **inside `internal/web`** rather than by
  the composition root, so a caller that forgot it would not lose the defence
  with nothing to show for it. No synchroniser token, so no new form can forget
  to carry one.
- **A form has a ceiling, wired in the same place** (#662): every `POST`
  is read whole, up to 1 MiB, before its handler sees it, and one past that is
  a `413`. It was nothing at all -- and the login reads its form before there
  is a session, so a multipart body cost anybody who asked 32 MB of memory and
  whatever else it weighed in `/tmp`. Read there rather than left to each
  handler because half of them use `PostFormValue`, which swallows the error:
  an oversized login would have been answered as a wrong password. **The two
  that carry a file are named, and everything else is bounded** -- the upload
  and the share target stream into the blob store -- so a new form cannot
  forget; they are told apart by the pattern the mux matched.
- **A page and a WebDAV collection at one URL** (#279): `/files/` is both, and
  the half that answers is chosen by the method in the composition root. What
  that cost the UI is one branch -- `signedIn` answers a challenge rather than
  the login page when the request is not a browser navigating. See the tech
  decision for the whole of it.
- **The session opens every protocol surface, and Basic opens the UI** (#234),
  so a page can call `/rest/scrobble` rather than grow an endpoint of its own.
  `auth.Session` wraps each surface in the composition root and puts the
  cookie's user on the request for whatever authenticates behind it.

  `CrossOriginProtection` does not cover it there: OpenSubsonic changes state
  over `GET`, and `SameSite=Lax` sends the cookie on a top-level navigation
  from any site. So on those surfaces the cookie counts only with
  `Sec-Fetch-Site` `same-origin` or `none`, and a browser that sends no such
  header is not believed -- nothing but a browser holds this cookie, and every
  maintained one sends it. Basic follows the same rule wherever it is taken,
  because a browser caches it and attaches it like a cookie, with one
  difference: no header means a client rather than a browser, and it is judged
  on its password. The UI's own pages keep taking the cookie from a
  cross-site link, since they only read over `GET` and a link to a folder
  should open it.
- Every page is served under `default-src 'none'`, which is what embedding the
  assets rather than linking a CDN is worth: `style-src 'self'`,
  `script-src 'self'` and `connect-src 'self'` are the whole policy, and the UI
  works on a network with no route out.

  That third directive is the entire price of htmx, and it is not the one that
  was expected: the listing's next page is an `hx-get`, which is an
  `XMLHttpRequest`, and under `default-src 'none'` the browser refuses it before
  htmx sees anything -- a failure with no server-side symptom at all, which is
  why `scripts/smoke.sh` asserts the directive rather than trusting it. What was
  expected, `'unsafe-eval'`, is not needed: every place htmx evaluates a string
  goes through its `maybeEval`, and the `htmx-config` meta element in the layout
  turns that off. A meta element and not a line of script, since the policy
  forbids that too.

  **The same trap caught us a second time, on `style-src`.** No `'unsafe-inline'`
  beside it means a browser drops every `style` attribute, silently and with
  nothing on the server to see -- and two templates were setting sizes that way.
  Bootstrap's progress bar takes its width from one, so a fully indexed library
  rendered as "100%" painted in a sliver a few characters wide, which is how it
  was finally noticed. The answer is not to widen the policy: a size belongs in
  a `width`/`height` attribute, and the bar is now the native `<progress>`
  element, which takes its value in one too. `TestNoTemplateWritesAnInlineStyle`
  is the guard, and it lives in this package because what makes it true is the
  directive fifty lines above it.

  This is the shape of every bug this policy will ever cause: the markup is
  right, the server is happy, and the browser quietly does less than was asked.
  Anything new that a directive could forbid gets an assertion the same day.
- **One URL per directory and the same one per file**, under `/files/`. A
  directory renders a page and a file hands over its bytes, because to somebody
  typing a URL they are the same thing.

  **A directory renders a hundred rows of itself and a cursor to the rest.**
  Not `LIMIT` with an `OFFSET`, which makes the database count past everything
  it skips and repeats or drops a row when somebody uploads into the folder
  mid-scroll: the cursor is the last row of the page before, and the query seeks
  straight to it. It is in the URL in the clear, because it is a path the
  browser already has -- with a letter in front of it saying which of the two
  groups the ordering had reached, since directories sort before files and a
  page boundary can fall between them.

  **Every file goes out `inline`, and what to do with it is the browser's
  decision.** What makes that safe is the policy it is opened under. This
  origin holds the session cookie, so an uploaded page opened here would run as
  the owner -- and the pages' policy does not stop it, because `script-src
  'self'` is satisfied by a `.js` uploaded beside the page. **CSP `sandbox`
  does**: the document gets an origin that matches nothing, and no scripts,
  forms or popups. It goes on everything except images, video, audio, plain
  text and PDF, and the exception exists for PDF, which Chrome refuses to render
  in a sandboxed document. SVG is an image and is sandboxed anyway, because it
  can carry a script, and so is a file with no recorded type, since
  `ServeContent` then works one out from the bytes. The list is `filePolicy` in
  `internal/web/files.go`, and it reads the same stored type the response is
  sent with under `nosniff`, so the browser cannot take the bytes for something
  the list never saw.

  **The policy is not the pages' one.** What the browser renders is a document
  it builds around the bytes -- an `<img>` or `<video>` pointing at the same
  URL, centred by inline styles -- and the pages' policy blocks those styles
  and, with no `media-src`, the video. The file policy allows media, images and
  inline styles and refuses every script.

  A viewer page of our own -- the file embedded in a template with the UI
  around it -- was weighed and is a separate feature, not a replacement: the
  file's own URL stays reachable and would need this policy regardless, and
  `<object>` would not have helped, since it loads a same-origin HTML page as
  the same origin and has no `sandbox` attribute.

  The bytes go out through `http.ServeContent` over the seeker `internal/files`
  returns, so ranges, conditional requests and a resumed download are the
  standard library's, not this package's.
- **An upload streams from the socket into the blob store**, part by part, using
  `r.MultipartReader` rather than `ParseMultipartForm` -- which would spool every
  file to a temporary one first. This is where somebody puts a 4 GB video, so the
  bytes are never on this machine twice, and the size a part does not declare is
  the `-1` `files.Write` already takes.

  It **replaces** what was at that name, because a `PUT` over WebDAV does, and
  one door behaving differently from the other is worse than the surprise. The
  filename is reduced to its last element before it is used -- a directory
  upload sends a relative path and an old browser a whole Windows one -- and
  what is left is refused by `files.Write` if it is still not a path.
- **A page at `/status` reports on the indexer**, because a library is read in
  the background and a first pass over one somebody has just pointed the server
  at takes hours. It counts what is indexed, what is waiting and what could not
  be read; the numbers are a fragment htmx refreshes, and the listing marks the
  rows nothing has looked at yet. It reports and does not drive: there is no
  button here that starts, stops or hurries the indexer, because a surface that
  could would be a surface that has to be protected from being pressed twice.

  **And the process and the machine**, in a section of their own in the same
  fragment: since when, on which engines, the data directory's free room --
  where the scratch files are, whatever the blob store is, and said once
  when the blobs share its disk -- the memory left of the cgroup's limit or
  the machine's, the CPUs, the load, the platform and the kernel, all read
  from `/proc` when the page asks. The collector's last pass is kept in
  memory and shown the same way: it is gone on a restart, which is the one
  moment it has nothing to report anyway.

  **And how much of it has a picture** (#341), which is a second pair of
  numbers rather than a second percentage: a file that was read and a file
  that can be drawn fail for different reasons, so a library of films nothing
  can decode must not hide behind a library that indexed perfectly. What
  counts as made is made by the generator running now, which is what somebody
  is watching when they raise `files.DerivedGeneration`. With
  `STRATUS_THUMBS_AHEAD` off the page says so where the numbers are, for the
  same reason it says indexing is off: a number that moves only when somebody
  browses otherwise reads as a pass that is stuck.

  **And each calendar and address book**, with what it holds and when it last
  changed, read through the same services the protocols use. On the full page
  and not in the fragment: it lists every object to count it, and nothing
  there moves while somebody watches. A listing that fails is logged and left
  out, like the lookup line, since it is not what the page is for.
- **An import folder is a feature package, `internal/incoming`** (#257): a
  directory on the machine's own disk whose contents are moved into the library
  through `files.Service.Write`, so an imported file is indistinguishable from
  one that arrived over WebDAV -- same row, same validator, same announcement to
  the indexer. It is scheduled from `internal/app` like the other two loops,
  because scheduling is lifecycle and a pass is the feature.

  Three decisions are its own. **A file is finished when two passes agree about
  its size**: there is nothing better available, since a writer holding a file
  open at a size it has reached looks exactly like one that has closed it, and
  fsnotify would say the same thing a minute louder while adding a dependency.
  **A taken name is renamed and never replaced** -- ` (2)` before the extension,
  the same rule `/photos/` uses -- because a `PUT` means "replace that" and a
  folder two machines drop files into does not. **A failure leaves the file on
  disk** and the pass carries on through the rest of the folder, so one
  unreadable file cannot hold up a directory; `/status` reports how many are
  waiting and what the last failure said, which is the only place a stuck file
  would otherwise be visible.

  `STRATUS_INCOMING_DIR` may not be inside `STRATUS_DATA_DIR`, and that is
  refused at startup: the disk blob store lives there, so the sweep would import
  what it had just stored, for ever.

- **`/robots.txt` disallows everything, and every page says `noindex`.** Two
  requests rather than a control, and the second is there for the crawler that
  read the first and came in anyway. What makes them worth having on a server
  that is mostly behind a login is the one URL that is not: a share link's only
  protection is that nobody else has it, and an indexer that found one would
  publish it. The file answers in front of the session, because a crawler has
  none and would otherwise be told to sign in before it could be told to leave.

- **A listing can be ordered, and that is the query's** (#251): the headings
  order a folder by name, size or mtime in either direction. Three links chose
  50, 100 or 500 rows too, until the rest of a folder loaded as it was
  scrolled to and a page became how much arrives at a time rather than how much
  can be seen; `listPageSize` is a hundred and nobody's choice. An ordering
  could not be done to a page after it arrived -- a page re-sorted in Go is sorted inside itself and wrong at
  every boundary -- so `ListFilesPage` grew a `db.FileOrder` and `db.Cursor`
  grew the sort value beside the path that breaks its ties.

  **Directories stay first, and that is what shapes the query.** It makes
  `is_dir` an equality rather than the first column of the `ORDER BY`, so a page
  is one statement per group -- two on the page that crosses the seam, one
  everywhere else -- and with `is_dir` pinned a single index serves a key in
  both directions, since scanning it backwards reverses the key and the path
  together and leaves the group where it was. Inside the `ORDER BY` it would
  have needed a descending twin per key, paid on every write.

  **Measured, like #211, and the measurement changed the code.** The schema
  carries `files_owner_parent_size` and `files_owner_parent_mtime` on SQLite
  and PostgreSQL; MySQL gets neither, because its `parent_path(500)` prefix means
  nothing after it can satisfy an `ORDER BY` and an index there would be written
  by every write and read by nothing. On a folder of a hundred thousand files,
  page 900 cost 44 ms with the spelled-out `OR` the old cursor used and 0.78 ms
  with a row comparison, `(size, path) > (?, ?)` -- the same thing the photo
  timeline found, and the reason the two drivers that can seek use the row form
  while MySQL keeps the expanded one it cannot optimise either way.

  **The URL is the state and the cookie is only a default.** `sort` and
  `order` are query parameters, so an arranged folder is a link somebody can be
  sent, and `stratus_list` supplies them only when the URL does not. It is a
  preference and not an authority, so it is unsigned, has no `HttpOnly` to earn,
  is written only when the URL expressed an opinion, and is never written for a
  request that arrived on a share link -- a visitor's browser is not the owner's.
  A value outside the closed set is a 400. `rows` is passed over rather than
  refused, so a link or a cookie from when it meant something still opens the
  folder.

- **The search box is a GET form, which is the first one here** (#259). It
  submits to `/search?q=`, so a search is a URL somebody can send and not a
  request per keystroke, and `form-action 'self'` already allowed it. The
  navbar had to be rearranged for it: the links used to live inside the
  sign-out form, and a form does not nest.

  **Each bucket of a result pages on its own, and the "more" link narrows the
  page to that bucket** -- `?q=…&in=files&after=…`. Two cursors in one URL was
  the alternative and is the one nobody can read, and it is also why one
  `after` is enough: a page carrying a cursor is a page narrowed to one bucket,
  so the parameter is read in that bucket's shape -- a path for the three made
  of files, a name or a name under a name for the two made of tags, each half
  escaped so that an album called `AC/DC Live` is not read as two. The files
  bucket is the listing's own `rows` template, which moved to `rows.html` so
  two pages can parse it rather than two pages keeping a copy; it brings the
  info dialog with it, so the page carries a `#file-dialog` of its own.

  **Five buckets under three headings** (#262): Files, Music -- artists,
  albums and then tracks -- and Photos. The heading is what says "nothing",
  not the bucket, because five lines of it around one answer reads as a page
  that failed rather than as a page with an answer on it. An artist and an
  album are a line each and not a cover: fifty covers is fifty thumbnails to
  generate for a page somebody reads once. And the template asks
  `{{if .Shows "artists"}}` rather than chaining `ne`, because five negations
  is five chances to spell one wrong.

  One thing the narrowing took away, and it is the right trade: a track whose
  tags nothing has read has no title, so the music bucket cannot find it and
  the files bucket does, by its name. Inventing a title out of the path would
  have put the same row in two buckets.

  It is `signedIn` and not `readable`, and that is deliberate rather than
  incidental: there is no `{path...}` in this route for a share's signature to
  be checked against, and a link to one folder does not authorise a search
  across somebody's whole library.


  **Events and contacts are two more buckets, matched in Go** (#449). Every
  object the calendar and contact services list is decoded and its words
  compared, rather than indexed by each engine: a personal calendar is
  hundreds of objects, which is the size CalDAV's query by date already loads
  whole, and an index would be a migration and a tokeniser per engine for a
  few milliseconds. What it promises is `db.Finder`'s -- whole words, several
  as a phrase, case ignored -- plus accents, which only Go is comparing here.
  No cursor: the page shows twenty of each and the page narrowed to one shows
  all, since every one was read to find the first. A repeating event is its
  master component, once.

  **Decoded once per sync token, not once per request** (#667). The search,
  the contacts list and `/status` each read and parsed every object -- and a
  vCard carries its photograph, so a thousand contacts with one were 150 to
  225 ms of decoding for a search for a filename. `summaries` keeps what the
  pages show of a collection, without the vCard, beside the token it was
  decoded at; every write to a collection moves its token, so a kept one is
  right until the next. In memory (principle 6): a restart pays once. The
  month page is not on it, since it expands recurrence over the whole object.

  **People are a third, the same way** (#526): everybody named at
  `/people/`, matched by name with the same words, shown above the rest and
  only when there is somebody -- faces are opt-in, and nobody unnamed, since
  "Person 3" is a placeholder. Twenty and a link to the rest, as the other
  two.
- **What the indexer found is a page of its own, `/info/<path>`** (#249): the
  file row's half -- type, size, modified, validator -- and the extracted half
  by kind, each field dropped when it is unknown rather than printed as a zero,
  since an unknown bitrate and a bitrate of nothing are the same column and must
  not be the same line. Three things it will not do: show facts whose validator
  no longer matches the file, because those describe bytes that are gone; hide
  facts from an older extractor, which describe the bytes that are there and are
  labelled stale instead; and promise another attempt at a file whose failure
  was a verdict on the file rather than on our reach (#157). It reads
  `MediaByFile`, which the port already had -- this page added nothing to it.

- **Photos are at `/photos/` and videos at `/videos/`, read from the index and
  not the tree** (#211, #279, #215): every image, screenshots included, newest
  first by the camera's date and grouped by month, with a viewer that links the
  photos either side. The two are the same tree over the same column with a
  different kind in it -- one handler, one mount, one `internal/timeline` over
  `db.Captures`, whose rows are captures rather than photographs because half
  of them are films (#292) --
  and a video's page is the player #50 built rather than the viewer, at the
  video's own address. **Every video is in the library and none in the
  gallery**, which is #215's open decision taken by the first option it
  listed: no duration threshold, no folder convention, no rule to get wrong. The
  same addresses the WebDAV mount answers for, split by method in the
  composition root -- `/photos/2024/` is a year, `/photos/2024/06/` a month, a
  photograph's own URL is its bytes and that URL with `?view` is the page about
  it. The names in those addresses come from `internal/timeline`, shared with the
  mount, because a link that guessed which `IMG_0001.JPG` it meant would 404
  against the collection behind it. A search result is a file and has no date
  to build an address from, so its tiles go through `/photos/?file=<path>`,
  which resolves one when one is clicked rather than a hundred to draw a grid.
  Paged by a keyset cursor
  like the listing, with htmx extending it and a plain link without it; a
  fragment is told the month the page before it ended in, so a month split
  across two pages is headed once, while a whole page always heads its first.

  **The order is a column, `media.sort_at`, and it was measured**: the camera's
  date, or the file's arrival for an image with none. The two halves live in
  different tables, and ordering by an expression across both is one no index
  serves -- 677 ms a page over a hundred thousand photos, against 1.7 ms with
  the column and an index on `(kind, sort_at, file_id)`, and 1.6 ms at page 900.
  PutMedia writes it. Two more details
  that were each measured: the cursor is a row comparison, `(sort_at, file_id)
  < (?, ?)`, because the spelled-out `OR` only seeks on the time and walks a
  tie -- a burst of photos sharing one second -- from its top; and the months
  are found by one seek per month rather than a `GROUP BY`, 6 ms against half a
  second. MySQL does not range-optimise a row comparison, so it gets the
  expanded form with a bound the index can use.

  The EXIF date carries no zone and the reader keeps the camera's clock as if
  it were UTC, so a month is taken in UTC and New Year's Eve stays in December.
- **Music has a library at `/music/`, read from the tags** (#212, #279), and
  the same addresses are a WebDAV collection: a track's own URL is its bytes,
  an album's is the page, and `?cover=<px>` on it is the picture. The names are
  `internal/music`'s, shared with the mount. Details below: artists,
  their albums, and an album with an `<audio preload="none">` per track over
  the file's own `/files/` URL, so ranges are `ServeContent`'s. Built over
  `db.Music` with one `AnnotationsOf` per page, like the Subsonic adapter, and
  showing stars, ratings and plays without setting them. Tags are path
  segments, escaped one each, so AC/DC is one step down. The album page's
  policy adds `media-src 'self'` there alone. The cover is
  `/music/<artist>/<album>/cover`, the same folder-then-first-track rule as
  `getCoverArt` through `thumb.Service.Cover`; a 404 is the normal answer for
  half a library, and the page draws the empty square around it.

  **An album artist has one spelling, whatever the case of its tags**: an
  artist is a `GROUP BY`, so "RJD2" and "Rjd2" were two of them on a real
  library. `PutMedia` gives a track the spelling most tracks already carry,
  matched on the Go-folded `search_album_artist`, and migration 0012 did the
  same to the rows already written. Only the grouping column changes; the
  track's own artist stays as tagged. "&" against "And" and a collaboration
  with no album artist tag are still separate artists.

  **That lookup has an index of its own** (#664, migration 0018): `(kind,
  search_album_artist, album_artist)`. Nothing served it, so every `PutMedia`
  of a track read every audio row and a first pass grew with the square of
  the library. On fifty thousand tracks a `PutMedia` went from 68 ms to 1.9
  on SQLite, 20.5 to 2.6 on PostgreSQL and 112 to 5 on MySQL -- what the
  write costs without the query, to within half a millisecond -- and the pass
  from 27m50s, 9m47s and 50m39s to 2m10s, 2m24s and 5m40s. MySQL's is on
  prefixes, so it finds the rows and does not cover them.
- **Renaming and deleting are pages, not buttons in the row.** Each is a GET
  that asks and a POST that does: a rename needs a name typed into something,
  and a delete takes a folder with everything in it. The page stays now that
  there is a trash behind it (#274) -- what changed is its answer, from "this
  cannot be undone" to how long you have to change your mind. It also keeps the
  listing from carrying two forms per row.

  **Several at once is the listing's checkboxes** (#295), posted to
  `/delete-selected/<folder>` twice -- the question and then, with `confirm`,
  the answer, both POST because five hundred names do not fit in a URL. Each
  name is a `Remove` of its own and so a line of its own in the trash. One
  deletion for the lot was weighed and refused: it is a batch with several
  roots, and `Restore`, the page and `internal/trash` all read a batch's root
  as its shortest path with everything else under it. The boxes join the form
  by `form=`, since a form cannot hold the rows' own and htmx appends rows
  later; select-all is `select.js` and ticks only what has loaded.

  **Moving is the same boxes at `/move-selected/<folder>`** (#684), a second
  button on the one form by `formaction`. The question is where to, a typed
  path that must already be a folder, and each name is a `Move` of its own:
  one whose name is taken there, or a folder into itself, stays and is said,
  and the rest goes. Never `MoveOver` -- that is a save, and this is filing. No
  folder picker, which would be a page with state.

  **`/empty-trash` destroys every deletion at once**, the reader's and the
  unaccounted, by `files.DestroyAllTrashed`: a `DestroyTrashed` per deletion,
  so #658's guarantees are each one's. Not under `/destroy/`, where it would
  be a deletion that happened to be called that.

  **Two kinds of row and two sections** (#276). A deletion has a path and
  comes back; a blob the sweep could not account for has only a key, so it
  cannot, and the page says that by not drawing the button rather than by
  drawing a dead one. `/status` separates the two numbers for the same
  reason: what you deleted is a decision, and what the server cannot explain
  is a symptom.

  Destroying is two calls and not a lookup, which is the policy written out:
  a signed-in person may destroy what they deleted and what belongs to
  nobody, and nothing else. That is the scope that will keep one person out
  of another's trash when there is more than one of them.

  **The trash is a page of deletions, not of files** (`/trash/`). Deleting a
  folder of a thousand photographs is one accident, and a thousand rows is not
  a way to find it again: one line per `Remove`, named by the folder that was
  deleted -- which is the shortest path in the batch, since "holiday" sorts
  before "holiday/sunset.jpg" -- with what it held and a button that destroys
  it now. That button has a page of its own, and it is the one place here
  where "this cannot be undone" is still true.

  **It is in the menu now, and it is a collection** (#323). It used to be
  reachable only from the page that asks before deleting and the line on
  `/status` that counts what it holds, which are the two moments the question
  comes up for whoever just deleted something -- and nothing at all for the
  other reader the trash has, since the sweep parks what it cannot account for
  there and on the one real migration that was 1358 objects. So there is a
  **Trash** entry under the user's own name beside Status, which is a line of
  template, and the page's own address is a read-only WebDAV collection beside
  `/photos/` and the rest, split by method like they are. That is what moved
  the page from `/trash` to `/trash/`: a list at one and a collection at the
  other is the mux redirecting `/trash` onto `/trash/` and the browser half
  there redirecting back, which is a loop rather than two addresses.

  **The naming rule is: what was deleted** -- `holiday` for a folder,
  `notes.txt` for a file -- which is the same name the page shows, so a
  deletion is as recognisable in Finder as it is there. Deleting `holiday`
  twice is two collections, and the **older keeps the plain name** while the
  newer is `holiday (2)` by `db.CopyName`: ordering the disambiguation oldest
  first is what makes a name stable, since deleting something today must not
  rename what you deleted last week under somebody who is looking at it. Only
  the top level is named here; inside a deletion the names are the files' own,
  as they were deleted. The rule lives in `internal/trash` because both halves
  generate it, for the reason `internal/timeline` exists.

  **The sweep's finds are not in it**, and nothing filters them out: a blob
  nobody can account for has `owner_id = ''` and no path, and this tree is
  always somebody's. There would be nothing to call one, which the page can
  say in a sentence and a collection cannot.

  **And it takes two writes now** (stratus-app#179): `MOVE` of a deletion to
  an address under `/files/` is `files.RestoreTo`, and `DELETE` of one is
  `DestroyTrashed` -- the page's two buttons as the verbs that already mean
  them, so the app restores without an API of ours and Finder could too. A
  deletion carries `deleted-from`, where it was taken from, which is what a
  client restores it to; it is not `source`, which names a file that is
  there. **A `MOVE` never replaces, whatever `Overwrite` says**: unlike
  Restore it does not land beside a taken name either, since the client chose
  the destination -- it is a `412` for the client to number around. Only a
  whole deletion, the one shape the port restores and destroys; inside one is
  `403` and still copied out. A destination anywhere else is RFC 4918's
  `502`, and none is checked against the `/files/` lock table, whose mount
  that is.

  **Its browser half serves the bytes**, like every generated mount's: a GET
  under `/trash/` is the file that was deleted, read from the blob the
  deletion never moved. That is what the collection is worth mounting for --
  one photograph copied out of an accident, instead of a thousand put back to
  get at one -- and it is still read-only, since a copy out is not a restore.
  A GET of a deleted *folder* redirects to the list: a deletion has no page of
  its own, and the page of deletions is the page for all of them.

  **That is what moved the two forms out of `/trash/`**, to `/destroy/<batch>`
  and `/restore/<batch>`, beside `/delete/` and `/rename/` where the UI's
  other verbs already live. Everything under `/trash/` is now a name somebody
  deleted, so a form sharing that space is one of the two answering wrongly --
  a file called `notes.txt` at the top of the trash and the page asking
  whether to destroy batch `notes.txt` are the same URL otherwise.

  **Restore is a form and not a page** (#275), unlike the two deletes beside
  it: putting something back is not the kind of mistake you cannot undo, so
  there is nothing to ask. It answers with a redirect to the folder the tree
  landed in rather than with a message about it, because when the name was
  taken the tree landed somewhere else and the folder is the answer to where.

  A rename is a rename, not a move: the field is reduced to one path element, so
  a typed path cannot quietly carry a file across the tree. A folder with
  anything in it cannot be renamed at all -- the metadata port refuses to move a
  directory that still has descendants, and the page says that rather than the
  generic "something is in the way", which would send somebody looking for a
  thing that is not there.
- **The settings page is one form and a plain POST** (#397), at `/settings`
  in the user menu. An empty field is the default it names, so going back to
  one is clearing it rather than a button per setting; a setting the
  environment fixes is drawn disabled with its value and not offered, since a
  field that took a value the environment then overrode would be the page
  lying. **All or nothing**: every posted value is read through
  `config.Setting.Apply` before any is stored, so a form with one mistake
  changes nothing and comes back with the mistake marked and what was typed
  kept. **The password is on it too, and only as a fact**: a password field,
  disabled, with no name and the same twelve asterisks whatever it is, so the
  page says where it is changed while neither its value nor its length is in
  the HTML. `STRATUS_INCOMING_DIR` is shown the same way above its interval,
  read-only but with its path, which is no secret. **`TZ` is a list read
  from the machine's own zone database** -- `$ZONEINFO`, then the directories
  `time` itself searches -- rather than one kept here, walked once at startup
  and filtered to what `time.LoadLocation` takes; with no database it is a
  text field, and a stored zone missing from the list is added to it, or the
  next save would quietly put the default back.
- **A new folder posts to `/folders/<parent>`**, not to the listing's own URL
  with a different body. Two forms on one page mean two endpoints: telling them
  apart by what happens to be in the body -- a file part or a text field --
  would be a piece of cleverness that is wrong once and then permanent.

## Configuration

Everything through environment variables, readable from a `.env` file. No config
file format, no flags beyond `-version` and `-healthcheck`.

Each pluggable seam is **one DSN**, where the scheme selects the driver. This is
principle 3 expressed as configuration:

```
STRATUS_DB_DSN       sqlite:///data/stratus.db
                     postgres://user:pass@host:5432/stratus?sslmode=require

STRATUS_STORAGE_DSN  file:///data/blobs
                     s3://KEY:SECRET@s3.eu-west-1.amazonaws.com/bucket?region=eu-west-1
```

Credentials:

```
STRATUS_USERNAME
STRATUS_PASSWORD        held as configured, not hashed
```

**The database is backed up into the blob store** (#398), under
`files.BackupPrefix`, every `STRATUS_BACKUP_INTERVAL` and at startup when
the newest copy is older than that -- the clock is the newest backup's, read
from the store, so a server restarted daily on a daily interval still backs
up. **The format is a SQLite database with this schema whatever the engine**,
which makes SQLite's own `VACUUM INTO` the whole of the first phase: a
consistent copy while writes go on, restored by putting the file in place,
and an old one migrated by the startup that opens it. `db.Backuper` is
optional like `MigrationLocker`, and PostgreSQL and MySQL do not have it yet
(#425 -- writing the same file from them, and `stratus restore`).

**A backup is a file in the tree, and its key is still not a file's.** It is
filed in `STRATUS_BACKUP_DIR` under `/files/` with a row like any other, so it
is listed and fetched over every surface the tree has; the settings page draws
that setting with `/files/` in front of the field, which is what
`config.Setting.Under` is for. But the blob is written at
`files.BackupPrefix` + its time and the row points at it, as `Adopt` points
rows at keys it did not choose: a backup is for the day the database is gone,
and with no rows left a `newBlobKey` is a random name in a dated folder. The
rotation destroys rather than trashes, since it is policy and not an accident.
The sweep still skips the prefix, because a database put back from a backup
has no row for the ones taken after it, and `AdoptBackups` files every
unclaimed one at the next start -- what is in the trash counts as claimed, so
a backup somebody deleted is not brought back. A store holding only backups is
a fresh install, not the empty-index case. The folder a backup makes gets
`files.BackupReadme` beside it, an ordinary file written once, at that
moment, so one somebody deleted is not written back every day.

**Most settings can also be stored, and the environment still wins** (#397).
`config.Settings` is the list of the ones that can change while the server
runs -- the intervals, the trash, the indexer's switches, music lookup, video
transcoding, the calendar page's zone and the log level -- each with its
default and its parser, and `config.Load` reads the environment through that
same list, so a value the web UI would store is one the environment would have
taken. `internal/settings` decides what is in force: the variable when it is
set, the `settings` row when it is not, the default otherwise, as one snapshot
swapped on a change with a channel closed for whoever waits on it. The
environment winning is the decision: an install described in code keeps
authority over what it wrote, and a row nobody remembers never overrides a
variable somebody just changed. What opens the database and the store, the
credentials, the Sentry DSN and `STRATUS_INCOMING_DIR` -- a path whose
contents are moved and deleted -- are not on the list.

**Everything on it is read where it is used, not once at startup.** The
indexer, the import folder and the lookup pass are built whatever their
setting says and switched by it -- which is also why ffprobe is looked up
whether indexing is on or not -- and the loops are `App.every`: a ticker at the
interval in force, made again when a change moves that interval and left alone
when a change does not, and a loop at zero sleeping on the change channel
rather than not being there. The channel is taken **before** the value is
read, because the other order loses a change that lands between them; the race
test found it. The web UI reads retention, the indexer's switches, the zone and
whether a film is re-encoded per request, and the log level is a
`slog.LevelVar` the App moves.

Rules that follow from this:

- **A DSN may carry secrets, so it is never logged verbatim.** Redact userinfo and
  secret query parameters before any log line or error message touches one.
- **The sqlite DSN takes no parameters.** WAL, `foreign_keys`, `busy_timeout`
  and `_txlock=immediate` are correctness requirements for a server, not
  operator preferences, so the adapter sets them.

  That last one is not obvious and cost us a bug. Without it the driver opens a
  transaction with a plain `BEGIN`, which is deferred: one that reads before it
  writes -- every write in `internal/files`, since each checks its parent first
  -- takes a read snapshot and then has to upgrade, and SQLite refuses that
  upgrade with `SQLITE_BUSY` **immediately**. `busy_timeout` does not apply,
  because waiting cannot help a snapshot that is already stale. Measured: 22 of
  60 concurrent writes failed, which is a phone with more than one upload in
  flight getting 500s. Taking the write lock at `BEGIN` leaves nothing to
  upgrade, and the second writer waits like the timeout always promised. The postgres one passes its parameters through: that set is
  large, documented and legitimate, and pgx rejects what it does not know at
  connect time, which happens at startup anyway.
- **The password is held as configured, in the clear, and this was chosen rather
  than settled for.** OpenSubsonic token auth is `md5(password + salt)`, which a
  server holding only a bcrypt hash cannot compute; supporting both forms of
  configuration would have meant one protocol behaving differently depending on
  how the operator set the password up. The exposure it accepts is the process
  environment, which already carries the S3 secret key and the database password,
  and it is never written anywhere.

## Abstractions

### Blob storage — `internal/storage`

Narrow interface: `Put`, `Get` (range-capable), `Copy`, `Delete`, `Stat`, `List`.
Backends: **disk** and **s3**, both implemented; ftp and others later.

**A second half for writes that arrive over several calls** -- `StartUpload`,
`AppendUpload`, `UploadOffset`, `CompleteUpload`, `AbortUpload` -- because a
`PUT` is all or nothing and a phone on mobile data restarts a four-gigabyte
video from zero on every drop (#122). Required rather than an optional
interface: both backends honour it truthfully, a file growing and a multipart
upload gaining parts, and the conformance suite makes them prove it.

Two rules make that implementable on both. The offset is **a precondition, not
a seek** -- an append says where it believes the store is and is refused
otherwise -- so a retried chunk is a conflict rather than duplicated bytes, and
S3, which cannot fill a hole after the fact, is not asked to. And **the chunk
size is the backend's problem**: S3 refuses a part under 5 MB, and a phone is
not made to learn that.

**The s3 one keeps nothing on the local disk** (#28). An append is held in
memory and goes out as a 16 MiB part each time there is one; what is left when
the request ends -- cleanly or not -- is a part if it is big enough and
otherwise a *tail*, an object under `.stratus-uploads/` named for the part it
will become. The offset is the parts plus the tail for the next part number, so
the moment a part lands the tail it absorbed stops counting, with no second
write in between to fail. Everything the offset promises is in the bucket, so a
restart with no volume takes none of it back and any process pointed at the
bucket can resume the upload. What it costs is a memory buffer per upload in
flight, a tail rewritten on every append under a part (at most five times the
bytes against the bucket, for a client chunking small), and a ceiling of ten
thousand parts: 156 GiB for a client that sends everything in one request.

**A `Put` of unknown length holds the same one part, and that had to be said
to the client** (#348). Told no size and no part, minio sizes the buffer of an
unknown-length upload for the largest object ten thousand parts can hold --
528 MiB, allocated per request -- and four of those is a 512 MB instance
killed on the fourth file of a folder. `Put` names the part when it is not
told the size, which is the same 16 MiB and the same ceiling as above, and the
conformance suite measures the allocation rather than trusting the constant:
both backends store 24 MiB of unknown length inside 64 MiB, measured
with nothing else running in the process (#416). A known size
needs none of it, which is why `internal/dav` now reads the `Content-Length`
off a `PUT` before the library drops it: every client in the README sends one,
and a body under a part is then a single request sized exactly. The
web UI's upload still passes -1, because a multipart part declares no length,
and it is the bounded case rather than the fixed one.

**That single request is held in memory, though, and that is what retries
it** (#390). minio-go retries a 5xx only over a body it can rewind, and a
request's body is a socket -- so B2 answering `InternalError` once, which it
does now and then, was a `PUT` failing with the client told 500. Under a part
the body is read into a buffer of exactly its size first; above one each part
is already buffered and retried by the client. The cost is the same bound as
an unknown length, a part per `PUT` in flight.

**What is left after those retries is the store's outage, and it says so**
(#609). A `503` or `SlowDown` that minio-go gave up on becomes
`storage.ErrUnavailable`, chain kept, and every adapter answers it with `503`
and `Retry-After: 30` -- tus and the web UI in their own error mapping, WebDAV
through a wrapper on the writer, since go-webdav has nowhere to put a header
on an error -- logged at warn, and the database backup waits for its next tick
at warn too. B2 answering "Service unavailable" three times in one month was
three Sentry issues and three clients told the server was broken, about
somebody else's minutes of downtime. The disk backend never returns it.

The tail is written even when the connection has gone -- under a context of its
own, since the request's is cancelled -- because **what is read is kept** unless
the store refuses it. The conformance suite holds every backend to that, and
`internal/files` depends on it: its running hash is of the bytes it read, and a
store that dropped some would force a whole object back through it at the end.

Nothing an upload has accepted is visible to `Get`, `Stat` or `List` until it
completes, which is what keeps it out of reach of the sweep in `internal/files`.
The disk backend keeps them in a second reserved directory for that reason: the
first one is emptied when the store opens, on the argument that what is in it
belongs to a dead process, and an upload somebody will resume tomorrow is the
opposite of that.

**The disk store lists a prefix from the directory it names** (#663), not
from the root: the walk read every directory on the way down whole, and the
one a day's derived objects share holds an entry per blob stored that day.
Listing one blob's thumbnails -- which `dropBlob` does for every blob it
drops -- cost 3.8, 43 and 135 ms with a thousand, ten thousand and thirty
thousand blobs in the day, and is 0.1 ms whatever the day holds. Each step
down is looked at without following it, so a symlink is still nobody's
second name, and the two reserved directories are still in no listing.

**A blob key is an opaque string the database owns**, never derived from the
path and never from a content hash. That is what lets a Nextcloud bucket be
adopted in place: its objects are already named `urn:oid:<fileid>` with the tree
in its own database, so importing one is a batch of row inserts rather than a
server-side copy of every byte. Content-addressing would spend that migration
and buy nothing back. The claim is cashed rather than theoretical now --
`files.Service.Adopt` writes rows for keys it did not choose and touches the
blob store not at all, which is the one door in that package that does not
(#24).

Opaque to the code, not to a person. `newBlobKey` files an object under
`<kind>/<year>/<month>/<day>/<id>[.<ext>]`, where the kind and the extension are
inherited from the name the file arrived with and the date is the upload's
(#123). That is best effort for exactly one reader -- somebody looking at a data
directory with no database left, who would otherwise find a hundred thousand
indistinguishable files. **Nothing parses it back.** The day something reads a
kind out of a key, the layout is a schema and changing it is a migration; and
since nothing does, a store can hold every generation of the shape at once,
including keys this project never wrote.

**No key Stratus writes is a prefix of another.** S3 holds `a` and `a/b` at
once; a filesystem cannot, so the disk backend fails the second `Put` and the
two backends would diverge on a key only one of them can take. `ValidateKey`
cannot catch it -- it sees one key, and the collision is a property of the set --
and it must not try: a rule rejecting anything not of our shape would reject an
adopted key too. The guarantee lives in the two constructors instead.
`newBlobKey` puts a random leaf at a fixed depth, and `DerivedKey` takes a
single segment and panics on anything else, which is also what keeps it the
inverse of the `parentOf` the sweep reads keys back with.

**Nor do two keys differ only in case**, and for the same reason: a
case-insensitive filesystem -- APFS, exFAT, a Windows share, all of them
plausible under `STRATUS_DATA_PATH` -- would collapse such a pair into one file
while S3 held two objects, and the second `Put` would destroy the first. The id is
RFC 4648 base32, which has no lowercase in it, and everything a caller can
influence -- the kind, the extension -- is lowercased on the way in, so the pair
is unrepresentable rather than rejected. Both properties are the same rule:
**the constructors own the shape of a key, the validator only owns what a single
key may contain.**

`internal/tus` is the protocol over that: created with `POST`, resumed from what
`HEAD` reports, appended to with `PATCH`. Hand-written rather than taken from
tusd, which arrives with a storage abstraction of its own that would sit
absurdly beside this one. Deferred length is not implemented and not advertised
-- every client this is for knows how big the file is, and accepting an upload
of unknown length means inventing a rule for when it ended.

**A directory copies too, and that is the ordering's second use.** `COPY` of a
collection was a 501 because of what a half-finished one leaves behind, not
because of the recursion (#43). Blob first and row second is what answers it:
a tree copy writes every blob, commits every row in one transaction, and a
failure anywhere leaves a tree that was never touched and orphans the sweep
takes. The bytes move outside the transaction, so a copy of a thousand
photographs does not hold a write transaction open for as long as it runs.
`Write` was split for it -- `storeBlob` returns the row without committing it --
so a copy cannot grow a second opinion about what a blob key is or how an ETag
is computed.

The blob is **not** shared between the two rows, tempting as one insert would
be: `Remove` deletes blobs as soon as its transaction commits, so removing
either copy would destroy the other. That wants reference counting, or a delete
that leaves its blobs to the sweep, and both are larger than the feature.

**The store makes the copy, as well as it can** (#670): `Copy` is part of
the port, required as the uploads are, and is `CopyObject` on S3 and a hard
link on disk -- two keys over the same bytes, safe because a blob is never
rewritten under its key. The row takes the source's validator, size and type
instead of the bytes being read out, hashed again and written back: 256 MiB
on disk went from 3.8 s to under a millisecond, and on S3 it is one request
where it was a download and an upload. Best effort is the backend's own
business: an object over S3's 5 GiB for one request, a filesystem with no
links and a key already taken go through `storage.CopyThrough`, a `Get` into
a `Put`. `internal/files` still reads one copy itself, of a row with no
validator (#24), which gets one by being hashed. Room is asked for as if
every copy took some, since only the store knows: a link takes none, nor
does deleting one of the two free any.

And because a copy is the first thing here that can predictably fill a disk,
the port grew `FreeSpace`, which answers a number or `storage.Unlimited` -- a
number and not a second return value, so the only thing a caller does with it
needs no branch for the backend that cannot say. The disk backend asks
`Statfs` for the blocks available to a non-root process, since that is what this
container can actually write; S3 says `Unlimited`, which is a report and not an
evasion, because a bucket has no size the API will admit to. Not enough room is
a refusal before the first byte, and `507` on the wire.

`/status` shows the same number, where `Unlimited` renders as the word and not
as nine exabytes -- which is the thing #154 warned a UI would do with an
invented figure, and the reason the constant is named for what it means. The
one place left that could say it is WebDAV, through RFC 4331's
`quota-available-bytes`, and go-webdav has no quota support and no way for a
backend to add a property: that is the same wall #136 is waiting at, and now the
second reason to take that decision.

**A directory moves with everything under it**, in one statement per driver
rather than a row at a time: a rewrite that stopped halfway would leave the rest
of the tree pointing at a parent that no longer exists. `db.ValidateMove` is
where the one rename that cannot be expressed is refused -- a directory into
itself, where the statement doing the rewriting would read rows it had already
written -- and it lives in the port so all three drivers share it.

An **upload in progress is a row**, in `internal/db`, not something held in
memory: the point of a resumable upload is that a phone can come back to it
after a tunnel or a restart, and a server that forgot where it was would make
the client start again. The row carries the offset the store has accepted and
the running SHA-256, marshalled between requests -- `crypto/sha256` can, which
is the only reason completing a four-gigabyte upload does not mean reading it
back to hash it. When a store keeps less than it read, the hash is ahead of the
object and cannot be wound back, so it is dropped and that read-back happens
after all: the expensive path, taken rarely and on purpose.

Nothing else will ever collect an abandoned upload -- the sweep cannot see one
-- so `files.CollectUploads` runs beside it on the same tick, and the deadline
it enforces is the one the client was told.

**A completion that failed can be asked again, and a `HEAD` asks** (#656).
Every byte has arrived by then, so the failure is the server's and the client
has nothing left to send: the row used to stay behind at its full offset, over
an object deleted on the way out, and `stratus-app` read that as a photograph
backed up. Now nothing is thrown away when the row cannot be committed, an
object already at the upload's key is an earlier attempt that published it, and
a `HEAD` on an upload with every byte finishes it or answers the error.
Completing runs under a context the request cannot cancel, since a client
hanging up after its last byte is the ordinary way to stop it halfway. An
upload nobody comes back to is collected with the object it became.

**A deleted file is a row too, in `trash`** (#274), and for a reason that is
worth being exact about. The alternative was a `deleted_at` on `files`, and it
is the more expensive one: the unique index is `(owner_id, path)`, so deleting
`a.txt` and writing a new `a.txt` collides unless the trashed path is mangled,
and every read query in all three drivers would have to filter -- both
listings, the five buckets of a search, the gallery, the albums, the counts on
`/status`. The one that forgot would show deleted files in silence. A second
table costs a port and changes nothing else, which is the same trade `uploads`
already made.

**Nothing is copied to put something there.** The blob stays exactly where it
was written; what changed is which table names it, which is also why `Collect`
adds `TrashKeys` to what it considers referenced. Deleting therefore costs
nothing and frees nothing, and `EmptyTrash` -- the third pass on the
collector's tick, before the uploads and the sweep -- is what frees it, a
`config.DefaultTrashRetention` of thirty days later. That is
`STRATUS_TRASH_RETENTION` (#296), whose `never` skips this pass and nothing
else -- the uploads and the sweep still run, and `TrashKeys` still protects
what is held -- and the pages and `/status` say the trash is held rather than
quoting a number of days. It is `never` and not `0` because `0` switches the
other intervals off.

**Destroying a deletion finishes what it started** (#658). The rows go in one
transaction and the blobs after it, so there is nothing left to cancel once
the first has committed: `DestroyTrashed` drops the blobs under a context
that outlives its caller, and one that will not go does not stop the ones
behind it. It used to return at the first error with the request's context,
and a tab closed halfway through a folder left the rest for the sweep to file
as unaccounted and keep another month. A store that is down still ends it --
asking again per blob is a request that never finishes -- and so does the
process dying, which is what the sweep is under.

**The collector's clock is the last pass's and not the process's** (#657). It
was a ticker counted from the start, so a machine that stops when idle or is
deployed every day never lived through the interval and never emptied the
trash, collected an upload or swept at all. The pass is now written down --
`STRATUS_GC_LAST`, a row beside the settings as the SFTP host key is -- and
asked about at the start and every hour, the shape the backup already had. An
install with nothing written down starts counting rather than sweeping: a
database that has just met a store is the moment a sweep is most likely to be
looking at somebody else's objects. A pass with a part that failed is still
the last pass, or a store that refuses would be asked every hour.

**The sweep looks the other way too** (#685). It already held every key a
file names and listed the whole store, and said nothing about a key the
listing never showed: a file with no bytes was a `500` for whoever opened it.
`Collect` now crosses each key off as it is listed and asks again about what
is left -- `db.FilesHolding`, since a file deleted or written over during a
listing of minutes names the key no longer, then `Stat`, since the store is
what says a blob is not there. What survives both is `Collected.Missing`: an
error in the log with twenty paths, and a line under "Last sweep" on
`/status`. Nothing is repaired, and the trash is not looked at.

What the move costs is the cascades: `media`, `track_annotations` and
`playlist_entries` hang off `files(id)`, so the extracted metadata, the stars
and the playlist entries go with the row. They went with a delete before this
too, so nothing is newly lost -- but it is what will make restoring cost a
re-index (#275).

**A blob nobody can account for is a trash row with no owner** (#276), and
that needed no column and no migration: `owner_id = ''` and `path = ''` are
exactly what can be said about an object nobody claims, and the owner is
already the filter -- `TrashBatches("")` answers the sweep's finds and a
person's page cannot show one, because the handler passes the session's user
and that is never empty. One batch per pass, so the page says "twelve objects
found on the third" rather than listing twelve.

It replaces the proportional refusal #271 was going to get. That was a
heuristic with a number nobody could justify, and it could not catch the
likely case -- a database restored from last week, where only the last week
looks unreferenced. Keeping the bytes is the honest version of the same fear.
What stays from #271 is the empty-index refusal: moving a whole library into
the trash is not an answer either.

A deletion is a **batch**: one `Remove` is one id on every row it took, which
is what lets a page show an accident instead of a thousand files, and what
makes putting one back a single operation (#275) -- one transaction, so a
restore lands whole or not at all, and no new port method, since what it needs
is `TrashedIn`, `PutFile`, `CreateDir` and `DeleteTrash`. The batch's root is `MIN(path)`
over its rows rather than a column -- "holiday" sorts before
"holiday/sunset.jpg", so the shortest path in a tree is the tree.

### Metadata database — `internal/db`

Repository-style interface, hand-written SQL per driver, **no ORM**.
Drivers: **sqlite** via `modernc.org/sqlite`, **postgres** via `pgx` and
**mysql** via `go-sql-driver`, all three pure Go and all three passing the same
conformance suite.

MySQL was left out until somebody wanted it (#27), and what it cost when it
arrived was the estimate: a third set of hand-written queries, and three
corrections nothing else had needed. It cannot index a `TEXT` path, so
uniqueness rides on a `path_hash` column that exists in no other driver -- the
schema shape is the driver's own business, which is why nothing compares the
three. It has no `RETURNING`, so a write that needs its row back is two
statements. And a subquery may not name the table an `UPDATE` or `DELETE` is
writing, so the guard that refuses to empty a directory goes through a derived
table with a `LIMIT` in it, which is what stops the optimiser merging it back.

Its collation default is accent- and case-insensitive, which would have made
`Photo.jpg` and `phóto.jpg` one row under a unique index; the schema pins
`utf8mb4_0900_bin`. That is the same class of silent collapse as #16, one layer
down.

**The suite has an axis for names an engine reads as something else** (#672).
Three hand-written adapters mean the suite is the only thing that makes one
fix reach all of them, and its trees were `inbox`, `album`, `Album`: a move
that lost what was under an accent, a sibling in another case that went along
on SQLite and a cover never found under `Música/Édith Piaf/` all passed it.
`dbtest.RunHostileNames` takes one tree -- an accent, another case, `%`, `_`,
a backslash -- through subtree size, scoped find, `FilesNamed`, move, trash
and restore, beside the folder a wrong comparison would take for it. What it
found was that last one: `FilesNamed` lowered the whole path in Go and
compared it with SQL's `LOWER`, which on SQLite is ASCII only, so it compares
the name alone now, from `sqlutil.NameStart`.

Hard rule: no driver-specific SQL or types leak outside the driver package.

**Searching is the one thing this port does not specify, and that is the
decision** (#259). `db.Finder` says what a search means -- a whole word of a
file's or a folder's **name**, of a track's **title**, of an album artist, of
an album or of what a camera recorded, matched as a phrase when there are
several, ordered by path or by the name a bucket groups by so that a cursor can
resume, and held to one folder and everything under it when a caller asks
(#329) -- and says nothing about how. Each engine answers with what it is good at, including with columns
and indexes of its own, which is the same licence the schema already takes when
MySQL carries a `path_hash` nothing else has.

What that gives up is the property #85 bought on purpose: folding in Go so the
engines cannot disagree. A tokeniser cannot be moved into Go, so the contract
shrank instead -- **ranking, partial words, substrings and accents are promised
by nobody**, and `dbtest`'s cases are written to the floor rather than to any
engine's ceiling. They use words of four letters or more for a reason that costs
an afternoon to rediscover: MySQL's FULLTEXT index does not hold a token shorter
than `innodb_ft_min_token_size`, three by default, nor anything on its stopword
list.

Two things are the same in all three, because they have to be. The column is the
**name**, which no row stores -- it is what is left of the path after the parent
-- so that a word in a folder finds the folder and not the thousand photographs
under it. And the separators a filename is made of are flattened to spaces
before the engine sees them, because otherwise each tokeniser decides for
itself: PostgreSQL reads `photo.jpg` as one token and a search for `photo`
would find nothing at all, while MySQL splits it.

Each engine's answer is in its own `0001_schema.sql`, with the numbers beside
it:

- **PostgreSQL** generates a `tsvector` on each side and indexes it with GIN,
  with `phraseto_tsquery` for the match -- `'simple'` and not a language, since
  a filename is not prose and stemming would file `notes` under `note`.
- **MySQL** generates the flattened name as a stored column and puts a
  `FULLTEXT` index on it, and another over the three folded tag columns. That
  name column is **the one column in this schema that is not binary-collated**:
  a match uses the column's collation, and `utf8mb4_0900_bin` would make
  searching case-sensitive, which the contract forbids. Its match is boolean
  mode with the term quoted as a phrase, so the characters that are operators
  there are dropped from it.
- **SQLite** reads an FTS5 index over that same generated column, maintained
  by triggers (#261). `unicode61` and not `trigram`, which is a decision
  about the promise rather than about speed: whole words are what the port
  guarantees and what the other two do, so all three now answer the same
  question, and the substring matching `LIKE` used to give is gone.

  **Triggers, and that is what `db.Migrate` learned to carry a trigger body
  for.** The alternative was maintaining the index from the driver, and
  `MoveFile` settles it: a subtree move is one statement today, and keeping an
  index in step from Go would have made it two per row -- plus a read of each
  old name, since an external-content index has to be handed the text that is
  going away. With triggers the cost stays inside the statement: that same move
  over a hundred thousand rows went from 4.5 to 5.4 seconds.

  **The update triggers fire only when a word changed** (#665, migration
  0019): they name their columns and compare old with new, where they used to
  re-index a row on any `UPDATE` at all -- a thumbnail verdict, a retry time,
  the same tags read again. `PutMedia` also wrote its row twice, the second
  time for `sort_at`, which is in the upsert now in all three engines, asked
  of `files` inside `VALUES`. Two thousand verdicts went from 1.05 s to
  0.1 s, and two thousand `PutMedia` that change nothing from 2.6 s to 1.2 s.
  The other two engines carry an empty 0019, since the drivers count their
  migrations together.

  **One artist's albums are a statement of their own** (#666). `Albums`
  matched or ignored the artist with `(? = '' OR m.album_artist = ?)`, and
  behind that OR SQLite does not use `media_kind_artist_album`: 15 ms on
  fifty thousand tracks, 0.24 ms as a plain equality. PostgreSQL and MySQL
  saw through it, about a millisecond either way, and are written the same
  so the three read alike. **A genre got an index on MySQL alone**
  (migration 0020): a page of one genre's tracks went from 144 ms to 21
  there, and from 30 to 15 on the other two, which was not worth an index
  every `PutMedia` writes. `Genres` did not move on any of them.

  **The join is a `CROSS JOIN`, and that is not style.** Written as a plain
  join, the planner drives from `files` in path order and probes the index per
  row: 3.9 seconds for a term that matches nothing. Pinned the other way round
  it is 0.37 ms, against 170 for the `LIKE` this replaced. What got worse is a
  term that matches a large part of the library -- 31 ms at a sixth of it,
  80 ms at all of it -- because the order is the path, so every match is sorted
  before fifty are taken. The worst case halved and the common one collapsed,
  which is the trade. The index is about 10 MiB per hundred thousand files.

**A photograph is the third thing a search answers** (#262), and it is where
this stops being a column generated in SQL. A photograph has no text: it has a
camera and a time. So the text is folded in Go, like the music tags and for the
reason #85 gives, and `Media.Fold` grew a fourth field -- the camera as
recorded, and the year as a word. Not the month, which has a name only in a
language, and not the place, because `db.GPS` is two numbers and the name of a
coordinate is a service this project does not have.

Nothing backfills the column. `media.Version` went to 7 instead, which is the
mechanism that exists for exactly this and the argument #85 already made: a
backfill would have been each engine's own `lower()`, which is the divergence
folding in Go removes. It costs a pass over the library, and `/status` is where
somebody watches it.

**The place is in it since #682**, because the reason against it stopped
being true: `internal/places` names a position from a table in the binary,
so `Fold` adds the town and the country, and `internal/db` imports a package
that is the stdlib and a file. One spelling per town, GeoNames', so `lisbon`
and not `lisboa`; alternate names are a bigger table and were not taken.
**This time something does backfill**, and not by `media.Version`: the
position is already on the row, and a version bump would fetch every file
from the store to learn it again. `App.namePlaces` reads the rows with a
position through `PlacedMedia` and puts each back through `PutMedia`, so the
folding is still Go's, and writes `db.PlacesGeneration` down beside the
settings when it has finished -- a pass cut short starts again, since writing
a row twice is the same row. Raising that constant is how a new table of
towns reaches the rows already written.

**An artist and an album are the fourth and fifth, and the track bucket lost
something to pay for them** (#262). Searching somebody's name used to come back
as everything they ever recorded -- two hundred rows where one line would do --
so the name is now answered as an artist, the record as an album, and the
tracks bucket matches **the title and nothing else**. That is a change to what
the port promises and not a faster way of keeping it, which is why it is
written here, in the interface and in the suite: `dbtest` asserts the negative,
that a word of an album does not come back as its tracks.

Neither is a row. An album is a `GROUP BY` over tags, so there is no path to
order by and no path to resume from: the cursor is the group key itself, a name
for an artist and two for an album, and `db.TagCursor` is that. What it does
**not** promise is a collation -- each engine sorts text its own way, and all
the port guarantees is that a page resumes where the one before it ended on
that same database.

It cost a column, and that is the part worth knowing. `Folded.Song` was the
title and the artist credited on the track together, which no bucket that
answers artists separately can read, so it became `Folded.Title` and
`Folded.Artist` -- one tag each, written by Go like the other three, and
`media.Version` 8 is what rewrites the rows. `Music.Search` reads both and
answers what it always did, so OpenSubsonic does not notice; the one thing that
moved is a phrase straddling the join between a title and a name, which nothing
was promised about.

Each engine asks about one column, and only one of them needed a new index for
it:

- **SQLite** restricts a match to a column of the FTS5 table it already has --
  `search_album : "x"` -- so one index answers four questions.
- **PostgreSQL** keeps the one GIN over the combined `search_tags` as a
  **filter** and lets the column decide: the index narrows, and
  `to_tsvector(...) @@ q` over `search_album` says yes or no. Exact, because a
  row whose album matches is in the combined vector too. Three generated
  vectors with a GIN each was the alternative, and it is three indexes written
  by every `PutMedia` to save an expression over what the index already
  narrowed to.
- **MySQL** cannot do either: a `MATCH` has to name exactly the columns of some
  `FULLTEXT` key and there is no column-restricted form, so it carries a key
  per column where one over the three would have done before. That combined
  key had exactly one reader -- the track bucket -- and that is the reader
  that stopped asking about three columns at once.

Measured on fifty thousand tracks by six artists, best of three, and the shape
is the same in all three engines: a term that matches nothing is **0.4 ms**
(SQLite), **2.2 ms** (PostgreSQL) and **0.6 ms** (MySQL); a term that matches a
sixth of the library costs the `GROUP BY` over what matched, 49, 33 and 72 ms;
and a term that matches every row costs the sort before the page, up to 132,
343 and 467 ms. The first number is the one that moved: on SQLite the same
query through the `LIKE` an index cannot serve -- which is what a term under
the trigram floor still takes -- is **58 to 110 ms**. The worst case is the
shape of the question and not of the index, which is what the trigram index
already said about the same aggregate.

**`Music.Search` keeps its own promise and got its own index** (#262). It is
what OpenSubsonic's `search3` answers from, and what it promises is a
substring -- a client searches as somebody types, so "ute" finds Autechre and
cannot be told the server changed its mind. That is the opposite of what
`db.Finder` promises, so the two stay two searches; what changed is that
SQLite's no longer scans.

A trigram FTS5 index, because the promise decides the tokenizer rather
than the other way round, and the same `CROSS JOIN` lesson as #264: written as
a subquery the planner walks every audio row and probes the index per row,
which was 80 ms of the 310 this was meant to remove. Driven from the index it
is 1.5 ms. A term shorter than three characters goes the way it always went,
which is a trigram index's own floor and also what keeps the conformance case
where searching `%` finds "100% Silk".

**PostgreSQL and MySQL still scan, and that was measured rather than skipped.**
`pg_trgm` answers the `LIKE` already written, with no change to the query at
all -- and it took 90 ms to 52, a 1.7x bought with an extension a role may not
be allowed to create, which would be a server that does not start. MySQL has
only the `ngram` parser, which is not exact substring and depends on
`ngram_token_size`, a server variable. Neither is worth it today; the numbers
are on #262.

**The tree invariant is half SQL and half Go, and that asymmetry is a decision.**
That a directory with anything in it cannot be deleted or moved is a `NOT EXISTS`
inside each driver's statement, so it is one round trip and cannot race a
concurrent insert. That a row's parent exists is `files.requireParent` instead.
A foreign key from `(owner_id, parent_path)` to `(owner_id, path)` would be the
obvious way to move the second half down beside the first, and it is refused on
price rather than on principle:

- **It enforces half of the check.** The parent must exist *and* be a directory,
  and no constraint can see `is_dir`, so `notes.txt/inner.txt` would satisfy it.
  The Go check stays either way, which makes the constraint a second and weaker
  statement of the same rule rather than a replacement for it.
- **It would not simplify the drivers.** Telling "no such row" from "not empty"
  is already shared in `sqlutil.CheckAffected`, so the `NOT EXISTS` costs two
  lines per statement, while `ON DELETE RESTRICT` would cost a foreign-key branch
  in each driver's `mapErr` and keep `CheckAffected` regardless.
- **The root has no row.** `parent_path` is `''` at the top level and no row can
  satisfy that, so it also needs a nullable column or a self-referencing row per
  owner, and either one leaks into every query that lists the root.

What it buys against all that is a backstop in the database for a bug in the one
package that writes rows. Worth revisiting if a second writer appears.

**And the Go half holds a lock, because its check is only a read** (#673).
`requireParent` runs inside the write's transaction, but nothing stopped a
rename or a delete of that folder committing between the check and the
insert: on PostgreSQL and MySQL the row then landed under a parent that was
gone, in no listing, and SQLite's single writer had hidden it.
`files.Service` keeps the two apart with a read-write lock around the
transaction -- `adding` for what puts rows in the tree, `moving` for `Move`
and `Remove` -- and never around the bytes, so a long upload holds up a
rename only for its commit. `FOR UPDATE` on the parent was the SQL answer and
does not work: the statement rewriting a subtree has chosen its rows by the
time it waits for that lock, so the row added meanwhile stays at the old
path. One process's lock, which principle 6 makes enough except for the
seconds two overlap in a rolling deploy. `filestest.NoRowUnderAFolderThatLeft`
races the two in each engine's own tests.

One cost that does not count today and will: SQLite has no `ALTER TABLE ADD
CONSTRAINT`, so adding the constraint after a release means rebuilding the table,
and the `PRAGMA foreign_keys=OFF` that needs is silently ignored inside a
transaction -- which is how `db.Migrate` applies every migration. Until the first
real deployment it would simply go into `0001_schema.sql`.

**The schema is one migration per engine, edited in place** (#269). There is a
single `0001_schema.sql` in each driver, and the fifteen steps that built it
are gone. What they were worth was the paragraph beside each decision, and
those moved into the file rather than being deleted -- with the issue numbers,
so the argument is still findable from the column it is about.

What makes that allowed is that nothing is deployed: there are no users, and
the demo instance is a volume somebody can delete. What makes it safe is that
`db.Migrate` already refuses a database whose version it does not know, so one
written by the fifteen says so at startup instead of running against a schema
this build never wrote. The equivalence was checked rather than assumed --
every engine migrated both ways and the two schemas dumped and compared, down
to each column's type, default and collation, each index, each trigger.

**This is the last time.** The rule from here is the ordinary one: a migration
is added, never edited, and the next number is 0002. It is written at the top
of each of the three files so that the next person to reach for an ALTER finds
it there.

**And 0002 is there now** (#341): four columns on `media` saying what became of
a file's pictures. What it cost is the direction nobody thinks about until they
need it -- `Migrate` refuses a schema newer than the build knows, so rolling an
image back past a migration is a container that will not start and a data
directory to delete. That refusal is the right one and it is why the
deployment notes say to take the demo's word for a release before an instance
with a library in it takes it.

**Migrating takes the engine's own lock, and it is the one thing in this port
that could not be a row** (#242). `Migrate` read `MAX(version)` and then applied
everything above it with nothing in between, so two processes starting together
applied the same migration: on PostgreSQL the second failed to start, and on
MySQL, where DDL is not transactional, it could stop half way and leave the
schema between two versions. A table cannot guard that -- the table is DDL
itself, and creating `schema_migrations` is already part of the race, which is
why the lock is taken before the first statement rather than before the first
migration. The test that pins it fails three times out of three with the lock
taken out.

**It is kept although this server runs as one process** (#192), and that is not
a contradiction: a rolling deploy on Fly or Render starts the new container
before it stops the old one, so two processes reach `Migrate` within a second
of each other exactly when a release is going out. One instance at a time is a
statement about steady state, not about the handful of seconds a deploy takes.

So `MigrationLocker` is an optional interface the two server engines satisfy and
SQLite does not, rather than a switch inside `migrate.go` -- which is written not
to know a dialect, down to having no placeholders in it. The two differ in a way
worth knowing:

- **PostgreSQL** holds `pg_advisory_xact_lock` in a transaction that stays open
  for the run, and the release is that transaction's rollback. A session lock
  would need `pg_advisory_unlock`, which is a statement, and a statement that
  fails would put a connection back in the pool still holding the lock -- the
  next process would then block against this one. A rollback cannot end there.
- **MySQL** has no transaction-scoped named lock, so `GET_LOCK` lives on one
  connection taken out of the pool and `RELEASE_LOCK` is explicit. When that
  fails the connection is handed `driver.ErrBadConn` instead of being pooled,
  because MySQL frees a named lock when the session ends. Its name is
  **server-wide**, not per schema, so the schema goes into it hashed: a fixed
  name would make two Stratus databases on one server serialise their migrations
  against each other.

Both hold one connection out of the pool while the migrations run on others,
which a pool capped at one would deadlock on. Nothing caps these.

## Architecture

Ports and adapters at **two** boundaries, and nowhere else. This is principle 3
stated as structure: the metadata database and blob storage are ports with
swappable adapters; everything else stays concrete.

Deliberately **not** full hexagonal architecture. The domain here is thin --
files, events and tracks are nearly flat records -- while the adapters are fat:
PROPFIND multistatus, iCalendar recurrence expansion, the Subsonic double
envelope. A ceremonial domain layer in the middle would be mostly mapping code.
Two more reasons it would not pay:

- The hot path moves `io.Reader`s from storage into an HTTP response. Mapping
  through layers either copies bytes or passes the reader through anyway, which
  means the port leaks an I/O primitive regardless. Better to be honest: the
  storage port is deliberately I/O-shaped.
- Inbound ports would be fiction. Each protocol has exactly one implementation,
  and their shapes differ so much that a shared inbound interface would end up
  anemic or become a lowest common denominator -- which is precisely the private
  API principle 2 forbids.

```
cmd/stratus/              main: flags and exit codes, nothing else
internal/app/             composition root: wiring, router, lifecycle

internal/config/          env and DSN parsing, secret redaction

internal/storage/         PORT: Storage iface, sentinels, ValidateKey
internal/storage/disk/    adapter
internal/storage/s3/      adapter
internal/storage/storagetest/   conformance suite every adapter must pass

internal/db/              PORT: Store iface, sentinels, entities
internal/db/sqlite/       adapter + migrations/
internal/db/postgres/     adapter + migrations/
internal/db/sqlutil/      what the three SQL adapters share -- the row loop, the time codec, the entity scanners -- and not one line of SQL
internal/db/dbtest/       conformance suite every adapter must pass

internal/files/           cross-protocol file invariants
internal/incoming/        the import folder on local disk, swept into the library
internal/music/           playlist edits in one transaction each, and the library as folders by tag
internal/nextcloud/       reads somebody else's instance, so its bucket can be adopted
internal/calendar/        collections, objects, the one form they are stored in
internal/settings/        which value each editable setting has: the environment's, the stored one, or the default
internal/media/           EXIF/tag extraction, ffprobe, the readers over ranges, and what the two below share
internal/media/thumb/     the pictures: thumbnails, covers, the pass that makes them ahead
internal/media/stream/    what plays: the transcode decision, the loopback ffmpeg reads from, HLS
internal/timeline/        the library as folders by date, one kind at a time, for the two adapters that serve it
internal/trash/           the deletions as folders, named once for the two adapters that serve them
internal/auth/            credential verification, per-protocol adapters

internal/dav/             inbound adapter: WebDAV and CalDAV
internal/subsonic/        inbound adapter: OpenSubsonic
internal/web/             inbound adapter: server-rendered UI
internal/sftp/            inbound adapter: the origin over SFTP, opt-in
```

**`internal/media` is three packages under one directory** (#361). It was
one of 6.8k lines in three clusters with narrow bridges between them, and its
consumers were already split by cluster: `subsonic` streams, `dav` asks about
pictures, `web` does both. So the extraction stays at `media` -- the probe, the
readers over ranges, the indexer, the limits read off the machine -- and the
two things built over it are packages of their own: `thumb` for the pictures
and `stream` for what plays. They import `media` and not each other, and
`media` knows neither, which is the one direction the split is held to. Not
further than three: the MP4 and Matroska readers serve the probe and the
keyframe index alike, and a package for them would be a package for two
callers. The depguard rule names `**/internal/media/**`, so it covers all
three without a line changing.

### The four layers

- **Composition root** (`app`) wires everything and owns the lifecycle. Nothing
  imports it.
- **Ports** (`storage`, `db`) declare the interfaces, the sentinel errors and the
  shared validation. **Entities live here, next to the port.** A feature
  depending on the db *port* is dependency inversion working as intended, not a
  leak; the rule that matters is that no driver escapes its adapter package. A
  separate package of anemic types plus mappers would only separate two types
  that are the same thing in this project.
- **Features** (`files`, `music`, `calendar`) own the invariants that must look
  identical from every protocol. `files` exists for a concrete reason: a file is
  a database row *plus* a blob, and if `dav` and `web` each wired storage and db
  themselves they would diverge on ETag computation and on what happens when the
  blob write succeeds and the row insert fails. That pair of writes is not atomic
  and cannot be, with two independent seams -- so ordering is the mitigation:
  **blob first, row second**, which leaves a collectable orphan blob instead of a
  row pointing at nothing.

  **And the commit is where what lost is dropped** (#272). A write takes a
  fresh key, so an overwrite has two blobs between the store and the commit and
  exactly one after it: `replace` reads the row it is displacing inside the
  transaction and reports the key, and the caller drops it -- with everything
  derived from it -- once the transaction has gone in. `Write` and
  `CompleteUpload` share that function because they are the same two
  statements, and tus is the door most overwrites in this project actually come
  through: a camera roll re-sending a photograph does not pass through `Write`.
  `Copy` already did this for the destination it replaces and `Remove` for what
  it deletes; this is the one door that had been missed.

  **What it accepts is a narrow window, and it is written down rather than
  discovered.** A reader holds its body open -- a descriptor on disk, the
  response on S3 -- and a new request re-reads the row, so it gets the new key.
  What breaks is a reader that seeks *after* the commit, which in practice is a
  transcode running against the file somebody is replacing. It fails loudly and
  the next request is served the new file.

  The error from that tidy-up is swallowed, and it is the only error this
  package swallows: the bytes are stored and the row is committed, so the write
  happened, and answering `500` because the *previous* content could not be
  removed would be a lie about what the server did. What is left behind is an
  orphan, which is what the sweep is for -- and `Collect` is now that net
  rather than the routine collector it was.

  `music` exists for the same kind of reason, and was created the day it had
  one (#196): removing entries from a playlist by index is a read and a write
  that have to be one transaction, or a second client editing in between is
  silently undone -- and an inbound adapter has no transaction and must not
  grow one. The read locks the playlist's row (`FOR UPDATE`, or SQLite's
  write lock taken at `BEGIN`), and an index is only ever computed there.

  What it does **not** hold is the rest of the music library, and that was
  tried twice before it was created. Browsing is `db.Music`: an album is a
  `GROUP BY` over tags, not a row, so reading one is calling the port. Stars,
  ratings and plays are `db.Annotations` beside it (#194, #195), and the
  adapter decorates what it is about to send with one `AnnotationsOf` call per
  response rather than a join in every music query. An album's star is keyed
  by its tags, like the album itself, so a retag leaves it behind -- the price
  of having no derived tables, and the case `dbtest` pins -- and its plays are
  its tracks' summed at read time rather than a second count to keep in step.
- **Inbound adapters** (`dav`, `tus`, `sftp`, `subsonic`, `web`) translate protocol bytes into
  feature calls and back. They are the only packages that know about HTTP status
  codes, XML namespaces or template rendering.

### Rules, enforced rather than documented

An architecture that lives only in a markdown file erodes in three months. These
are `depguard` rules in `.golangci.yml`, so the first violation fails the build:

- Inbound adapters do not import each other.
- Ports, features, `media` and `auth` do not import inbound adapters, nor `app`.
- No driver-specific import outside its own adapter package. `internal/nextcloud`
  is the one exception and it is written into the rule: it opens somebody else's
  Nextcloud database, which is an external system rather than this server's
  metadata seam, and an importer that may not open the database it imports from
  would be the rule enforcing a shape nobody meant (#24). It is exempt from all
  three driver rules, because Nextcloud runs on all three engines and which one
  an instance is on is not ours to choose.

### Not created until something actually needs it

Restraint here is principle 3, not laziness:

- **`httpx`** for range serving and error mapping. `http.ServeContent` already
  implements RFC 7233, and each protocol's error shape differs (207 multistatus
  vs Subsonic error codes vs an HTML page). The only shared part is the
  classification, which is already the sentinel errors. Create it when two
  handlers genuinely duplicate something.
- **`photos`** was on this list until the day it had a reason, which is the test
  this list is for. The date tree is served twice -- as a WebDAV collection and
  as pages at the same addresses (#279) -- and the two have to generate the same
  names, because two photographs in a month can share a filename and a link that
  guessed would 404 against the mount behind it. An adapter may not import
  another, so the agreement could not live in either. What is in it is the tree
  and the naming; the photo-ness is still `media`'s and the queries are still
  the port's.
- **Any job framework.** The indexer is a goroutine started by `app`.

## Tech decisions

- Go, `net/http` from stdlib, **no web framework**.
- **One namespace for the whole origin, and one URL per thing** (#279). The
  server is a WebDAV collection: a synthetic, read-only root listing `files/`,
  `photos/` and `playlists/`, with the user's tree at `/files/` -- which is
  where the web UI has served it since it existed. `/dav/` is gone.

  **What tells a browser from a WebDAV client is the method, and nothing
  else.** A browser cannot produce `PROPFIND`, `PROPPATCH`, `MKCOL`, `COPY`,
  `MOVE`, `LOCK` or `UNLOCK`, and a client does not ask for a listing with
  `GET` -- it asks with `PROPFIND`. The only ambiguous requests are `GET` and
  `HEAD` on a collection, which RFC 4918 deliberately leaves undefined so that
  a server may answer an HTML listing, and `OPTIONS`, which goes to the half
  that speaks the protocol. So there is no content negotiation here and
  nothing to sniff: `Accept` could not do it anyway, since clients variously
  send `*/*`, `text/xml` or nothing, and `User-Agent` is not on the table.

  `davOrBrowser` in the composition root is the whole mechanism, beside where
  `hlsOr` was and for the same reason: inbound adapters do not import each
  other, and deciding which protocol a request is in is wiring.

  **What it took was deciding which refusal an unauthenticated request gets.**
  A browser needs `303` to `/login`; a client needs `401` with a challenge, or
  it never sends credentials at all -- and a `401` reaching a browser raises
  the native dialog the login page exists to avoid. `signedIn` already took
  both credentials; what it did wrong was always redirecting. It now looks at
  `Sec-Fetch-Mode`, which is #234's decision read the other way round: only a
  browser sends those headers, and they say what the request is for. A
  navigation gets the page, everything else gets the challenge -- so an
  `<img>` on a page whose session expired breaks rather than rendering a login
  form inside itself.

  **Under that there is a floor, and it is the body of the `401`.** A browser
  that should have been told apart and was not -- Safari sent no `Sec-Fetch-*`
  before 16.4, and a service worker can lose them -- used to land on the word
  "unauthorized" with nowhere to go. The refusal now carries a meta refresh to
  the login page and a link beside it, which costs a client nothing because it
  never reads the body and the challenge header is untouched. It is a floor
  and not a second mechanism: a browser shown the native dialog first only
  reaches it by cancelling, so it can never replace the discriminator above
  it.

  Three things fell out of it. `dav.SignedLinks` is **deleted**: a link
  authorises `GET` and `HEAD`, which are the browser half, and `readable`
  already verified tokens -- a `PROPFIND` carrying one is simply not
  authenticated by it. `web.HLS` and `hlsOr` went with the second prefix they
  existed for. And the root answering `OPTIONS` with `DAV: 1, 2` is what the
  Windows redirector probes for before it will mount anything (#281), which is
  now true by construction rather than by a special case.

  The price was paid once, deliberately, before there was a release: every URL
  this server had handed out changed. The cost of doing it later was every
  URL anybody had saved.

  **The second half landed in two pieces, and #279 is closed.** `/photos/`
  answers HTML as well and `/gallery/photos` retired, with the tree and its
  naming in `internal/timeline`; then `/music/` became a collection whose browser
  half is the album pages that were already at those URLs, and `/playlists/`
  gained the pages a playlist had never had -- both naming through
  `internal/music`, so neither page can drift from the collection behind it.

  **The music half was taken knowing it duplicates a protocol.** OpenSubsonic
  already serves these tags to a music client, so `/music/` is a second way to
  browse what `/rest/` answers -- unlike `/photos/`, which exists because
  nothing else covers photographs. What it buys is the clients that speak only
  WebDAV and a root collection with no dead end in it, and that trade was made
  deliberately rather than overlooked.

  **A tag is not a filename**, which is the one thing this half had that the
  photographs' did not: an artist called `AC/DC` cannot be a collection, so the
  segment is generated and the pages link to the generated one. The cover moved
  off the path and onto the album's address as `?cover=`, because it is derived
  and a name inside the collection would be a name no track could have.

  **And it missed one surface, which is worth knowing why** (#285). Every URL
  moved a level up; tus's `Upload-Metadata: filename` did not, because it is
  not a URL -- it is a path in a header, with no prefix in front of it to say
  what it is relative to. So the server went on answering to one file by two
  names, and the only tus client there is sent the other one: `stratus-app`
  browses `/files/holiday/`, uploads `files/holiday/x.jpg`, and every creation
  was a 404 its queue retried for ever. Nothing caught it because a `PUT` to
  the same path works, and because the convention had never been written down
  anywhere at all -- not the README, not here, not a comment.

  **A filename is now a path from the origin**, like everything else: it
  begins with `files/`, the collection name is passed into `tus.Handler` from
  the composition root so it has one source, and anything outside is a `400`
  whose message names the collection. The rule in one line: **a path with no
  prefix in front of it needs the server to say where it starts, and the only
  honest answer is the same place every other path starts.**

- **Two WebDAV libraries, split by method.** `github.com/emersion/go-webdav`
  answers everything except `PROPFIND`, which is
  `golang.org/x/net/webdav`'s. The rule in one line: **the one that can express
  a property answers `PROPFIND`.**

  That is not a taste. emersion builds every response from a fixed set --
  `webdav.FileInfo` has six fields and `propFindFile` has no hook -- and it has
  cost us four things: no class 2, so `LOCK` and `UNLOCK` are intercepted in
  front of it (#3); a multistatus built whole in memory, which is why
  `Depth: infinity` is refused (#160); no way to report free space over RFC
  4331 (#154); and no way to say which files have a preview (#136). Four is a
  pattern, and all four are the same wall.

  x/net has the door: `DeadPropsHolder` lets a `File` contribute properties,
  and its writer emits each response as it is produced. What made it look like
  the wrong trade is its `FileSystem` -- a `PUT` is `OpenFile` plus
  `io.Copy`, which fits a blob store badly and would want a pipe between the
  library and `files.Write`, and it does not honour `If-Match` (a `TODO` in its
  own source). **Both objections are about writing, and `PROPFIND` does not
  write**: it touches `Stat`, `OpenFile` with `O_RDONLY` and `Readdir`, which is
  why the split is by method and not by surface. The write path is untouched,
  `If-Match` still works, and CalDAV stays emersion's.

  `internal/dav/propfind.go` is the adapter, and it is **built per request on
  purpose**: x/net walks a directory and then reopens every resource to read
  its properties, throwing away the `os.FileInfo` it already had. Measured, a
  folder of fifty children costs 204 lookups without somewhere to keep what the
  listing returned and 4 with it -- the N+1 shape #160 removed from this very
  surface, and a test fails if it comes back.

  One thing changed that a client can see: **a collection's href ends in a
  slash now**, which is what RFC 4918's own examples do.

  **Two of x/net's optional interfaces are not optional here**, and both cost
  a bug before they were found. `ETager`, or the library computes a validator
  from the modification time and the size and a listing disagrees with a `GET`
  about the same bytes. And `ContentTyper`, or it falls back to
  `mime.TypeByExtension` and then to **reading the first 512 bytes** -- which
  this read-only filesystem refuses, so a `Depth: 1` listing of a folder died
  with a 500 after a partial document. Go's built-in table has no `.heic`,
  `.mp4`, `.mkv` or `.mp3`, and a distroless image has no `/etc/mime.types`,
  so the folder that broke it was a camera roll.

  Both were missed the same way: every listing this repository tested held a
  `.txt`, whose type Go knows without opening it, and the smoke assertion
  looked for the collection's own entry -- which is written before the walk
  begins, so a walk that died after one line still matched. **An assertion
  that only checks the first thing written cannot tell a listing from a
  failure.**

  **`has-preview` answers from the row now, not from the name** (#341). It
  was `thumb.CanThumbnail` alone, which is a function of the build and of the
  extension -- so an AV1 recording and a truncated photograph, which are an
  `.mp4` and a `.jpg`, said yes until the client asked and got a `404`. The
  two halves are now both asked: what this build can read, which is still
  computed and stored nowhere, and what it has already tried and could not,
  which is on the row because the store answers one key at a time. A file
  nothing has tried still says yes, which is the honest answer -- and a
  verdict is believed for the week `thumb.Refused` gives it, the same week
  everything else here gives one.

  **It costs one query per listing and not one per row**, which is the rule
  this file already had for `ListFiles`: `Readdir` asks `MediaStates` about
  every child at once and `DeadProps` reads the answer out of the same
  per-request cache the rows live in. A `PROPFIND` of a single file asks about
  that one. `TestPropfindDoesNotAskOncePerChild` counts both.

  The narrow interface is deliberate: this adapter takes `dav.Index`, which is
  `db.Finder` plus `MediaStates`, rather than the repository -- an inbound
  adapter that could write a media row is one that eventually will.

  And the property needs somewhere to point: `/thumb/` takes HTTP Basic as well
  as a session -- as every page does now -- because the client that reads
  `has-preview` authenticates over WebDAV and could not reach it otherwise. **That is the extension principle 2
  warns about, taken knowingly**, and what keeps it on the right side of the
  line is that nothing depends on it -- there is no standard way to ask a
  WebDAV server for a preview, so a client that does not know this URL renders
  none and works, which is what the app does against any other server today. It
  goes through the same verifier as every other surface, so a guess counts
  against the same rate limit rather than opening an oracle beside it.

  **The generated mounts say where each file really is** (#431): a file
  under `/photos/`, `/videos/` or `/music/` carries a `source` property in the
  same namespace, holding a `DAV:href` to its address under `/files/`. That
  is the only path a share link can be signed for and the only one `/thumb/`
  and HLS answer at, so it is what a client casting from those collections
  has to present (stratus-app#163). The same exception, on the same terms:
  a client that does not read it casts nothing from there and works. The
  trash does not carry it, because a deleted file's path is no address any
  more.

  **The indexer's facts are properties too**, on the same terms: `taken`,
  `width`, `height`, `camera`, `location` and `duration` in that namespace,
  for the app's info panel, which is the web's Details read over WebDAV.
  **They are answered only to a `PROPFIND` that names one** --
  `asksForInfo` peeks at the body and puts it back -- because x/net merges
  `DeadProps` into an allprop, and under `/files/` each is a `MediaByFile`:
  a query per row in every listing Finder makes. Named, it is almost always
  one file. The timeline's mounts read the metadata to file a photograph
  under its month, so there they cost nothing more and come off the node.

  **`place` is the nearest town, named without asking anybody**
  (stratus-app#215): `internal/places` holds GeoNames' towns of more than
  5,000 people -- not their neighbourhoods (`PPLX`), or Barcelona is the
  Barri Gòtic -- as a 750 KB gzip built into the binary, read the first time
  a name is asked for and filed by degree so a lookup reads a few hundred.
  Nothing within 50 km is no name, not the nearest coast. The table is
  regenerated by `scripts/places.sh`, deterministically, and is CC BY, which
  is why the README credits it. The web's Details shows the same name and
  links the coordinates to OpenStreetMap, which is a link and not a call.

  **A `PROPFIND` for the whole tree is refused before the library sees it**
  (#160), with the `403` and the `DAV:propfind-finite-depth` precondition
  RFC 4918 9.1 provides for exactly this. The library builds a multistatus as
  one value and marshals it whole -- `ServeMultiStatus` carries a
  `// TODO: streaming` -- and its `FileSystem` hands back a slice, so there is
  no shape here in which the answer goes out as it is found. Measured: a
  hundred thousand files in a thousand folders came to 44 MB of XML inside
  310 MB of heap, and it is linear. Saying yes properly means streaming, which
  means this library changing or being replaced, and that is a conversation to
  have when a real client needs it rather than a handler to write on
  speculation.

  The `Depth` header is read in `internal/dav/depth.go` and not taken from the
  library, which only passes the backend a bool by which time the answer is
  being built. An absent header is infinity, because the RFC says so, so it is
  refused too: one level would be a wrong answer a client could not tell from a
  right one. With that gone, `files.Walk` had no caller and is deleted -- the
  three hundred megabytes are not gated, they are unreachable.

  **And a directory listing uses its index now**, which is the other half of
  the same measurement and the part that was a plain bug. `ListFiles` ordered
  by `path` alone, which matched the unique index on `(owner_id, path)`, so
  SQLite took that one, used only `owner_id` from it and filtered
  `parent_path` over every row this owner has: one folder of a hundred cost
  58 ms on a library of a hundred thousand, against 0.3 ms through
  `files_owner_parent`. Ordering by `is_dir DESC, path` -- which that index is
  built in, and which `ListFilesPage` already answered in -- is the whole fix,
  and it was never only about deep listings: every `Depth: 1` PROPFIND, both
  Subsonic browse calls and the folder-cover lookup were paying it.
- **The library is searchable over WebDAV, and the standard for it already
  existed** (#327). `SEARCH` with `DAV:basicsearch`, RFC 5323, advertised as
  `DASL: <DAV:basicsearch>` on the `OPTIONS` of `/files/` -- which is the only
  discovery that protocol has, so a client that cannot read the header would
  have to send a query to find out whether queries work.

  **The origin is an arbiter too, and that is not symmetry for its own sake.**
  This app is pointed at the origin rather than at a mount inside it, so the
  collection it would ask is `/`; without that, the one client this was built
  for would have had to know that searching happens at `/files/`, which is
  exactly the Stratus-shaped knowledge principle 1 keeps out of clients. One
  `Searchable` mounted twice, differing only in which collection a scope has
  to name -- the hrefs are the files' either way, because they are the only
  resources here with a name to match.

  **It added one field to `db.Finder` and nothing to any schema.** The Files
  bucket the web UI's search box reads already promised what this surface
  needs -- a whole word of a name, several as a phrase, ordered by path -- and
  the three engines already carry the index; the field is the scope below, and
  it needed no index either. What is in `internal/dav/search.go`
  is the protocol and the refusals; the property values come from `rowInfo`,
  which is what PROPFIND answers from, so the two surfaces cannot disagree
  about a file's validator or its type.

  Three deviations, each the RFC's to allow and each written where it is made:

  - **`DAV:contains` matches the name and not the content.** 5.16 leaves the
    matching "at the discretion of the server implementation" and deliberately
    does not constrain it; our discretion is what `db.Finder` promises. There
    is no index of what is inside a file here, so a word in a PDF finds
    nothing. `DAV:like` was the alternative and is worse: it means substrings
    and wildcards, which the port refuses by contract, so answering it would be
    a promise three engines cannot keep.
  - **The scope is a collection: the tree, or any folder in it** (#329). The
    port grew one field for it, `FindFilter.Under`, and nothing else -- no
    index, no migration, no second query shape. The predicate is
    `sqlutil.Under`, the same LIKE pattern `MoveFile` has always used, and a
    LIKE rather than a range on the path **because a range is a seek that
    depends on what a collation does with a slash**: true of MySQL's binary
    one and promised by nobody for PostgreSQL's. It costs nothing to filter
    that way here, because the full-text index is what drives the query and
    the path was already a predicate on what it hands back. **SQLite is the
    exception, here and in `MoveFile` and `TrashTree`** (#655): its LIKE
    ignores the case of ASCII letters, so `Photos` took `photos/` with it,
    and its column does order as bytes, so there it is `db.SubtreeRange`. A
    scope naming
    anything else is refused with `DAV:search-scope-valid` rather than widened
    behind the client's back.

    **Measured on a hundred thousand files in a thousand folders**, best of
    three, a page of 200, scoped to a folder of 100 -- and the headline is
    that **a narrow scope is a smaller answer and never a faster search**:

    | term | SQLite | PostgreSQL | MySQL |
    |---|---|---|---|
    | nothing, whole / scoped | 0.24 / 0.25 ms | 1.1 / 1.2 ms | 0.46 / 0.47 ms |
    | a sixth, whole / scoped | 33 / 31 ms | 2.2 / 9.5 ms | 75 / 73 ms |
    | everything, whole / scoped | 81 / 83 ms | 2.5 / 38 ms | 406 / 397 ms |

    SQLite and MySQL pay nothing for it, which is the predicate costing a
    string comparison per row the match already produced. **PostgreSQL pays**,
    and the reason is worth knowing before somebody reads it as a regression:
    unscoped it walks the path index and stops the moment it has 200 rows,
    and scoped it keeps walking, because the scope rejects almost everything
    it steps over. The fix, should it ever be wanted, is an index that can
    seek a prefix -- `text_pattern_ops` on `(owner_id, path)` -- and that is a
    second index written by every write and the first `0002` migration, for a
    38 ms query. Not taken.
  - **There is no cursor**, because DASL has none and inventing one would be an
    extension a client has to be told about. The answer is capped at 200 and a
    cut one says so with the arbiter's own href at `507` inside the `207`,
    which 2.3.1 provides for exactly this. Ordering is the path and not
    relevance, so a second page would be the same answer for longer; the
    better term is the answer, which is what the web UI's search already
    decided.

  **The client table in the README did not change, and that is the point.**
  Nothing in it -- rclone, Finder, Nautilus, FolderSync -- speaks SEARCH, and
  a row that said "search" because the server does it is the exact drift that
  table has been corrected for twice. `stratus-app` is the client this was
  built for (stratus-app#143).

  litmus has no SEARCH suite, so the numbers below do not move; what asserts it
  from outside is `scripts/smoke.sh`, against the shipped container.

- **Calendars are CalDAV at `/calendars/`, and the library dictates the
  shape** (#75). emersion's `caldav.Handler` tells a principal from a home set
  from a calendar from an object by how many segments deep the path is, so the
  four are `/calendars/`, `/calendars/<owner>/`, `.../<calendar>/` and
  `.../<calendar>/<name>` -- the principal one address for everybody, which is
  what makes the depths come out and is honest, since it is "whoever is
  asking". It compares a principal and a home set with `==`, so a collection
  gets its trailing slash before the library sees the request: go-webdav's own
  client drops it through `path.Join`, and the answer to `/calendars` was an
  empty multistatus with no error. `/.well-known/caldav` is a `308` with no
  password asked, because it keeps the method a client discovers with.

  **What is stored is the iCalendar encoded again, not the client's bytes.**
  The library serves an object by encoding what it parsed, so stored octets
  would make the `ETag` summarise something no `GET` returns; a test holds the
  round trip still. `internal/calendar` is the feature for the reason
  `internal/music` is: a conditional `PUT` is a read and a write, and the
  adapter compares `If-Match` inside the service's transaction rather than in
  front of it, since the library only forwards the headers. Events, tasks
  and journal entries, each calendar holding what it was made for -- a
  `components` column, because DAVx5 makes a task list as a calendar of its
  own (#79). A time range is answered by
  `calendar.Overlaps` and not by the library's matcher, which says no to
  anything but an event and reads a repetition through go-ical's
  `RecurrenceSet` -- and that ignores `RDATE` altogether (its loop for them
  iterates the `EXDATE`s) and reads one value of a property that may carry
  several, so an event repeated on dates of its own was found by its first
  date alone (#78). So the windows directly under `VCALENDAR` are taken out of
  the query before the library sees it, the rest of the filter stays the
  library's, and the instances are built here: `DTSTART` always, `RRULE`,
  every `RDATE` and `EXDATE` value in its own zone, and an override standing in
  for the occurrence it replaced. The rules for a single instance are RFC 4791
  9.9's table row by row, and since every instance of a component lasts as
  long as every other, the first one that could overlap is the only one asked
  about. **`expand` is the same instances written out** (RFC 4791 9.6.5): the
  library reads no `calendar-data` from a `calendar-query` at all, so the
  window is read in front of it, carried on the request's context and applied
  to what the backend hands back -- after the filter, since the two windows
  need not be the same. Each instance is its own component in UTC with a
  `RECURRENCE-ID` and no rule, the `VTIMEZONE`s are dropped because nothing
  names them any more, and the `ETag` stays the stored object's: an expanded
  answer is a representation for a report, not the resource. A date or a repetition that cannot be read
  is refused at `PUT`, because stored it would turn every query by date over
  that calendar into an error. Fixing the matcher upstream was weighed and is
  not ours to do now. A calendar called `default` is made on first look, so a client that never
  makes one still has somewhere to write; it cannot be deleted, since the next
  look would make it again under the client's feet.

  **`MKCALENDAR`, `PROPPATCH` and `DELETE` of a calendar are answered in front
  of the library too** (#399): it does not route the first, answers the second
  with 501, and hands the third to `DeleteCalendarObject` with one segment too
  few. A property `MKCALENDAR` cannot keep is dropped rather than refused, which
  is the one place this departs from RFC 4791 on purpose -- DAVx5 sends
  `calendar-timezone` with every calendar it makes. `PROPPATCH` is all or
  nothing, a refused property 403 and the rest 424, and the color is a column
  of its own, read out by the library's own `PROPFIND` since go-webdav 0.8.0
  gave `caldav.Calendar` a `Color` -- it used to be spliced in the way the sync
  token still is. A time-range query loads the whole
  calendar and decides in Go, which is where recurrence is matched; narrowing
  by a date column first would drop an event that repeats into the window. **`sync-collection` is answered in front of the library**, which rejects any
  `REPORT` it does not know and has no hook for a property: the `REPORT` is
  ours, from the counter and the tombstones the schema keeps, and
  `sync-token`, `getctag` and `supported-report-set` are spliced into the
  library's own `PROPFIND` answer by parsing it and moving the three out of
  its 404 -- so everything else about a calendar stays the library's. The
  answer is kept in a recorder of our own to be rewritten, up to 16 MiB; one
  past that goes out as the library wrote it, without the three (#676). The XML
  types are redeclared because the library's are `internal/`, and a property
  keeps no attributes on the way through, since the only ones it has are the
  namespace declarations the encoder writes again. **The answer comes from the
  changes query alone** (#667): it carries each member's ETag and date, and a
  member is read only for a sync that asks for its text or its length -- a
  client asks for ETags and fetches with a multiget, and each used to be read
  first, a query a member. A thousand contacts: 184 ms to 23 on SQLite, 650
  to 3 on PostgreSQL, 740 to 2.5 on MySQL; SQLite's is slower because the
  ETag is stored after the vCard in the row. A deletion is remembered
  for `calendar.TombstoneRetention`, thirty days, pruned on the collector's
  tick; a token from before the oldest one left is `valid-sync-token`, which
  is a client's cue to list again.

- **Contacts are CardDAV at `/contacts/`, the calendars' twin** (#423), and
  everything above that is not about iCalendar holds for them: four depths
  under the prefix, the slash given to a collection before the library
  compares it, the vCard stored as the server encodes it, `If-Match` compared
  inside the write's transaction in `internal/contacts`, sync-collection from
  a counter and tombstones in tables of their own -- not the calendars' with a
  kind on them, since nothing reads both and the calendars were already
  serving. The sync half and the properties spliced into `PROPFIND` were
  pulled out of `caldavsync.go` into functions both adapters call
  (`writeSyncFeed`, `propfindExtras`), so the two cannot answer a token
  differently; a `db.ContactChange` is a `db.CalendarChange` for the same
  reason.

  **The library does more of it here than CalDAV's does**: the extended
  `MKCOL` and the `DELETE` of an address book reach the backend, so only
  `PROPPATCH` -- a 405 there -- is answered in front of it. Two things it
  gets wrong are corrected: an address book advertises vCard 3.0 *and* 4.0,
  since its default is 3.0 alone; and `addressbook-query` is asked of folded
  copies, because its matcher compares bytes and RFC 6352 makes
  `i;unicode-casemap` the default collation. MySQL keeps the vCard in a
  `MEDIUMTEXT`, since a client sends the photograph inside it.

  **And the bytes are ours, because go-vcard's are not the same twice**
  (#442): its encoder writes a field's parameters in map order, so a number
  with a `TYPE` and a `PREF` came out either way round and the same card
  stored twice had two ETags -- which a web form saved untouched found, in
  CI, one run in a few. `contacts.Encode` is that encoder with the
  parameters sorted, and a `GET` of a contact is answered in front of the
  library from the stored bytes, since the library's would encode the card
  again its own way. The `address-data` inside a multiget or a query is
  still the library's encoding: the same contact, possibly with its
  parameters in another order, which nothing compares.

- **`/files/` is an SFTP server too, opt-in** (#642), and the decisions
  behind it were taken on #44 before a line was written. `internal/sftp` is a
  fifth adapter over `files.Service` -- `golang.org/x/crypto/ssh` for the
  transport and `github.com/pkg/sftp`'s request server for the protocol, both
  pure Go and 736 KB on amd64 together -- on a listener of its own that
  `App.serveSFTP` opens, closes and moves as `STRATUS_SFTP` and
  `STRATUS_SFTP_PORT` change, like every other loop follows its setting. The
  root is the origin's: `files` and the generated collections beside it
  (#644). Those are built from the same feature trees the WebDAV mounts are --
  `timeline`, `music`, `faces`, `trash` -- so a name here and there is the same
  name, and `internal/sftp/collections.go` is the SFTP half of what
  `internal/dav/generated.go` is: a few lines per tree, since the trees were
  already shared for exactly this reason. Read-only, except a whole deletion
  in the trash, which a rename into `/files/` restores and a remove destroys
  -- WebDAV's `MOVE` and `DELETE` on the same folder.

  **A write is a streamed `files.Write`, not the tus half of the port.** The
  handle is a pipe into a `Write` of unknown length, committed when the client
  closes it and abandoned -- nothing committed, the blob the sweep's -- when
  it does not. `AppendUpload` was the alternative and would have been a
  transaction per 32 KB packet, for a resume across connections no SFTP
  client does well. What a blob store cannot take is a write at an offset, so
  **writes are sequential**: and because `pkg/sftp` hands reads and writes to
  eight workers, an in-order upload arrives slightly out of order, so up to
  8 MiB ahead of the next byte is held and put back in order, and anything
  further, earlier or appended is `SSH_FX_OP_UNSUPPORTED`. A read keeps the
  last MiB it went past for the same reason, since on S3 a step backwards
  through the blob reader is a new ranged GET.

  **`posix-rename` replaces a file, and is its own method** (#688): saving
  through a temporary file and a rename over the original is what sshfs, gvfs
  and WinSCP do, and without `PosixRenameFileCmder` the library hands the
  extension on as a plain rename, which may not replace. It is
  `files.MoveOver` -- the destination's row deleted and the source moved in
  one transaction, the replaced blob dropped after it and not trashed, as an
  overwrite's is (#272). A folder on either side of a taken name is refused.
  WebDAV's `MOVE` with `Overwrite: T` is still a `Remove` and a `Move`, two
  transactions and a line in the trash. `statvfs` is `FreeSpace` as the total
  and the free room alike, and a pebibyte for a bucket.

  **The host key is a row in `settings`, not a file in the data directory**:
  it is not in `config.Settings`, so the page never offers it and
  `settings.Service` passes over it, but it travels with the database backup
  -- a server restored elsewhere is still the one clients trust. Generated as
  ed25519 the first time SFTP is on, then read back and the stored one used,
  so two processes overlapping in a deploy serve the same key.
  `STRATUS_SFTP_HOST_KEY` wins, as the environment does everywhere. The
  settings page shows the fingerprint as a field marked `Derived`, read-only
  without the environment's badge.

  **One throttle for every way in**: `App.verifier` is built in `New` and
  handed to the HTTP surfaces and to SFTP alike, since a second budget of
  guesses would be a second way in. Password only; mode, owner and times are
  accepted and ignored, because clients set the time after an upload and fail
  it when told no. WebDAV's locks are not consulted -- they are in `dav`'s
  memory -- which the README says.

- **Playlists are `.m3u8` files on a mount of their own**, `/playlists/`
  (#203), read-only WebDAV from `internal/dav/playlists.go`. **Not a folder in
  the tree, and that is the design:** `/files/` is the user's namespace, and a
  generated file there -- a reserved `.playlists` folder, or an `.m3u8` beside
  the tracks -- can collide with a real one, which would mean refusing a path
  that has always been legal, including in a library adopted from elsewhere.
  The server's own URL space cannot collide, by construction.

  The files are generated per request and never stored, so they cannot go
  stale; the ETag is a digest of the body, because a renamed or deleted track
  changes the file without touching the playlist's row. It answers class 1 and
  refuses every write, which is what makes Finder mount it read-only. Two
  things x/net gets wrong for it are worked around in the handler rather than
  lived with: it turns any error opening a file into a 404, so the file is
  resolved before the library sees the request and a broken database is a 500;
  and it leaves a GET's type to `ServeContent`, which sniffs an `.m3u8` as text.

  Names are made unique in id order, case-insensitively -- Finder and Windows
  fold case -- and stripped of what a Windows file name cannot hold. Entries are
  URLs rooted at the server, which is right for a player and wrong for a copy
  synced to disk.

  **Importing an `.m3u8`, and entries that work in a synced copy, will not be
  built.** Decided, not deferred: the database is what a playlist is, these
  files are a view of it, and a second way in would mean paths resolved to ids
  on the way in and a rule for which side wins when both change -- a sync
  engine, for a need nobody has had. Edits go through OpenSubsonic.
- **Photos by date are a mount of their own too**, `/photos/<year>/<month>/`
  (#213), from `internal/dav/photos.go`: read-only, class 1, outside the tree
  for the reason `/playlists/` is. Unlike the playlists it serves bytes, the
  originals, so it carries the one trap that one did not: **x/net opens every
  resource a PROPFIND lists**, to ask for dead properties, and a month of a
  thousand photographs would be a thousand reads from the blob store to answer
  a listing. A photo's bytes are opened on its first Read or Seek, and a test
  counts that a listing opens none -- eager, twenty photos were forty-two reads.
  A GET opens them before the library sees the request, so a broken blob store
  is a 500 rather than x/net's 404, and hands the reader over so it is not
  opened twice. Names that repeat within a month are told apart as playlists
  are: id order, case-insensitively, ` (2)` before the extension.
- `minio-go` for S3 (much lighter than `aws-sdk-go-v2`). The client, not the
  server: MinIO the server was archived in April 2026, and the conformance
  suite runs against Silo, a maintained fork of it (#116). minio-go is a
  separate project, Apache-2.0 and still released.
- Media processing: **FFmpeg is a requirement, not an optional extra.** Without
  ffprobe a track has no duration and a video no dimensions; without ffmpeg a
  photograph from a phone has no picture of itself. Half a media library is
  worse than an honest refusal to start, and both binaries are looked up at
  startup for that reason -- which is also what keeps `thumb.CanThumbnail` a
  function of the name, rather than something a page has to ask a generator
  about. The image carries two statically
  linked tools copied into the same distroless base rather than switching to one
  with a package manager.

  **Nothing large is downloaded to be read** (#145). A file that states what it
  is near its head is read there, over ranges; anything else is copied only
  while it is under 64 MB, and above that it keeps its kind and nothing else,
  with the reason on the row so `/status` can say it. The same bound is what
  `thumb.CanThumbnail` checks before a listing offers a picture, because a grid
  of broken images is what #135 promised would not happen.

  **A thumbnail is the exception, and it is one because it can be** (#149).
  What a decoder needs is the headers and the first frames, so `window` fetches
  exactly those into a local file that claims the original's length and is
  almost entirely a hole -- measured at 2.1 MB on disk for a file claiming 6.2,
  with the frame coming out of it. It works for the containers whose headers can
  be found without reading the film: Matroska and WebM from their beginning, an
  MP4 or QuickTime from its beginning plus the `moov` atom wherever it lives.
  There is no third option: a film with no window is a film with no picture,
  never a download.

  **The `moov` piece carries the atom's header, and that cost a release to
  learn.** It was cut from where the atom's body starts, so the window held
  zeros where a decoder looks for the word `moov`, and every phone recording
  over `MaxSpool` was refused -- 22 of 56 on the first real library, exactly
  the ones above 64 MB. Nothing caught it because every fixture is smaller
  than the sixteen-megabyte head, which then holds the atom anyway;
  `TestWindowIsEnoughForAFrame` now gives the moov-last fixture a head that
  stops short of it.

  **And the frame is chosen, not taken.** A recording that opens on black -- a
  fade, a phone starting before the sensor settles -- gives a black first frame
  and a black frame a second in, both measured at zero average brightness. The
  `thumbnail` filter weighs a hundred of them against their own average and
  returns the least ordinary, which on the same file is 125 out of 255. That
  filter is in the build for this and nothing else.

  **It runs after the scale, and the decoder runs on one thread**, because the
  filter holds every frame it weighs. Ahead of the scale that was a hundred
  full-size frames, and fifteen seconds of 1080p HEVC Main 10 from the demo
  media peaked at 432 MB -- the 256 MB demo instance had ffmpeg killed by the
  kernel and answered 404. Behind the scale and single-threaded it is 66 MB,
  no slower on one core, and the pick on the black-opening film is 127 rather
  than 125: the filter compares histograms, which reducing barely moves.

  **The frames it weighs are keyframes, five of them** (#612). A hundred in
  a row, each decoded, is what the two paragraphs above describe, and a
  hundred of a phone's 4K HEVC did not fit in thirty seconds of one shared
  CPU: ffmpeg was killed, a kill is `ErrUnreachable`, and the file was tried
  again every hour for ever. `-skip_frame nokey` decodes the ones that stand
  alone -- a phone writes one a second, so it is the same seconds of film --
  and twelve seconds of 4K HEVC on one CPU went from 5.5 s to 0.5 s. The
  pass ahead is also given two minutes where a page is given thirty seconds,
  since nobody is waiting. A film that still does not fit is still retried
  hourly.

  What that costs is a duration AVI, WMV and MPEG-TS will not have. It is the
  right trade and it was measured: those three state no duration at all, so
  ffprobe derives one from what it can reach and a partial file answers 7.5
  seconds for a thirty-second film. A wrong number is worse than none, and this
  is why the readers below exist for the two formats where a header is enough.

  **What it is not required for is an MP4.** ffprobe has to seek inside a file,
  so probing one meant copying the blob to disk first -- on S3, downloading a
  four-gigabyte recording to learn that it is four minutes long (#48). Duration,
  dimensions, codec, rotation and date are in a box at one end of the container,
  and the storage port reads ranges, so `internal/media/mp4.go` walks to it in
  three ranged reads and never touches the frames. It is the argument the
  embedded-cover and EXIF readers already make, applied where the file is
  measured in gigabytes.

  Nor for a Matroska: `internal/media/mkv.go` is its twin over EBML, where Info
  and Tracks sit in the first few hundred bytes and the clusters that hold the
  film are stepped over by arithmetic.

  Two rules keep those from becoming a second, worse ffprobe. **They answer only
  for the containers they can read whole-heartedly** -- `.mp4`, `.m4v`, `.mov`,
  `.mp` (the movie half of a Pixel motion photo), `.mkv` and `.webm`; AVI, WMV and MPEG-TS are copied and probed while they are
  small enough, and `.m4a` is the same box structure as an MP4 but has nothing
  to win. And **it never guesses**: a codec whose fourcc is not in its table, a
  duration the header does not state, a box that does not parse, and the file
  goes to ffprobe. The two paths write the same column, so a test compares their
  answers against real files whenever there is an ffprobe to compare with.

  **The stream facts are the one exception to the second rule** (#207):
  profile, level, bit depth, frame rate, the audio track, and the picture's
  colour and Dolby Vision profile (#50) -- `colr` and `dvcC`/`dvvC` in a box,
  `Colour` and a `BlockAdditionMapping` in Matroska, the same ISO/IEC 23091-2
  code points both ways and named as ffprobe names them. They are read out
  of the codec's configuration record -- `avcC`, `hvcC`, `vpcC` or `av1C` in a
  box, the same records in Matroska's `CodecPrivate` -- and out of the sound
  track's entry, and what a container does not state is left at zero, which the
  row calls unknown. Still never guessed; but not a reason to hand the film to
  ffprobe either, since that means a copy, and a WebM's VP9 routinely has no
  `CodecPrivate` at all. `TestInPlaceStreamFacts` holds each fixture's answer
  where there is no ffprobe, which is CI, and the comparison compares wherever
  both sides know.

  **We build both** (`build/ffprobe/Dockerfile` and `build/ffmpeg/Dockerfile`,
  published by `.github/workflows/media-tools.yml`) rather than copying
  general-purpose ones, which are 128 MB each and carry everything FFmpeg ships.
  Two recipes and not one configure run producing both: ffprobe would inherit
  decoders it has no use for and stop being 1.7 MB.

  - **`ffprobe`, 2.4 MB on amd64, of which about half a megabyte is three
    decoders.** Probing is demuxer work and no frame is ever decoded, so the demuxer list mirrors
    `byExtension` in `internal/media` and a test holds the two together — an
    extension added without its demuxer fails at probe time in production
    rather than at build time. The decoders are flac, alac and aac, because
    ffprobe learns a lossless track's depth and an AAC's profile by opening
    one, and says N/A without it (#207). **A test fed a full ffprobe's output
    cannot see that**, which is how #197 shipped a FLAC depth production never
    had: the captured reports now include this build's output, and the
    recipe asserts a FLAC comes out sixteen bits. `--enable-small` makes it
    print profiles as numbers, and `profileName` maps them back.

    **An Ogg container's tags are on the stream, and only Ogg's are** (#349).
    ffprobe prints a Vorbis comment where libavformat keeps it, which is the
    stream, and leaves the format with no tags at all; every other container
    states them on the format, which is where `mediaFrom` had always looked.
    So every Opus and Vorbis track was indexed with a codec, a duration and
    no title, which the library's queries rightly count as not music, and
    nothing said so because a row with empty tags and no error is a row the
    queue is done with. The reader falls back to the audio stream's tags when
    the format states none -- for audio only, since a film's streams are
    named for what they are and none of that is the film's title -- and
    `media.Version` went to 9 to re-read the library. The captured report in
    `probe_test.go` is this build's, and `scripts/smoke.sh` uploads a tagged
    Opus so the shipped ffprobe and the reader are held to agreeing about
    where the tags are.

    **A cover is not a picture** (#395). The sniff reads the brand, and
    `isom` is a film's and an `.m4a`'s alike -- yt-dlp writes them -- so such
    a track arrived as a video, and ffprobe lists its cover art as a video
    stream of one frame. A stream with `disposition.attached_pic` is skipped
    when the picture is looked for, and a "video" with sound and no other
    picture is indexed as a track: the streams are what the head could not
    say. `media.Version` went to 11 for it.
  - **`ffmpeg`, 13.2 MB on amd64 and 11.1 on arm64.** For pictures, only what
    Go cannot decode: HEIC,
    which needs libheif and therefore cgo, and a frame out of a video. It
    decodes and scales; the JPEG is written in Go, so it emits a rawvideo frame
    already reduced rather than a full-size one. AV1 and camera raw are
    deliberately out. The transpose, hflip and vflip filters are in it for
    nothing this project writes: they are what ffmpeg itself reaches for when it
    straightens a frame the container says was recorded rotated.

    For audio it transcodes (#50): a decoder for every audio
    extension in `byExtension`, and AAC, FLAC, MP3 and Opus out -- the last two
    through `libmp3lame` and `libopus`.

    **It re-encodes a film to H.264** with `libx264`, and brings HDR down to
    SDR with `zscale` over zimg and `tonemap` (#50). libx264 is GPL, so this
    binary is **GPLv3** -- `--enable-gpl` beside the `--enable-version3` OpenSSL
    already needed. Stratus stays MIT: it runs ffmpeg as a program of its own
    and links none of it, which is aggregation. What GPLv3 asks of whoever
    distributes the image is the source of that binary, and 6(d) allows it on
    somebody else's server with clear directions beside the binary: every
    component is unmodified and pinned (x264 and zimg by commit, since neither
    publishes a tarball that stays byte for byte the same), and
    `/licenses/NOTICE` in the image says where each one is, beside the licence
    texts. Should an upstream drop a pinned version, providing it falls to us.

    **It reads over HTTP and HTTPS**, so a source in a bucket is read by
    ranges instead of copied first -- an m4a with its `moov` at the end cannot
    be read from a pipe. OpenSSL is five of the megabytes and was taken
    knowingly. **FFmpeg does not verify a certificate unless told to**, so
    whatever points it at `https` passes `-tls_verify 1` and the CA bundle.

  Each recipe asserts what it was asked for while it builds, and ffmpeg's also
  decodes a committed HEIC and checks the byte count of the scaled pixels, and
  turns a committed FLAC into each audio target, seeking one of them. That
  is the assertion that matters: a codec list can be complete while the binary
  still cannot read the format somebody uploads, because HEIF is read through
  the mov demuxer and no flag name says so.
- **A write says which file; the query is what finds the rest.** What is
  pending is a `LEFT JOIN` over the file rows -- nothing is enqueued, nothing is
  dequeued, a restart loses nothing and an import that inserts rows is picked up
  without knowing this exists. What it costs is a scan of every file row, and
  measured on a hundred thousand of them it is 82 ms whether the answer is a
  file or nothing, because the ordering puts the newest last and the `LIMIT`
  cannot stop early (#158). Running that every minute to learn something we
  already knew is the thing this stopped doing.

  **The thumbnails are the same queue a second time** (#341), which is why
  they are in this loop rather than one of their own: see the pass in the
  thumbnail section above.

  So `internal/files` takes a watcher, the composition root points it at the
  indexer, and **the notice carries the file**. That is not a second extractor:
  `IndexFile` and `IndexBatch` reach the same one, and what differs is how the
  file was found. The watcher takes no context, because the work outlives the
  request that caused it.

  **What makes the query rare is that a dropped notice says so.** The channel
  holds a few hundred files and a write must never block on it, so a burst
  larger than that would silently cost the overflow a wait -- for an hour now,
  not a minute. Instead the drop raises a second signal, and what is on the
  other side of it is the query brought forward: one signal covers any number
  of dropped files, since the query looks at all of them. That is what lets the
  buffer be a small number rather than one to tune.

  The interval is then the safety net and nothing else -- rows an import
  inserted, a `media.Version` bump, anything that landed while the process was
  not running, a file deferred until its retry time -- which is why it is an
  hour and why it is a `Ticker` rather than a timer armed after each pass: a
  steady trickle of uploads would restart a timer forever and the four things
  above would never be looked at. **It is also the resolution of the retry
  clock**: an hour of `retryAfter` under an hour of interval means a deferred
  file waits between one and two.

  One failure the direct path introduced and the query could not have: a notice
  naming a row that has since been deleted. All three drivers now map a foreign
  key violation to `ErrNotFound`, and the indexer shrugs -- there is nothing to
  record about a file that does not exist.

  **A media row records the validator it was extracted from.** Replacing a file
  keeps its row and its id, so without that the metadata of the bytes that are
  gone would describe the bytes that are there until somebody raised the
  extractor version -- which is what it did until #48. What this still cannot
  see is a rename that changes an extension, where the bytes, and therefore the
  validator, are the same while the kind is not.

  **A failure to understand some bytes is a verdict; a failure to reach them is
  not** (#157). Both used to be written down the same way -- the reason on the
  row, and the row counts as done -- so thirty seconds of a bucket not answering
  marked a whole batch as unreadable for good, and only a version bump would
  have looked at it again. Now a failure on the way to the bytes leaves a
  `retry_at` on the row and the queue's last clause brings the file back when it
  arrives. An hour, flat: an outage lasting a day costs a file twenty-four
  attempts, and a counter with an escalating delay would be arithmetic nobody
  has needed.

  The row is written either way, and that is the part worth keeping: a deferred
  file with no row at all would sit at the head of a queue ordered by id and
  limited to a batch, and nothing behind it would ever be read. `/status` counts
  it as pending rather than failed, because it is.

  Two things make the distinction possible. The extractors turn a failed read
  into their own "not my format" -- `mkv.go` does it in one line -- so the error
  that comes back cannot be trusted to say where the failure was; a `storeReader`
  wrapped around the one body every extractor reads from remembers what the
  store actually did. And what is local rather than about the file is marked
  where it happens: a spool with nowhere to write, and an ffprobe that ended on
  a signal rather than an exit code, which is how the out-of-memory killer and
  the timeout both arrive.

  **The one answer from the store that is about the file is that the object is
  not there.** A row pointing at a blob nobody has is corruption, and saying so
  is worth more than an hourly retry forever -- unless it is the answer for
  every file in the batch, which is a database pointed at an empty bucket rather
  than a library that rotted. That batch is deferred whole, which is the
  judgement `files.Collect` already makes before it deletes anything.
- **What a file is, is read rather than inferred** (#146). `internal/sniff` is a
  leaf package over a 512-byte window: it answers a MIME type and a `db.Kind`,
  or it answers nothing, and nothing is the answer that sends the question back
  to the name. Three callers had been guessing separately -- the type stored on
  a row, the kind an extractor works from, and the prefix a blob key is filed
  under -- so the table lives below all three rather than in any of them.

  Two things it has to know that the standard library does not. **ISOBMFF is one
  container for a photograph, a film and a track**, and only the brand after
  `ftyp` says which, so HEIC, AVIF, MP4, QuickTime and M4A are told apart by
  four bytes at offset 8. And **MPEG-TS has no header at all** -- a sync byte at
  the start of every 188-byte packet is the whole signature, which is why the
  window is 512 bytes and why `.ts` can be a TypeScript file without being
  mistaken for a recording.

  It refuses rather than guesses: an unknown ISOBMFF brand, an ASF file that
  could be audio or video, a buffer of noise the standard library would call
  text. A wrong answer from the bytes is worse than no answer, because the name
  at least says what somebody meant.

  What this does **not** change is the listing's offer of a thumbnail, which is
  still `thumb.CanThumbnail` over the name alone -- a page cannot read five
  hundred files to decide what to draw. So `.mts` and `.m2ts` are in that list
  by name and `.ts` is not.
- **Thumbnails are lazy, and they are blobs.** Generated on first request rather
  than on upload, because a phone backing up five hundred photos would otherwise
  pay a decode and a resize per PUT with the client waiting -- and because lazily
  is the only path that also covers files which arrived some other way, such as a
  bucket adopted in place.

  They are kept in the blob store under `derived/<blobkey>/<size>.jpg` and not in
  a cache of their own. A cache port with disk, database and Redis backends was
  the first design and it is wrong twice: a third pluggable seam is what
  principle 3 forbids, and Redis is named in principle 1 as a thing this project
  does not have. The store already satisfies every requirement -- a container
  with no volume loses nothing, deleting one regenerates it, and the key is a
  pure function of the original's.

  **That last property is what makes them collectable.** A derived object has no
  database row and never will, so the sweep in `internal/files` would delete
  every thumbnail an hour after it was made and the lazy path would generate it
  again, forever -- a treadmill with no symptom beyond a CPU graph. The key
  carries its parent's, so one rule covers both: a derived object is garbage
  exactly when the blob it was made from is. A `derived` table with a foreign key
  was the alternative, and it buys a guarantee for a migration and a query per
  thumbnail served.

  That rule is also what `dropBlob` reads forwards instead of backwards (#272):
  everything under `derived/<key>/` goes when `<key>` does, so a replaced
  photograph takes its pictures with it and a replaced film takes the segments
  re-encoded from it, which are gigabytes. One listing of a prefix holding two
  or three objects, against a day of keeping both.

  Sizes come from a fixed ladder, because the size is part of the key and an
  arbitrary one means an unbounded set of objects nothing asks for twice.

  **What Go cannot decode goes to ffmpeg, and that binary decodes and scales and
  nothing else** (#141). It hands back a rawvideo frame already reduced to the
  size asked for -- about 360 KB against the 48 MB a full 12 MP frame would push
  through a pipe -- and the JPEG is written by the same encoder every other
  thumbnail goes through. rawvideo carries no header, so the width is the one
  the scale filter was given and the height is arithmetic that has to divide
  exactly; a frame that does not is refused rather than guessed at.

  Three things follow that are easy to get wrong later. **Rotation is ffmpeg's
  job**: it reads the matrix in the container and inserts a transpose, which is
  the only reason that filter is in the build -- without it a portrait
  recording is not a sideways thumbnail, it is a failed one. **A video costs a
  copy of the whole file**, which is what #48 removed for probing an MP4 and
  cannot remove here, because a binary opens files and seeks in them; it is paid
  once per file and size, and then the derived blob answers. And **the list of
  extensions in `decodableByFFmpeg` mirrors the decoders in the recipe**, the
  same way `byExtension` mirrors the demuxers and with the same failure mode: an
  extension added on one side only is a broken thumbnail in production, not a
  broken build.

  **Both halves turn a picture the right way up** (#148). ffmpeg does it for
  what it decodes; for what Go decodes, `reduceTo` reads the EXIF tag off the
  head of the file -- the same ranged read the indexer and the cover reader
  make -- and turns the thumbnail after it has been reduced, which is a
  hundredth of the work of turning the original. The row keeps the value the
  file gave: a client that rotated what we serve would rotate it twice.

  **The generator has a version now, and it is `files.DerivedGeneration`**
  (#161). Raising it changes the key -- the number is on the front of the leaf,
  so `parentOf` still finds the parent by cutting at the last slash -- and that
  alone would only stop the old picture being served, leaving it on the disk for
  as long as its parent lived, which is the objection that kept the key a pure
  function of its parent's. So the sweep gained a second rule beside the first:
  **a derived object is garbage when its parent is gone, or when its leaf does
  not name the current generation.** A leaf naming none is stale too, which is
  what collects every picture made before this existed -- the sideways ones from
  before #148 and the black frames from before #149, on the first sweep after
  the upgrade.

  It is `media.Version` for the other half of this package, and the asymmetry it
  removes is exactly the one that paragraph names: one half could reach what it
  had already looked at and the other could not. It lives in `internal/files`
  because that is where the sweep reads it back, the same reason the rest of the
  shape does, and `TestTheGeneratorOutputHasNotMoved` is the mirror that makes
  somebody notice -- a digest of what comes out of `reduceTo`, which fails on
  the day the pixels move rather than a release later.

  What that costs, and it is the same cost as a version bump on the other side:
  the library is regenerated. Lazily, so nobody waits for all of it, but paced
  by whoever is browsing rather than by one worker -- a grid of a hundred
  photographs after an upgrade remakes a hundred thumbnails, one per CPU at a
  time.
  The day the reason to raise it is "the scaler is five per cent better" is the
  day to not raise it.

  **Two surfaces ask for them now**, and the second one changed the shape: a
  listing in the browser offers a picture for every row this build can decode,
  which is the photo grid `open` warned about when it said generating one twice
  costs nothing but generating five hundred at once is somebody's problem. It is
  answered from both ends -- the browser loads them lazily, and a semaphore
  bounds how many are decoded at a time, because a twelve-megapixel JPEG costs
  about fifty megabytes while it is being read. The bound is worked out from
  the machine (`internal/media/thumb/slots.go`, from the limits `internal/media/slots.go`
  reads off it): one decode per CPU, because
  decoding is CPU-bound and a second on the same core only adds its memory,
  and no more than 128 MiB each out of what is left past a 128 MiB reserve.
  The CPUs are `GOMAXPROCS`, which follows a cgroup's CPU limit but never goes
  below two; the memory is the cgroup's `memory.max`, or `MemTotal` where
  there is no cgroup limit, which is Fly's microVM. Measured: 256 MB and one
  CPU gives one, 384 MB and two gives two, and the number is logged at
  startup. Whether a file can have one is
  `thumb.CanThumbnail`, computed rather than stored: it is a property of the
  build, and the day the ffmpeg path lands every HEIC changes its answer without
  a byte moving.

  **The queue in front of those slots has a bottom and a deadline, and past
  either the answer is `media.ErrBusy`** -- which is the one "at capacity"
  sentinel, shared with the transcoder and the encoder in `internal/media/stream`
  because what every caller does with it is the same shape. Bounding the work was only half of it:
  the waiting was unbounded, so on the one-CPU instance -- where the memory
  brings the slots to one -- a grid of forty tiles put thirty-nine requests in
  a line, each holding a connection, while the only CPU was pegged for a
  minute and the listings behind them were slow too. The stall was the whole
  UI rather than one picture. The bottom is `decodeQueue`, four waiting per
  slot, derived from the slots so it follows the machine like everything else
  in `slots.go`; the deadline is ten seconds, and it is what catches a short
  queue in front of a slow decode. `/thumb/` and the two cover surfaces answer
  `503` with `Retry-After` rather than the `404` they answer for a file that
  has no picture: a `404` says there is none and a browser never asks again,
  and this is "not now".

  What it does **not** do is make the grid ask for fewer, which is the other
  half and is the client's: forty refusals is a page of broken images where
  forty slow ones was a page that eventually filled. Both the web UI and the
  app have to learn to back off and ask again, and until they do this is a
  bound on the damage rather than a fix for it.

  **What cannot be made is remembered, so it is not attempted again** (#338).
  Nothing was written down when a thumbnail failed, so every page view of a
  folder holding a file nothing here can decode -- an AV1 recording, since that
  decoder is deliberately out of the build while `.mp4` and `.mkv` are in
  `decodableByFFmpeg`; a truncated JPEG; a track whose head holds no picture,
  which is half a music library -- paid the spool and the ffmpeg run again, in
  one of the slots above. On the one-CPU instance that is the slot the
  photograph beside it was waiting for, which is why this is #324's problem as
  much as its own.

  The note is a derived object like the picture would have been: one per blob
  rather than one per size, since what failed is the decode and every size
  shares it, and holding the reason in words for whoever reads a data
  directory. **It is a `cache-` object**, so the sweep takes it a week after it
  was written whatever its parent is doing -- the one thing a verdict cannot
  know is whether the build that reached it is still this build, and the list
  of formats ffmpeg was compiled for is not in the key and could not be. A
  recipe that gains a decoder therefore un-refuses what needed it by itself,
  where a permanent note would have meant raising `DerivedGeneration` and
  regenerating a library of pictures that were never wrong. The price is one
  attempt per refused file per week, which is what makes it safe to be wrong
  here.

  **Only a verdict is written, which is #157's distinction on this side of the
  package**, and it needed the two halves that side already had: `runFFmpeg`
  now marks a process that ended on a signal as unreachable the way `runProbe`
  does -- the out-of-memory killer is what answers a 4K recording on the
  smallest instance, and it judges nothing -- and the decode reads through
  `storeReader`, because a bucket that stops answering halfway looks exactly
  like a file that does not decode once the decoder has rephrased it. A
  cancelled request and a blob the store does not have are not verdicts either.
  Each caller supplies the sentinel its note answers with, since a track with
  no picture inside it is a `404` from `getCoverArt` and a picture that will
  not decode is a `500` somebody should see.

  **What is known about a file's pictures is also a column now** (#341), and
  the two are not a duplicate of each other. The note above is one object per
  blob, which is the right shape for the generator and the wrong one for
  everybody else: a store answers one key at a time, so a listing of a hundred
  rows is a hundred HEADs on S3 and a pass over a library is one per file per
  pass. So `media` carries `thumb_state`, `thumb_blob_key`, `thumb_generation`
  and `thumb_at`, read in batch by `MediaStates` and walked by `PendingThumbs`
  -- which is the indexer's queue with the one piece it cannot borrow replaced:
  "indexed" is a row and a `LEFT JOIN` finds what is missing, while "has a
  picture" is a blob and nothing can join against the blob store.

  Three decisions in it are worth knowing here, and the rest is beside the
  columns in `0002_thumbs.sql`. It carries the **blob key** and not the etag,
  because what it describes is `derived/<blob key>/...` and an adopted row's
  etag is empty (#24). **`PutMedia` does not write it**, so raising
  `media.Version` re-reads a library without regenerating pictures that were
  never wrong. And **#338's week moved from the sweep into the query**: a
  refusal is offered again seven days after it was written, which is the same
  answer to the same thing a verdict cannot know, now reached without anything
  having to delete an object to cause it.

  **And the pass that fills it in is the indexer's second half** (#341),
  which is the shape rather than a second goroutine: the write announces the
  file, a query finds the rest, a verdict goes on the row either way. What
  stays rejected is what was rejected at the top of this section -- generating
  in the upload path, with the client waiting on a decode per `PUT`. Sharing
  the indexer's goroutine is also what keeps the two halves from bidding
  against each other for the one CPU a small instance has.

  **It loses to whoever is looking, by construction.** `Prepare` takes a
  decoder only when the counter in front of them is zero, so a picture is made
  with a CPU that was idle and never with the slot a grid is waiting for.
  There is no second semaphore and no priority: "is anybody else here" is a
  question that counter already answers. The batch is eight files, so a file
  that has just landed is indexed rather than queueing behind a long pass, and
  when a request does arrive the pass stands aside for a minute rather than
  until the hour's tick.

  **One decode, two sizes**, which is what it is worth over the lazy path: the
  decode is the cost and a second encode is a hundredth of it, so 96 and 300
  are made together. 1200 stays lazy, because it is one photograph at a time
  in the viewer, where a wait is a wait for the picture somebody is looking
  at -- and only of a HEIC, a TIFF or a RAW: a format every browser opens is
  shown as the original (#518), which costs no decode, no stored object and,
  revalidated by its ETag, no read of the store. On the ffmpeg path the frame comes back scaled to the larger of the two
  and the smaller is reduced from that, so those pixels are not bit for bit
  what a decode straight to 96 gives -- the same picture at the same size,
  against a second 4K decode to save a resize.

  **And one read of the store, for everything made of a photograph** (#519).
  On S3 every read is a request somebody pays for, and a new photograph cost
  ten: the indexer's sniff and EXIF, the decode's orientation and pixels --
  each a `Seek` back, which reopens the range -- the thumbnail SigLIP read
  back, and five HEADs asking whether pictures or a refusal note were already
  there. Now `thumb.Hold` reads a photograph under `maxThumbSource` into
  memory once, `IndexFileFrom` and `PrepareFrom` both read those bytes, and
  every `thumb.Reader` that wants the pixels gets them from the same decode,
  made as large as the largest reader asks (`Size`: the grid's 300 for SigLIP,
  1,600 for faces) -- `TestAPhotographIsReadOnce` counts one GET and nothing else. **The row is
  what says a picture is wanted**, not the store: the lazy path writes it
  down too (#341), so the HEADs were asking a question the row had answered,
  and what they protected against -- a picture made but not recorded -- now
  costs a decode rather than a request per file. A film is not held: it is
  read where it lies, over ranges, and the window its thumbnail needs is the
  other read.

  **And each size is reduced once per decode** (#668). Every reduction from
  the source walks all of its pixels -- 0.42 s for twelve megapixels, whatever
  the size made -- and a pass made four: 96, 300, 300 again for SigLIP and
  1,600 for faces. `decoded` remembers what it has made, and **the 96 is
  reduced from the 300, always**, whichever is asked for first, so its pixels
  do not depend on what else was wanted: 2 ms. A photograph's reductions went
  from 0.86 s to 0.44, and from 1.83 s to 0.98 with both readers on. The small
  picture is not bit for bit what it was, and `files.DerivedGeneration` was
  left alone on purpose -- the ones already made are the same picture.

  **Newest first, photographs before films**, by `sort_at`, the column the
  gallery already pages on: what somebody opens is the roll that just arrived.
  And a file that has just been written gets its picture there and then, out
  of the notice the indexer already takes -- the camera-roll case, where the
  phone that uploaded it is the one about to open the grid.

  It replaces nothing: the lazy path still answers for a bucket adopted in
  place, an import, a generation bump and any file opened before the pass
  reaches it. `STRATUS_THUMBS_AHEAD=off` turns it off and it is on by default,
  because what a personal cloud is judged on is the first look at its photo
  grid and what the pass spends is a CPU that was idle.

  **The one verdict a pass writes that a request does not** is for a file this
  build cannot read at all -- `CanThumbnail` false, which is a property of the
  build rather than of the file. A request writes nothing for it, because
  nothing was read; a pass has to, because its queue is ordered by date and
  limited, so an unreadable file at the head of it would be offered again on
  every batch for ever. What makes recording a property of the build safe is
  the same week as everything else here: the verdict goes stale and the file
  comes back.

  **A picture inside a track is read in Go rather than by ffmpeg**, and that is
  the same argument as EXIF: the storage port reads ranges, so a parser that
  seeks takes the first few kilobytes of a FLAC and stops, while ffmpeg needs a
  local file and would spool a 50 MB track out of a bucket to lift a 200 KB
  picture out of its head. It also keeps that binary honest as the thing for
  pixels Go cannot produce. FLAC's PICTURE block, ID3v2's APIC frame, MP4's
  covr atom and the `METADATA_BLOCK_PICTURE` comment of an Ogg stream cover a
  real library. The last is the same PICTURE block in base64, in a comment
  header that spans as many Ogg pages as the picture needs, so the pages are
  walked and the packet put back together off a ranged read like the rest --
  and it is what yt-dlp's `--embed-thumbnail` writes into every `.opus`, which
  made it most of the first library downloaded that way.
- **Outside sources are asked about the music library, and only when asked
  to** (#217). `internal/lookup` is a feature package with a pass in the
  indexer's shape: what is pending is a query -- an album with no row, a track
  with no row, a row whose time to ask again has come -- so nothing is
  enqueued, a restart loses nothing, and a library adopted or imported turns
  up on its own. Three services, chosen because none needs an account or a
  key: MusicBrainz for which record an album is, the Cover Art Archive for
  its front cover, LRCLIB for a track's words. The first cut and the decision
  behind it are on the issue; what was left out on purpose is fingerprinting
  (a binary in the image and CPU per file), Last.fm and the rest (a key per
  user), artist biographies (Wikipedia through Wikidata is two more services
  and a licence with attribution, a second decision), and **correcting tags**,
  which is refused rather than deferred: the tags are the truth every surface
  reads, music.go says there are no derived tables on purpose, and a layer of
  corrections over them would be exactly that.

  **Off by default, and that is principle 1 read outward.** A self-hosted
  server has to work with no route out, and `on` means artist, album and
  title tags leave the machine. The README says exactly what is sent to whom,
  which is the condition the setting was granted under.

  **Polite by construction.** One request a second to each service is what
  MusicBrainz publishes for an address and what the other two are given as a
  courtesy, held by a pacer per service rather than a token bucket (a pass is
  a loop and would spend any burst in its first second). Every request names
  this project and its repository in the `User-Agent`, which MusicBrainz
  requires of anybody it does not throttle. A 503 or a 429 **ends that
  service's half of the pass where it is** -- asking seven more times after
  one is how an agent gets blocked, and MusicBrainz turning the client away
  says nothing about LRCLIB -- and what was refused is asked again in an hour,
  what a source had nothing for in a month, and what was found never, until
  something loses it. **LRCLIB's 503 is the exception, and it was measured on
  the live service**: a track it does not hold is one it fetches from outside
  while answering, and "the server is busy" is what it says while that fetch
  is under way -- one title answered 503 and then 200 with its words minutes
  later, another 503 twice and then 404. So it is about the track and not the
  client, and the pass goes on; and it is **not an answer yet**, so the track
  is asked again in an hour plus up to half an hour of jitter, which keeps a
  batch that was busy together from coming due together. It was a month at
  first, like a 404, and that parked two thirds of the first real library
  behind answers an hour away; `0005_lyrics_busy.sql` brought those rows
  back. Its 429 is still a refusal. The other
  thing the first deploy showed is that **MusicBrainz's limit is per address
  and Fly's egress address is shared between tenants**, so a 503 from it can
  arrive with this server well inside its own second; the album waits an hour
  and the loop comes back for the rest of the batch a minute later rather
  than on the hour, which is the right price for a refusal that was about a
  moment.

  **An id in the tags is the album's own answer.** `media` carries the two
  MusicBrainz ids Picard writes, and an album that has one is not searched: a
  search can be wrong, and a wrong cover is worse than none -- which is also
  why a result under a score of ninety is not believed. A search is four
  questions at most: the artist as tagged, and when that finds nothing and
  the tag reads as several names ("A, B", "A feat. B"), the first of them --
  what a track ripped from a video site carries, and MusicBrainz files the
  record under the band. Then both again with the album's **edition** taken
  off the end of its title -- "(Deluxe)", "[Remastered]", ": Deluxe" --
  because the search is a phrase and a pressing's name finds nothing: on the
  first real library that was 20 of the 73 albums never identified, and 18 of
  them scored a hundred without it. Only words that name a pressing are
  taken off; "(Live)" or "(Remix)" is a record of its own with a cover of its
  own. `SearchVersion` 2 is what asked those albums again.

  **The cover is the second place `Thumbs.Cover` looks, and a derived object
  under one of the album's tracks.** After the folder, which somebody put
  there on purpose, and before the tag -- which it followed until a library
  downloaded with yt-dlp showed what that cost: a picture inside a track is
  as often the video's frame as the record's cover, and every album with a
  proper front cover drew a cropped still instead. Under a track because that is what the sweep collects by,
  so a deleted or replaced track takes the picture with it and nothing here
  needs a rule of its own. The row says which track, so any track of the
  album finds it; when the picture is gone -- the track was replaced and the
  sweep followed -- the read path tells the row and the next pass fetches it
  again under whichever track is first now. That is a write from a read
  path, the same one `record` already makes for a thumbnail's verdict.

  **What comes back is rows, never bytes in a file.** `album_lookups` is keyed
  like `tag_annotations`, an album being its album artist and name; `lyrics`
  hangs off the file like `track_annotations`, and carries the etag the words
  were fetched against so a replaced file is asked about again and a
  re-index is not. Both are read by the Subsonic adapter (`getLyricsBySongId`
  as the `songLyrics` extension and the old `getLyrics` by artist and title,
  which Substreamer asks for despite the extension, `getAlbumInfo2` with the id and nothing
  else) and by the album page, and written by nothing but the pass.
- **A photograph is found by what is in it, by a model that runs here**
  (#505). Google's SigLIP 2 base, chosen on a spike over 500 COCO photographs
  and thirty queries in Spanish and English -- 0.81 and 0.86 by average
  precision, against M-CLIP's 0.57 in Spanish -- because what a personal cloud
  is searched in is its owner's language, and the vectors have none: a photo is
  read once and found in any.

  **It runs in `stratus-embed`, a helper process, and not in this binary**,
  which is principle 5 read the way ffmpeg already reads it: inference in Go is
  either cgo or toys, and a binary beside ours keeps this one static.
  `build/embed` is ONNX Runtime's minimal build, linked statically against the
  operators the two towers and the face models use (`ops.config`) and nothing
  else, 9 MB, around a `main.cc` that decides nothing: a tensor in on stdin,
  every output of the graph out, in its order -- YuNet has twelve. One process
  per model, started by the first call and stopped ten minutes after the last,
  so the text tower lives while somebody searches and the vision tower while
  the pass runs. **A call is waited for two minutes and no longer** (#678):
  one that has not answered by then is a process that will not, which is
  killed and reported as `ErrUnavailable`, the failure the passes already put
  off. With no limit a helper that hung held the one goroutine every
  background pass shares for as long as the server ran, and nothing restarted
  it because nothing had panicked. A caller who leaves first is still a
  cancellation.

  **It is given a thread per CPU the server may use** (#669), as
  `STRATUS_EMBED_THREADS`, which it had always read and nobody had set: a
  first pass ran on one core whatever the machine had. `GOMAXPROCS`, so a
  container's limit counts and one CPU is one thread as before; a variable
  already in the environment is left alone, which is how a shared machine
  says fewer. Not a setting on the page, and not measured: no model was at
  hand. The thumbnail pass stays one decode at a time, since that is how it
  stands aside for whoever is looking.

  **The model is mapped, never loaded**, and that is what put it within a 512
  MB machine: the `.ort` format lets the session keep its weights where the
  file lies (`use_ort_model_bytes_for_initializers`, prepacking off), so the
  290 MB text tower costs 3 MB of anonymous memory and the pages it touches,
  which the kernel can take back -- and a query touches only the rows of the
  vocabulary it uses. Prepacking bought 7 % speed for 90 MB each.

  **Everything around the towers is Go, and bit-exact**: the Gemma tokenizer
  from a compact `tokenizer.bin` (the 33 MB JSON costs more to parse than the
  tower it feeds), checked id for id against Hugging Face's, and PIL's bilinear
  resize to the last fixed-point bit, because an int8 tower magnifies a level
  of difference into a vector at 0.995 of the right one.

  **What the int8 cost, and where it was paid.** Dynamic int8 took both towers
  to 0.54. The vision tower is static int8 calibrated on 64 other photographs
  (0.79, three times faster); the text tower is dynamic int8 except one matrix,
  `layers.0/mlp/fc2`, without which Spanish fell to 0.73 while English did not
  notice -- so that one stays fp32, and the 256k-token table is int8 per row.
  `build/embed/model` is the recipe, and its two runs give equal vectors but
  not equal bytes, which is why the asset is what is pinned.

  **The model is a release asset fetched on first use, as the demo's media
  are**: 348 MB nobody who leaves the setting off should download in every
  image. `embed.Lazy` fetches it into `<data>/models/` once something asks,
  verifies the SHA-256 the binary carries, unpacks only the names a bundle has,
  and answers `ErrFetching` meanwhile, which the pass waits out like somebody
  browsing. `STRATUS_EMBED_MODEL` is the door for an install with no route
  out, and is opened and never written. The bundle is converted once, for arm
  -- the conversion with nothing platform-specific in it -- and
  `media-tools.yml` holds the amd64 helper to the same vectors before it
  publishes it.

  **The face models are a second bundle, and taken as OpenCV ships them**
  (#519): YuNet (MIT) to find a face and its five landmarks, SFace (Apache
  2.0) for a 128-number vector of the face aligned on those, 36 MB fetched only
  when faces are on. Both fp32: OpenCV's int8 SFace put a face's vector at a
  median 0.975 of the float one's and as low as 0.82 on the spike's COCO faces,
  for a model that is nothing but a cosine against a threshold. Nobody says
  what SFace's weights were trained on -- the paper trains on CASIA-WebFace,
  VGGFace2 and MS-Celeb-1M, and opencv_zoo#313 asks and is unanswered -- and
  that was weighed and accepted for a single-user install; the bundle's
  `NOTICE` says it. `build/embed/model/faces.py` is the recipe: no training
  and no quantising, only SFace's weights taken out of its inputs, where they
  could not be folded, and the conversion to `.ort`.

  **Vectors are a table of their own, searched in Go.** `embeddings` hangs off
  media's key rather than adding 772 bytes to rows the indexer and the gallery
  walk; it carries the model and the blob key as the thumbnail columns do, so
  another model or an overwrite puts a photograph back in the queue. pgvector
  was weighed and is one engine of three behind a superuser, MySQL's `VECTOR`
  has no distance outside HeatWave, and SQLite's extension is C: a library of
  50,000 is 34 ms of brute force over int8, exact, from an index built on the
  first search and dropped ten minutes after the last. **A delete or a move
  makes the next search read the table again** (#679, `files.WithGone`):
  the index only ever grew, so a deleted photograph kept its place among the
  hits and the page came back short. Read again rather than forgotten by id,
  since a deletion is as often a folder and names none. It is the one ranked
  part of the search page, so it has no cursor; `semantic.Floor` is 0.06, from
  the spike's precision and recall.

  **A vector is read off the thumbnails' decode** (#519): `semantic.Service`
  is a `thumb.Reader`, so a photograph a thumbnail pass decodes is handed to
  it -- fitted in the grid's 300-pixel box, HEIC included, before it is
  written as a JPEG -- when `WantsEmbedding` says it still needs one. What no
  thumbnail pass will decode again is the content pass's own, through
  `thumb.Look`, which stands aside on the same "is anybody looking" the
  pictures ask. A refusal comes back in a week like theirs. It read the
  stored JPEG until then, and the model name grew `semantic.Pipeline` so the
  two kinds of vector are never in one index; on the spike's 500 photographs
  the change moved Spanish at `Floor` from 0.61/0.78 precision/recall to
  0.64/0.75, English not at all, and `SimilarFloor`'s answers by a tenth of a
  photograph.

  **The gallery's viewer shows the ten photographs most like one** (#514), its own
  vector the query and no model run. Two pictures are far closer than a
  picture and words -- unrelated COCO photographs reach 0.79 at the 99th
  percentile, three photographs of horses 0.79 to 0.80 -- so
  `semantic.SimilarFloor` is 0.77 and not `Floor`: low enough for the
  horses after the helper's int8 rounding, high enough that a photograph with
  nothing like it shows nothing.

- **Faces are found and grouped into people, opt-in and here** (#519).
  `internal/faces` is a third `thumb.Reader` beside the thumbnails and
  SigLIP, so a new photograph still costs one read of the store: YuNet finds
  faces in the decode fitted in its 640 square, each face is turned onto
  SFace's five-point template by a similarity fitted in Go and sampled from
  the 1,600-pixel picture (reduced first when the face would be read off a
  sparse grid), and SFace's 128 numbers are kept int8 as SigLIP's are. Go and
  OpenCV's Python pipeline agree to a median cosine of 0.998 on LFW, once the
  picture is enlarged to the square as OpenCV's is -- not enlarging it was
  0.957. A face also gets a 160-pixel picture, a derived blob beside the
  thumbnails so the sweep takes it with the photograph.

  **Grouping is a round of its own, not a step of each photograph**, because
  it reads every face: `Group` runs when the pass has finished or every 256
  new faces, puts a loose face under the person whose average face it is
  closest to at 0.5 or more, links what is left pair by pair at 0.55, and
  makes somebody of any group of three. Measured on LFW (6,711 faces of 610
  people, 1,496 strangers): 7 of 604 groups mixed two people and a stranger
  was put with somebody once in 250; against the nearest face rather than an
  average, one look-alike linked two people: at 0.45 and 0.5 that mixed 61
  groups where the average mixed 35. It only
  ever fills `person_id IS NULL`, which is what keeps a merge or a name made by
  hand from being undone by the next round.

  **A wrong face is taken out of somebody, and kept out** (#525):
  `face_exclusions` holds a face and a person it is not, which `AssignFaces`
  refuses in SQL and `group` skips when it picks the nearest average -- so the
  face is loose and can still join the second nearest, or seed somebody new.
  Clearing `person_id` alone would not do, since the next round would put it
  straight back. A table and not a column, because a face can be taken out of
  one person and then out of whoever it joins next; it cascades from both
  keys, so a face found again in new bytes starts clean, and a merge carries
  `from`'s exclusions to `into`. It costs one read of the table per round.

  **Off means deleted**, and that is the loop's promise rather than the
  setting's: `faces.Forget` deletes the pictures and then every face, scan and
  person whenever the loop comes round with the switch off, at startup too,
  so a restart or a restored database cannot leave them behind. Names are
  biometric data's labels and go with it. A person is addressed by
  `faces.Names` -- the name when it is theirs alone, the name and id when it
  is shared, `Person <id>` unnamed -- one segment, because `/people/<name>/`
  is a WebDAV collection as well as the page: `faces.Tree` is the people as
  folders of the photographs they are in, named by internal/timeline's rule,
  and both the mount and the pages resolve through it. **A person's picture
  is `?cover` on that address**, an album's cover's twin and for its reason
  -- derived, so not a name in the folder -- which is what lets a WebDAV
  client draw a person without `/face/<id>`, and what the pages' tiles use
  too. Not immutable like a face's crop, since a merge changes which face it
  is; the ETag names the face. It is empty rather
  than gone while faces are off, since the root lists it either way. The models are
  OpenCV Zoo's (see the bundle paragraph above, and the README for what was
  weighed about SFace's training data).
- **A track is transcoded when a client asks, by one ffmpeg per playback**
  (#50). Three pieces, and each is where it is for a reason.

  **The decision is `stream.Decide`, and nothing else decides.** The facts of
  the file on one side (#197), the request on the other, a `Plan` out: the
  original whenever it already satisfies what was asked, `format=raw` always,
  and a transcode that never claims more than the file has -- no bitrate above
  the source's, no lossless file made from a lossy one, no rate or channels
  that were not there. OpenSubsonic's `stream` is the first caller, its
  transcoding extension the second and DLNA the third, which is why the policy
  is not written inside any of them.

  **ffmpeg reads the blob over HTTP from `127.0.0.1`**, and that is what the
  network protocols in the ffmpeg build are for. A pipe cannot seek, and an
  m4a with its `moov` at the end cannot be read from one at all; a copy on disk
  is what #48 spent its time removing. `stream.Loopback` serves one file per
  token through the same `http.ServeContent` the protocol surfaces use, the
  token lives as long as the transcode (ffmpeg makes several requests to seek),
  and it listens nowhere but the loopback interface -- so it is not a surface,
  and it works for a bucket as well as a disk. `-protocol_whitelist http,tcp`
  keeps a hostile container from sending ffmpeg anywhere else.

  **A transcode cannot be ranged**, because its length is not known until it
  is over: it goes out with `Accept-Ranges: none`, `timeOffset` is how a
  client seeks (`-ss` before `-i`, and the `transcodeOffset` extension says
  so), and `estimateContentLength` is honoured by cutting the body to the
  length announced.

  **The `transcoding` extension asks the same question another way**, and
  `stream.DecideFor` answers it: a client sends what it plays as it is, the
  formats it takes a transcode in and limits per codec, and the server
  chooses. The model is the payload's, field for field, because a DLNA
  renderer's protocolInfo will come down to the same thing; Subsonic only
  parses. Where the specification leaves room it does what Navidrome does: a
  limitation not marked `required` never stops direct play, and a transcode
  profile that could only be met by raising something is skipped.
  `transcodeParams` is the Plan written out and **unsigned** -- the stream is
  authenticated like any call and can name nothing `stream` could not -- and
  `PlanFromParams` refuses anything the decision could not have produced. An
  MP4 target goes out fragmented, which is the only MP4 a response can carry.

  **A film is offered as HLS, remuxed and never re-encoded**, for what a
  player cannot take as it is. Re-encoding video is the one job a Raspberry Pi
  cannot do at any useful speed, so the picture is copied into MPEG-TS and only
  the sound is changed, to stereo AAC, when it is AC-3, DTS or another a
  television will not decode -- the commonest reason a film does not play,
  after the Matroska box itself. `stream.RemuxFor` takes H.264 and HEVC and
  refuses the rest, and the caller offers those as they are.

  **Every segment is its own ffmpeg, and there is no session.** A copied
  segment must open on a keyframe, and every container this reads keeps an
  index of them (`keyframes.go`: an MP4's sample table with its composition
  offsets and edit list, as ffmpeg moves them; a Matroska file's Cues, found
  through the SeekHead), so the VOD playlist is written whole before anything
  runs, and each segment's name carries everything needed to make it. Seeking,
  resuming and parallel fetches are just requests, and nothing is written to
  disk or left behind. Three things make the segments meet exactly, each
  measured on the fixtures and held by `TestSegmentsAreContiguous`: ffmpeg cuts
  a copied stream by decode time, so a segment ends on a **frame count** (exact
  from an MP4's sample numbers, from DefaultDuration in Matroska, and a film
  with neither is not segmented); it moves a seek back by 3/23 s in a film with
  B-frames, so the seek is **aimed past the keyframe**, by up to 150 ms and
  never as far as the next; and the muxer shifts only the first segment for
  its negative decode time, so **every segment is offset by the same ten
  seconds**. TS rather than fMP4 because a TS segment stands alone.

  **A picture a player cannot decode is also offered re-encoded** --
  `stream.Encoder`, 1080p eight-bit H.264 with libx264 -- and `index.m3u8`
  becomes a master playlist over `copy.m3u8` and `h264.m3u8`, each declaring
  its CODECS, so the player picks what it decodes: HLS's own negotiation, and
  nothing here has to know the device. Re-encoded segments are a fixed six
  seconds, since re-encoding makes its own keyframe and an exact seek decodes
  forward to it; each is kept as a derived blob named `cache-`, which the sweep
  collects a week after it was written whatever its parent is doing, because
  a film re-encoded is gigabytes. **Only what an ffmpeg that finished wrote
  is kept** (#660): a process that dies closes its pipe like one that is done,
  so the end of ffmpeg's output is an error unless its exit status agrees --
  in the one reader all three uses share -- and half a segment is no longer
  stored to be served for the week. **HDR is tone-mapped to SDR**, HLG and PQ,
  with the colour the indexer read declared by `setparams` -- zscale finds no
  path from a frame whose colour is unstated -- and Dolby Vision profile 5 is
  not offered. The box turns with the picture, so an upright phone film stays
  1080x1920. `STRATUS_VIDEO_TRANSCODE` is auto by default, which is on from
  four CPUs: below that libx264 falls behind the film, and a stalling player
  is worse than a remux refused at once.

  **HLS is served at the file's own URL**, `?hls=index.m3u8` and a segment's
  name, behind the gate that serves the file -- a session, or a share link's
  signature, which the playlist writes onto every segment's address because a
  Chromecast fetches them itself and can send nothing else. Playlist and
  segments carry `Access-Control-Allow-Origin: *`, which the receiver
  requires; the gate is the signature, and a wildcard never admits a cookie.

  **The film's WebDAV address is the same one** since #279, so there is
  nothing to mount twice: `?hls=` is a `GET`, and a `GET` on `/files/` is the
  browser half, which is where this handler already lived. `web.HLS` and the
  `hlsOr` that used to route to it under `/dav/` are gone with the second
  prefix they existed for. The app casts from the URL it browses, and that is
  now the protocol surface as well.

  **How many run at once comes from the machine**, like the thumbnails: four
  per CPU, because a transcode encodes faster than anybody listens and spends
  the track waiting on the client, and 32 MiB each out of the memory past the
  reserve, against seven measured. When every slot is taken `stream` sends the
  original, since a larger file that plays beats an error nobody reads -- the
  errors on that endpoint are XML a player does not parse.

- **The scaler is ours, `thumb.Scale`, and it is x/image's Catmull-Rom to the
  bit** (#530). x/image ran the horizontal pass over the whole picture into
  float64s before the vertical one -- 154 MB to fit a 12 MP photograph in the
  faces' 1,600 pixels, which put a 512 MB instance in swap -- so the same
  arithmetic runs a source row at a time over a ring of the rows under the
  kernel: 3 MB, and a quarter faster. Copied rather than approximated because
  every thumbnail, vector and face already stored was made by x/image's, and a
  test compares the two pixel for pixel; x/image stays a test dependency for
  that and is no longer linked. JPEG and PNG are decoded and encoded by the
  stdlib, and GIF decoded; HEIC and video frames need the ffmpeg above, so a format is either
  read in-process or refused honestly, never read badly.
- **litmus is the canary, and it is the only test here that did not come from
  our own understanding** (#173). Everything else in this repository was
  written from the same reading of WebDAV as the code, so it agrees with the
  code by construction. litmus is a 2011 C suite by the people who wrote the
  reference implementations, and it has no opinion about what we meant: its
  first run found a `SQLITE_BUSY` under two concurrent writers that every test
  here had missed (#183).

  Built rather than installed, in `build/litmus`, because there is no image, no
  release on any forge and no package worth pinning -- the last release is a
  tarball on a web page, so the source is pinned by digest the way ffmpeg's is.
  Debian and not Alpine, unlike the other two: it carries its own `getopt` for
  systems without one, and on musl that collides. It never ships.

  **Each suite is held to the number it passes today**, and that number is the
  point. `basic`, `copymove` and `http` pass whole. `props` passes 10 of 14 --
  `PROPPATCH` is refused, because there are no dead properties here. `locks`
  passes 29 of 33, and it went from 17 the day locking became real (#174):
  what is left is `PROPPATCH` twice, a shared lock and a `LOCK` on a path with
  nothing at it, each refused on purpose. A suite that passes fewer is a
  regression and fails the build; one that passes more is a number to raise in
  a commit, with the reason. That is the same
  discipline as `deps.allow` and the coverage floors, and it is what keeps
  "known gap" from becoming "silently excluded".
- **Locking is real, and what made it possible was already linked** (#174).
  `LOCK` used to answer with a token nothing recorded, because Finder will not
  mount a share read-write against a class 1 server (#3) and the state looked
  like a table. It is not a table: `golang.org/x/net/webdav` arrived for
  `PROPFIND` (#136) and brought a `LockSystem` with it.

  **The lock system is an interface, and it is this package's own now.**
  `xnet.LockSystem` is four methods and was the seam for as long as the locks
  lived in the process. They are rows (#243), and the interface in
  `internal/dav/locks.go` is those same four methods with two things the
  library's could not carry: a `context.Context`, because a lock is a query now
  and a query belongs to the request that caused it, and a `Covers` that asks
  whether a token names a live lock over a path -- which x/net's interface can
  only answer by claiming the lock and giving it straight back.

  The interface outlived the reason it was widened, and that is fine: it is
  what let the storage underneath be swapped twice without the enforcement
  moving a line. There is still one implementation and deliberately no second.

  **In memory, and this is the second time that was decided** (#192). The
  argument was always that a lock is a claim with a timeout measured in
  minutes, and a restart forgetting one costs a client a retry -- the same
  trade the signed session makes. #243 overruled it for one reason: the server
  advertises class 2 to everybody, and with two instances on one database
  `423 Locked` would have been true of one of them and false of the other.
  This server runs as one process by design, so that reason is gone and the
  two tables went with it.

  **What the table cost, and what came back by removing it.** memLS marks a
  node held while a request runs and a held node cannot expire; a row cannot
  copy the second half, because nothing frees a row whose process died. So a
  hold carried a holder and an expiry, a request in flight renewed it every 40
  seconds, and a process killed mid-`PUT` left that one path answering `423`
  for up to a minute. None of that exists now: a held node dies with the
  process that held it. The two tables, the lease, the heartbeat, the port's
  `db.Locks`, its three driver implementations and its conformance suite are
  about two thousand lines that are not there any more.

  **One thing was left behind by that removal, and it was a bug** (#677).
  The lock a write with no `If` takes for itself is a created lock and not a
  held node, and it kept the row's one-minute lease after the heartbeat that
  renewed it had gone: a `PUT` longer than a minute lost its own lock and a
  second writer was let in over it. It has no timeout now -- the one lock
  that may have none, by `ForTheRequest` -- since the request ending gives it
  back and the process dying takes it along. A client's `LOCK` with no
  timeout is still refused.

  It also took `lock_guard` with it (#244), which existed because two creations
  that cover each other could both commit at `READ COMMITTED` -- a race between
  two transactions, and there are no transactions in a map.

  **What was kept is the half that litmus measures.** Enforcement is #174's and
  is untouched: the `If` header, the tagged lists, the `Not` and `ETag`
  conditions, and the lock a write takes on itself. litmus stays at 29 of 33,
  which is the number to watch if this is ever reconsidered -- it was 29 on
  memLS before the table and it is 29 after it.

  **The `If` header parser is vendored, and that is the expensive part.** RFC
  4918 10.4 is the gnarliest grammar in the specification and x/net keeps its
  parser unexported: 173 lines with a lexer of its own.
  `internal/dav/ifheader.go` is that file copied byte for byte, package clause
  aside, with
  its 322 lines of upstream tests beside it -- because a lock is the one place
  a parser bug is a silent authorisation failure, and a fresh parser would be
  our own bugs there. What it costs is stated in its header: it is Go source
  rather than an asset, so `deps.allow` cannot see it, no upstream fix arrives
  on its own, and it is ours from now on. `.golangci.yml` excludes both files,
  because linting a copy is how it stops being one.

  **Enforcement is ours, and it is not x/net's** -- that library enforces locks
  inside handlers which serve nothing here. `internal/dav/locks.go` is the
  third thing in this package that reads a request before the library does,
  after `depth.go` and `signed.go`, and it differs from x/net in three places
  that were each found by litmus or by reading its source:

  - **A tagged list has to be about this request.** x/net confirms the
    conditions against the resource named in the tag and then lets the request
    through, so a client holding a lock of its own anywhere could name it and
    walk past somebody else's. Here the tag has to name what is being written
    or a collection above it -- which is also how a client submits the token of
    a folder it locked while writing a file inside, the shape litmus's
    `lock_collection` uses.
  - **A destination that nobody has locked is not an error.** x/net asks for
    every named resource to be covered by a claimed lock, which makes a `MOVE`
    onto a free path impossible for the client holding the source. What the
    other end has to be is not somebody else's, and a brief lock for the length
    of the request is how that is asked -- the same trick as the no-`If` case.
  - **`Not` and `ETag` conditions are evaluated.** The lock system ignores both
    -- a `TODO` in its own source -- and says only whether some token can claim
    a lock here. So `If: (<token> ["etag"])`, a client saying "only if the bytes
    are still these", would be a precondition nobody checked: the same quiet lie
    as a lock nothing records, one layer along. `fail_complex_cond_put` is what
    catches it.

  Two smaller things are deliberate. A token goes out as
  `opaquelocktoken:<n>` because RFC 4918 6.5 says a lock token is a URI and
  `memLS` hands back a bare integer; it is **not** made unguessable, and that
  is not an oversight -- anybody who can take a lock is shown the shape of
  them, and anybody who cannot take one cannot write either. And a shared lock
  is refused with `501` rather than granted as an exclusive one, which is what
  `supportedlock` has been advertising all along.

- **Text answers are compressed, and it is the composition root that does it**
  (#178). `internal/app/compress.go` wraps the whole mux, inside the request log
  so the bytes it counts are the bytes that went out.

  The measurement is the argument: a `PROPFIND` of two hundred files is 138 KB
  of XML and gzip takes it to 3.2 KB, because a multistatus is the same forty
  tags repeated and that is the best case deflate has. The issue behind it was
  filed about the namespace declaration repeated on every element -- a fifth of
  the document when it was measured against emersion, and 2% of it once
  PROPFIND moved to x/net (#136), which is a good reminder that a measurement
  has a date on it. Compressed, that 2% is worth nothing at all, and the
  thousand lines of multistatus writer it would have taken to recover stay
  unwritten.

  **There is no reverse proxy to do it for us**, which is principle 1 read from
  the other side: the thing that would normally compress -- nginx, Caddy, a CDN
  -- is exactly what "one binary, one container" says we do not deploy.

  Three rules in it are correctness rather than preference, and each has a test:
  a partial response is never compressed, because `Content-Range` counts bytes
  of the original representation and video seeking is made of these; a response
  that already carries a `Content-Encoding` is left alone; and a strong `ETag`
  on a compressed answer is weakened, since it names a representation and this
  is a different one. `Vary: Accept-Encoding` goes on every answer to a client
  that asked, including the ones we decline to compress, or a cache in front
  hands the gzipped body to somebody who cannot read it.

  **The gate is the content type, not the route.** A photograph, a video and a
  track are already compressed, so trying is pure cost -- and doing it by type
  means a surface added later is covered without anybody remembering to.

  BREACH was considered and does not apply here, which is worth writing down
  before somebody makes it apply: it needs a secret in the response body beside
  attacker-influenced content, and there is none -- the session is a cookie and
  CSRF is `SameSite` plus `CrossOriginProtection`, so no page carries a token.
  The day a form grows one is the day this paragraph is a problem.

- **Adopting a Nextcloud instance is rows and nothing else** (#24), and the
  decision that made it possible was taken years before the code: a blob key is
  opaque, so the objects keep the names Nextcloud gave them and the migration
  never touches a byte. `stratus import nextcloud` is the whole of it, a
  subcommand rather than a second binary because the binary already loads the
  configuration it needs and principle 1 is about what gets deployed.

  **The survey is what it does by default**, which is the dry run being the
  default rather than a flag somebody has to remember. The thing worth knowing
  first is whether the database and the bucket still agree -- Nextcloud's own
  well-known failure is that they drift -- and `--write` runs it again on its
  way rather than trusting that somebody did.

  Four decisions in it are worth keeping:

  - **It reads all three engines**, because Nextcloud runs on all three and
    they are the three this server already speaks, so the drivers were linked
    in anyway. What that cost was one placeholder -- `?` against `$1`, and
    there is exactly one bound parameter in the package -- and the depguard
    exemption that already existed for SQLite widened to its two siblings.
    Read-only is kept honestly rather than promised: `mode=ro` on SQLite, and a
    read-only transaction on the other two, which also buys one consistent
    picture of a filecache somebody may still be writing to.
  - **The rows carry no ETag.** Nextcloud has no hash of the content to hand
    over -- `checksum` is empty unless a client volunteered one, and its `etag`
    is a change token -- and an ETag here *means* SHA-256 of the bytes. Writing
    its token into that column would be a lie `If-Match` would act on, so the
    honest import writes nothing and WebDAV synthesises a validator from the
    size and the mtime, which is the state the app already knows how to treat
    as "cannot verify". `--etag` buys the real one for the price of reading the
    library out of the bucket once.
  - **A taken path is skipped, never replaced**, which is what makes an
    interrupted migration finishable by running it again. An import is not a
    write: the row that is there was put there by somebody.
  - **The survey counts the other side of the bucket too.** The sweep lists the
    whole store and trashes what no row claims, so everything the import does
    not adopt -- versions, trash, another user, `appdata` -- is on a thirty-day
    clock from the first pass. That is usually what a migration wants and never
    what it wants to discover a month later, so the number is said before
    anything is written.

- **Principle 5 is a gate, not an intention.** `deps.allow` lists every module
  linked into the binary and `scripts/smoke.sh` checks it against the shipped
  one, so a transitive arrival is a line in a diff. `depguard` is the other half
  and answers a different question: it forbids a handful of imports by name in
  *our* code, while this counts what actually ends up in the artifact --
  including the parsers a client library drags in and the `github.com/pkg/errors`
  that `depguard` forbids us and `imagemeta` ships anyway.

  Module names without versions: Dependabot bumps one every week, and a gate
  that failed on each would be turned off by the second month. A bump that drags
  something new in still shows, because the list changes.
- **Errors reach Sentry by being logged, and by no other route** (#222).
  `internal/report` is a `slog.Handler` wrapped around the JSON one when
  `STRATUS_SENTRY_DSN` is set, and it sends every record at error level:
  the message is the issue's title, the `err` attribute its subtitle, and the
  stack is whoever logged with slog's frames cut off, because Sentry groups on
  it. No call site knows Sentry exists -- `depguard` keeps it that way -- so an
  error logged tomorrow is reported without anybody remembering to.

  A panic becomes such a line in two places, since nothing else would log it
  as JSON: `recoverPanics` around the whole handler, which then aborts the
  connection as net/http would have, and `keepRunning` around each background
  loop, which starts it again a minute later rather than letting one bad file
  take the process down. Inside a recover the SDK cuts the stack at the panic,
  so the issue points at the line that panicked.

  **A file that panics a reader is a verdict on the file, not a loop
  restarted** (#659). `keepRunning` alone meant the pass came back with the
  same file at the head of its queue, and the indexing, the pictures, the
  content and the faces all hang off that one loop. So the extraction
  (`Indexer.read`) and the decode in `internal/media/thumb` (`guarded`) each
  recover around one file: the row says it panicked, or the thumbnail is
  refused like any other the build cannot draw, and the stack is logged
  there. A reader handed a picture that panics is its own failure and writes
  nothing about the file. `keepRunning` is still under them, for what is not
  one file's.

  **The budget is ours because the free tier has none to set**: the same
  message and error once an hour, thirty events an hour in all. It is off by
  default, which for a self-hosted binary is the only acceptable default -- the
  report carries paths out of somebody's library.
- Config over convention: sane defaults, everything overridable by env var.
- Web UI: `html/template`, Bootstrap and htmx vendored and `//go:embed`ed. No
  JavaScript toolchain, no custom CSS. Bootstrap 5.3.8 is in, CSS and its
  prebuilt bundle both, and htmx 2.0.10 beside it, byte for byte as published
  and with the checksums recorded beside the `//go:embed`. Each carries its own
  version in its asset path, which is what lets the cache header say
  `immutable`.

  It costs 4 MB of binary -- three of them `html/template`, a third of one the
  vendored assets and 50 KB of that htmx -- which is the whole reason
  `scripts/smoke.sh` carries a size budget: the number moved because a decision
  moved it.
- **Four deploy manifests: Render's, Fly's, Coolify's and Compute Engine's** (#13, #177). `render.yaml` is
  the one with a button: a web service on the
  published image and a disk at `/data`. The three platforms a Go binary is
  usually pushed to are excluded on purpose -- Vercel, Netlify and Cloud Run are
  stateless and scale to zero, which kills the indexer goroutine and forces S3
  plus a hosted database before anything works -- and Fly has no button to
  offer, so it gets the next best thing (#177): the root `fly.toml` is written
  for `fly launch --from <repo> --copy-config`, which is the one place launch
  looks. The demo's lives at `deploy/demo/fly.toml`, out of the root so launch
  can never find it, and is deployed with `--config` by
  `scripts/demo-reset.sh`. The two are never merged: one is somebody's library
  and the other is a throwaway open to anybody and emptied every hour.
  Coolify's is `deploy/coolify/compose.yaml`, apart from the root
  `compose.yaml` because that one builds the image and binds `./data` for
  development, while this one runs what CI publishes on a named volume.
  Google Cloud gets Compute Engine rather than Cloud Run, for the free tier's
  e2-micro: `deploy/gce/cloud-init.yaml` is user-data for Container-Optimized
  OS, two systemd units running the image and Caddy -- TLS on the VM, since
  Google's load balancer costs more than the rest of the bill -- with the
  credentials and the domain in instance metadata so the file is the same for
  everybody. Not `create-with-container`, whose agent was shut down in July
  2026. The free tier's catch is 1 GB of egress a month, and `gce.md` leads
  with it.

  **The deploy pages live in `doc/deploy/` and the README links them**, because
  the quickstart is read in the first five minutes and a platform's cost,
  region and upgrade story are not what somebody is reading it for. Four are
  per-platform (`render.md`, `fly.md`, `coolify.md`, `gce.md`) and two per-seam
  (`s3.md`, `database.md`), which is the same split the code has: who sells a
  bucket is not a property of who runs the container, and a page per platform
  listing every provider would be the same list three times.

  **A Render Blueprint cannot ask for an optional setting.** An `envVars` entry
  is either prompted and required (`sync: false`) or fixed in the file; there is
  no editable default and no help text in the form, and a value in the file is
  re-imposed on every Blueprint sync. So the manifest names `PORT` and the two
  credentials and nothing else: everything a dashboard variable could set is
  left unnamed, which is exactly what keeps a dashboard variable from being
  overwritten.

  What made a button possible at all is the password being held as configured:
  no platform can compute a bcrypt hash in its own form, so a hashed one meant
  a laptop and a terminal before the first boot.

  **The thing to check on any platform added here is who owns the mount.** The
  image runs as 65532, and a platform that hands it a root-owned volume
  produces a server that refuses to start with a message about `/data` and no
  obvious cause. **Docker's fresh named volume is no longer one of them**
  (#177): it takes the ownership of the directory it is mounted over, so the
  image carries an empty `/data` owned by 65532 -- which is what made Coolify
  work, and a plain `docker run -v name:/data` with it. Railway is the platform
  this does not reach: its volumes arrive root-owned whatever the image says,
  and its answer is running as root. Fly reads
  the image's user and mounts accordingly; that is a property of the platform,
  not of the manifest, so it is answered by deploying rather than by reading --
  which the demo's own volume has now done (#238), and a paid Render service
  with a disk as well (#190).
