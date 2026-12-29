#!/usr/bin/env bash
#
# Puts the demo media into an instance, over the same WebDAV any client speaks.
#
# The test instance is emptied on every deploy and every hour -- its data is in
# memory, and the machine's entrypoint starts the server again on an empty
# directory (deploy/demo/entrypoint.sh) -- so it starts
# with an empty tree, an indexer with nothing to read and a music library with no
# artists in it. This fills it in again: five photographs with their EXIF, seven
# portraits of two people for the faces, two tagged tracks with a cover, and
# fifteen seconds of video in nine containers and codecs, each there for a
# different thing a server has to do with a film (scripts/demo/CREDITS.md).
#
# And contacts, events and two films' subtitles, which are text written inline
# below rather than media in the bundle.
#
# And a playlist, which is not in the bundle and cannot be: /playlists/ is a
# read-only mount of rows the database holds, so the only way to make one is
# the way a client does, over OpenSubsonic.
#
# The media is a release asset rather than a directory in this repository: the
# whole clone is 6.6 MB and the bundle is 20.5, which is not a weight to carry
# in every clone forever. scripts/demo/SHA256SUMS pins the bytes; the attribution
# is in scripts/demo/CREDITS.md and travels inside the tarball as well.
#
#   STRATUS_USERNAME=demo STRATUS_PASSWORD=... scripts/seed-demo.sh https://host
#   make demo BASE=http://localhost:8080
#
# SEED_BUNDLE names a copy of the bundle already on disk, which is how the
# demo's own image seeds itself when it starts (deploy/demo/Dockerfile).
#
# Running it twice is safe: every write is a PUT of the same bytes to the same
# name, and the playlist is only made when it is not there. The reset relies
# on that, seeding from outside an instance that has just seeded itself.
#
# It ends by asking the server what it just did: the listing, the artist, the
# cover and a range request. That makes it the one check this project runs
# against something deployed rather than against an image on the build machine.

set -euo pipefail

BASE="${1:-${BASE:-http://localhost:8080}}"
BASE="${BASE%/}"
USER="${STRATUS_USERNAME:?set STRATUS_USERNAME}"
PASS="${STRATUS_PASSWORD:?set STRATUS_PASSWORD}"

TAG="demo-media-v4"
BUNDLE="$TAG.tar.gz"
URL="https://github.com/stratus-private-cloud/stratus-backend/releases/download/$TAG/$BUNDLE"
HERE="$(cd "$(dirname "$0")" && pwd)"

green() { printf '\033[32m%s\033[0m' "$1"; }
red()   { printf '\033[31m%s\033[0m' "$1"; }
ok()    { printf '  %s %s\n' "$(green ✓)" "$1"; }
die()   { printf '  %s %s\n' "$(red ✗)" "$1" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Percent-encoding by hand, over bytes: a name with a space in it is a URL a
# client has to be able to follow, and "Kevin MacLeod/Stratus demo" is in there
# precisely because that is the interesting case.
encode() {
	local LC_ALL=C s="$1" out="" i c
	for ((i = 0; i < ${#s}; i++)); do
		c="${s:i:1}"
		case "$c" in
		[a-zA-Z0-9._~/-]) out+="$c" ;;
		*) printf -v c '%%%02X' "'$c"; out+="$c" ;;
		esac
	done
	printf '%s' "$out"
}

content_type() {
	case "${1##*.}" in
	jpg | jpeg) printf 'image/jpeg' ;;
	png) printf 'image/png' ;;
	mp3) printf 'audio/mpeg' ;;
	mp4) printf 'video/mp4' ;;
	mov) printf 'video/quicktime' ;;
	mkv) printf 'video/x-matroska' ;;
	webm) printf 'video/webm' ;;
	ts) printf 'video/mp2t' ;;
	avi) printf 'video/x-msvideo' ;;
	md) printf 'text/markdown; charset=utf-8' ;;
	*) printf 'application/octet-stream' ;;
	esac
}

dav() { curl -fsS -u "$USER:$PASS" "$@"; }

# OpenSubsonic does not use Basic: it authenticates per request from the query
# string, and every answer -- errors included -- is an HTTP 200 with the reason
# inside it. Both facts are the protocol's, and both have to be honoured here or
# this script waits out its deadline reading refusals.
SALT="seed$$"
TOKEN="$(printf '%s' "$PASS$SALT" | md5sum | cut -d' ' -f1)"
rest() {
	local method="$1"; shift
	local body
	body="$(curl -fsS "$BASE/rest/$method.view?c=seed-demo&f=xml&v=1.16.1&u=$(encode "$USER")&t=$TOKEN&s=$SALT&$*" || true)"
	case "$body" in
	*'status="failed"'*) die "$method: $(sed -n 's/.*message="\([^"]*\)".*/\1/p' <<<"$body")" ;;
	esac
	printf '%s' "$body"
}

printf '\n\033[1mFetching\033[0m\n'
if [ -n "${SEED_BUNDLE:-}" ]; then
	cp "$SEED_BUNDLE" "$work/$BUNDLE" || die "could not read $SEED_BUNDLE"
else
	curl -fsSL -o "$work/$BUNDLE" "$URL" || die "could not download $URL"
fi
(cd "$work" && sha256sum -c "$HERE/demo/SHA256SUMS" >/dev/null 2>&1) ||
	die "$BUNDLE does not match scripts/demo/SHA256SUMS"
ok "$BUNDLE, and it is the bundle SHA256SUMS names"

mkdir -p "$work/media"
tar -xzf "$work/$BUNDLE" -C "$work/media"
files="$(cd "$work/media" && find . -type f | sed 's|^\./||' | sort)"
count="$(wc -l <<<"$files")"

printf '\n\033[1mUploading to %s\033[0m\n' "$BASE"
# Collections first, parents before children: MKCOL makes one directory, not a
# path, and a 405 means somebody already made it.
while read -r dir; do
	[ "$dir" = "." ] && continue
	code="$(curl -s -o /dev/null -w '%{http_code}' -u "$USER:$PASS" -X MKCOL "$BASE/files/$(encode "$dir")")"
	case "$code" in
	201 | 405) ;;
	*) die "MKCOL $dir answered $code" ;;
	esac
done < <(cd "$work/media" && find . -type d | sed 's|^\./||' | sort)

# Retried on a 503, which is not the server refusing the file: a machine that
# has just started is reading the library and finding faces at once, and Fly's
# proxy says 503 when a health check is slow to answer. curl retries what is
# transient and nothing else, and a file is read again from the start.
while read -r f; do
	dav --retry 6 --retry-delay 10 --retry-max-time 120 \
		-T "$work/media/$f" -H "Content-Type: $(content_type "$f")" "$BASE/files/$(encode "$f")" >/dev/null ||
		die "PUT $f failed"
done <<<"$files"
ok "$count files in"

# Subtitles beside two of the films (#689), written here like the contacts and
# the events: they are text. SubRip on purpose, so the demo shows the server
# turning it into WebVTT, and one of the two is the Matroska film a browser
# is given as HLS. They say what they are rather than what is said: the
# fifteen seconds have no line of dialogue to time them against.
for film in sintel-trailer h264-ac3-5.1; do
	dav --retry 6 --retry-delay 10 --retry-max-time 120 -H "Content-Type: application/x-subrip" \
		--data-binary @- -X PUT "$BASE/files/Video/$film.srt" >/dev/null <<SRT || die "PUT Video/$film.srt failed"
1
00:00:01,000 --> 00:00:05,000
These subtitles are Video/$film.srt,
a file beside the film.

2
00:00:06,000 --> 00:00:10,000
The server found it by its name
and serves it as WebVTT.

3
00:00:11,000 --> 00:00:14,500
Sintel © Blender Foundation, CC BY 3.0
SRT
done
ok "subtitles beside two films"

printf '\n\033[1mWhat the server says about it\033[0m\n'
listed=0
while read -r f; do
	dav -o /dev/null "$BASE/files/$(encode "$f")" && listed=$((listed + 1))
done <<<"$files"
[ "$listed" -eq "$count" ] || die "only $listed of $count files read back over WebDAV"
ok "every file reads back over WebDAV"

# The music surface needs the indexer to have run. Locally that is a minute at
# the default interval, so it is waited for rather than assumed.
deadline=$((SECONDS + 150))
artists=""
while [ $SECONDS -lt $deadline ]; do
	artists="$(rest getArtists)"
	case "$artists" in *"Kevin MacLeod"*) break ;; esac
	sleep 2
done
case "$artists" in
*"Kevin MacLeod"*) ok "the indexer read the tags: getArtists has the artist" ;;
*) die "getArtists never showed the artist; the indexer may be off or still working" ;;
esac

# The artist is there once one track is read, which is not the same moment as
# the album list having it, so that is waited for too.
deadline=$((SECONDS + 150))
albums=""
while [ $SECONDS -lt $deadline ]; do
	albums="$(rest getAlbumList2 "type=alphabeticalByName")"
	case "$albums" in *"Stratus demo"*) break ;; esac
	sleep 2
done
case "$albums" in
*"Stratus demo"*) ok "getAlbumList2 has the album" ;;
*) die "getAlbumList2 does not list the album" ;;
esac

# The cover id comes out of the answer rather than being built here, which is
# what a client does with it too.
cover="$(tr '<' '\n' <<<"$albums" | grep 'name="Stratus demo"' | sed -n 's/.*coverArt="\([^"]*\)".*/\1/p' | head -1)"
[ -n "$cover" ] || die "the album carries no coverArt id"
# Just after a seed the decoders are busy with the passes ahead, and a cover
# asked for then is a Subsonic error rather than a picture (#536).
deadline=$((SECONDS + 150))
type=""
while [ $SECONDS -lt $deadline ]; do
	type="$(curl -s -o /dev/null -w '%{content_type}' \
		"$BASE/rest/getCoverArt.view?c=seed-demo&u=$(encode "$USER")&t=$TOKEN&s=$SALT&id=$(encode "$cover")&size=300")"
	case "$type" in image/jpeg*) break ;; esac
	sleep 2
done
case "$type" in
image/jpeg*) ok "getCoverArt answers a JPEG for the album" ;;
*) die "getCoverArt answered $type" ;;
esac

# A playlist, because /playlists/ is a surface of its own and an empty one
# shows nobody anything. It is made the way a client makes one -- there is no
# other way, the mount being read-only -- and the tracks come out of the album
# rather than being named here, so this cannot disagree with the bundle.
album="$(tr '<' '\n' <<<"$albums" | grep 'name="Stratus demo"' | sed -n 's/.*id="\([^"]*\)".*/\1/p' | head -1)"
[ -n "$album" ] || die "the album carries no id"
songs=""
while read -r id; do
	songs="$songs&songId=$(encode "$id")"
done < <(tr '<' '\n' <<<"$(rest getAlbum "id=$(encode "$album")")" |
	grep '^song ' | sed -n 's/.*id="\([^"]*\)".*/\1/p')
[ -n "$songs" ] || die "getAlbum lists no songs to put in a playlist"

# createPlaylist with no playlistId always creates, so running this twice would
# make two -- and twice is what every reset of the demo does, once from inside
# and once from outside.
case "$(rest getPlaylists)" in
*'name="Demo mix"'*) ok "the playlist is already there" ;;
*)
	rest createPlaylist "name=$(encode "Demo mix")$songs" >/dev/null
	ok "createPlaylist made one out of the album"
	;;
esac

# The other half of that surface: the same playlist generated as a file, so a
# player that speaks no OpenSubsonic can still open it. The space in the name
# is deliberate, like the one in "Kevin MacLeod/Stratus demo".
m3u="$(curl -fsS -u "$USER:$PASS" "$BASE/playlists/$(encode "Demo mix.m3u8")" || true)"
case "$m3u" in
*"#EXTM3U"*) ok "/playlists/ serves it as .m3u8 over WebDAV" ;;
*) die "/playlists/Demo mix.m3u8 did not come back as a playlist" ;;
esac

# Contacts and events, written over CardDAV and CalDAV the way a phone writes
# them, so the address book and the month page have something to show. Film
# characters, every number a 555 one and every address at example.com. The
# events are dated from now rather than from a fixed day, because the demo is
# reset every hour and a calendar full of last year shows an empty month.
put_text() {
	local type="$1" path="$2" body="$3"
	printf '%s\n' "$body" | sed 's/$/\r/' |
		dav -T - -H "Content-Type: $type; charset=utf-8" "$BASE/$path" >/dev/null || die "PUT $path failed"
}

card() {
	local uid="$1"; shift
	local IFS=$'\n'
	put_text text/vcard "contacts/$(encode "$USER")/contacts/$uid.vcf" \
		"BEGIN:VCARD
VERSION:3.0
UID:$uid
$*
END:VCARD"
}

card marty-mcfly "FN:Marty McFly" "N:McFly;Marty;;;" "TEL;TYPE=cell:+1 555 0185" \
	"EMAIL;TYPE=home:marty@example.com" "ADR;TYPE=home:;;9303 Lyon Drive;Hill Valley;CA;95420;USA" \
	"BDAY:1968-06-09" "NOTE:Plays guitar. Do not call him chicken."
card emmett-brown "FN:Emmett Brown" "N:Brown;Emmett;Lathrop;Dr.;" "ORG:Brown Laboratories" "TITLE:Inventor" \
	"TEL;TYPE=work:+1 555 0121" "EMAIL;TYPE=work:doc@example.com" \
	"ADR;TYPE=work:;;1640 Riverside Drive;Hill Valley;CA;95420;USA" "NOTE:Needs 1.21 gigawatts."
card ellen-ripley "FN:Ellen Ripley" "N:Ripley;Ellen;Louise;;" "ORG:Weyland-Yutani Corp." "TITLE:Warrant Officer" \
	"TEL;TYPE=cell:+1 555 0179" "EMAIL;TYPE=work:ripley@example.com" "NOTE:USCSS Nostromo, crew of seven."
card indiana-jones "FN:Indiana Jones" "N:Jones;Henry;Walton;Dr.;Jr." "ORG:Marshall College" \
	"TITLE:Professor of Archaeology" "TEL;TYPE=work:+1 555 0136" "EMAIL;TYPE=work:indy@example.com" \
	"NOTE:Hates snakes."
card amelie-poulain "FN:Amélie Poulain" "N:Poulain;Amélie;;;" "ORG:Café des 2 Moulins" "TITLE:Waitress" \
	"TEL;TYPE=cell:+33 1 55 50 01 01" "EMAIL;TYPE=home:amelie@example.com" \
	"ADR;TYPE=home:;;56 Rue des Trois Frères;Paris;;75018;France"
card jeffrey-lebowski "FN:The Dude" "N:Lebowski;Jeffrey;;;" "TEL;TYPE=home:+1 555 0110" \
	"EMAIL;TYPE=home:dude@example.com" "ADR;TYPE=home:;;606 Venezia Avenue;Venice;CA;90291;USA" \
	"NOTE:The Dude abides. Bowling on Tuesdays."
ok "six contacts in the address book over CardDAV"

event() {
	local uid="$1"; shift
	local IFS=$'\n'
	put_text text/calendar "calendars/$(encode "$USER")/default/$uid.ics" \
		"BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Stratus//seed-demo//EN
BEGIN:VEVENT
UID:$uid
DTSTAMP:$(date -u +%Y%m%dT%H%M%SZ)
$*
END:VEVENT
END:VCALENDAR"
}
day() { date -u -d "$1" +%Y%m%d; }
at() { date -u -d "$1" +%Y%m%dT%H%M%SZ; }

event standup "SUMMARY:Crew briefing" "LOCATION:Nostromo, mess hall" \
	"DTSTART:$(at "monday this week 08:00")" "DURATION:PT30M" "RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"
event lunch-doc "SUMMARY:Lunch with Doc Brown" "LOCATION:Lou's Café, Hill Valley" \
	"DTSTART:$(at "tomorrow 12:30")" "DTEND:$(at "tomorrow 13:30")" \
	"BEGIN:VALARM" "ACTION:DISPLAY" "TRIGGER:-PT15M" "DESCRIPTION:Lunch with Doc Brown" "END:VALARM"
event test-run "SUMMARY:88 mph test run" "LOCATION:Twin Pines Mall, parking lot" \
	"DTSTART:$(at "+3 days 01:15")" "DTEND:$(at "+3 days 01:35")" "DESCRIPTION:Bring the plutonium. And a camera."
event movie-night "SUMMARY:Movie night: Alien" "LOCATION:The Dude's place" \
	"DTSTART:$(at "-2 days 19:30")" "DTEND:$(at "-2 days 21:30")" "DESCRIPTION:In space no one can hear you scream."
event bowling "SUMMARY:League bowling" "LOCATION:Hollywood Star Lanes" \
	"DTSTART:$(at "tuesday 20:00")" "DURATION:PT2H" "RRULE:FREQ=WEEKLY"
event dig "SUMMARY:Dig in Tanis" "LOCATION:Egypt" \
	"DTSTART;VALUE=DATE:$(day "+8 days")" "DTEND;VALUE=DATE:$(day "+11 days")"
event gnome "SUMMARY:Send the garden gnome on holiday" "DTSTART;VALUE=DATE:$(day "+5 days")" \
	"DTEND;VALUE=DATE:$(day "+6 days")"
ok "seven events in the calendar over CalDAV"

month="$(curl -fsS -u "$USER:$PASS" -H 'Sec-Fetch-Mode: navigate' "$BASE/calendars/$(encode "$USER")/default/" || true)"
case "$month" in
*"Lunch with Doc Brown"* | *"Dig in Tanis"* | *"League bowling"*) ok "the month page shows them" ;;
*) die "the month page does not show the events" ;;
esac
book="$(curl -fsS -u "$USER:$PASS" -H 'Sec-Fetch-Mode: navigate' "$BASE/contacts/$(encode "$USER")/contacts/" || true)"
case "$book" in
*"Ellen Ripley"*) ok "the address book page lists them" ;;
*) die "the address book page does not list the contacts" ;;
esac

# A thumbnail for every video the listing would offer one for, which is every
# one but the transport stream: .ts is left off that list by name, because it
# is as often TypeScript as it is a recording. Each is made on first request,
# so this is the check that the image can decode every codec in the bundle.
# A 503 is the decoders busy with the passes ahead of it and is asked again
# (#536); anything else that is not a picture is the answer.
deadline=$((SECONDS + 150))
while read -r f; do
	case "$f" in Video/*.ts) continue ;; Video/*) ;; *) continue ;; esac
	while :; do
		answer="$(curl -s -o /dev/null -w '%{http_code} %{content_type}' -u "$USER:$PASS" "$BASE/thumb/$(encode "$f")?size=96")"
		case "$answer" in 503\ *) [ $SECONDS -lt $deadline ] && sleep 2 && continue ;; esac
		break
	done
	type="${answer#* }"
	case "$type" in
	image/jpeg*) ;;
	*) die "no thumbnail for $f: the server answered $answer" ;;
	esac
done <<<"$files"
ok "every video but the transport stream has a thumbnail"

# A transcode, which is the image's ffmpeg reading the track through the
# loopback listener: the demo tracks are 128 kbps, so asking for 64 has to
# start one, and the answer has to be MP3 rather than the file.
song="$(tr '<' '\n' <<<"$(rest search3 "query=Carefree")" | grep '^song ' | sed -n 's/.*id="\([^"]*\)".*/\1/p' | head -1)"
[ -n "$song" ] || die "search3 does not find Carefree"
type="$(curl -s -o /dev/null -w '%{content_type}' \
	"$BASE/rest/stream.view?c=seed-demo&u=$(encode "$USER")&t=$TOKEN&s=$SALT&id=$(encode "$song")&format=mp3&maxBitRate=64")"
case "$type" in
audio/mpeg*) ok "a track transcodes to 64 kbps MP3" ;;
*) die "stream with maxBitRate=64 answered $type" ;;
esac

# Range requests are what a player uses to seek, and the video is here for them.
code="$(curl -s -o /dev/null -w '%{http_code}' -u "$USER:$PASS" -r 0-1023 \
	"$BASE/files/$(encode "Video/sintel-trailer.mp4")")"
[ "$code" = "206" ] || die "a range request for the video answered $code"
ok "the video answers a range request"

vtt="$(curl -fsS -u "$USER:$PASS" "$BASE/files/$(encode "Video/sintel-trailer.mp4")?subs" || true)"
case "$vtt" in
WEBVTT*"00:00:01.000 --> 00:00:05.000"*) ok "the film's subtitles are served as WebVTT" ;;
*) die "the film's subtitles are not WebVTT: $vtt" ;;
esac

# A search by content, where the instance has one on (#505): the pass reads
# the photographs a few seconds after they land, and a bee is what one of them
# is of. Waited for rather than asked once, since the pass goes after the
# thumbnails; skipped where the page has no such section, which is any
# instance that did not turn it on.
found=""
for _ in $(seq 1 60); do
	page="$(dav "$BASE/search?q=$(encode "una abeja")&in=content" 2>/dev/null || true)"
	case "$page" in
	*"In the photos"*) ;;
	*) found="off"; break ;;
	esac
	case "$page" in *"bee-on-flower.jpg"*) found="yes"; break ;; esac
	sleep 3
done
case "$found" in
yes) ok "searching \"una abeja\" finds the bee by what is in the picture" ;;
off) ok "search by content is off here, so it was not asked" ;;
*) die "searching \"una abeja\" by content did not find the bee in three minutes" ;;
esac

# The portraits are two people, four photographs and three, and the faces pass
# goes after the thumbnails too. /status counts faces only where they are on.
people=""
for _ in $(seq 1 60); do
	page="$(dav "$BASE/status" 2>/dev/null || true)"
	case "$page" in *'data-count="faces-read"'*) ;; *) people="off"; break ;; esac
	people="$(sed -n 's/.* \([0-9][0-9]*\) people.*/\1/p' <<<"$page" | head -n 1)"
	[ "${people:-0}" -ge 2 ] && break
	sleep 3
done
case "$people" in
off) ok "faces are off here, so nobody was looked for" ;;
2) ok "the portraits are two people at /people/" ;;
*) die "the portraits came to ${people:-0} people rather than two in three minutes" ;;
esac

printf '\n  %s %s\n\n' "$(green ✓)" "seeded: $BASE"
