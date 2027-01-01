package config

import (
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Values are the settings that can be changed while the server runs (#397):
// from the environment like everything else, and from the web UI when the
// environment leaves one unset. What opens the database and the store, the
// credentials, the Sentry DSN and the import folder's path are not among
// them, and stay in Config.
type Values struct {
	// LogLevel is the minimum level emitted by the JSON handler.
	LogLevel slog.Level
	// GCInterval is how often orphaned blobs are collected. Zero disables it.
	GCInterval time.Duration
	// GCGrace is how long a blob is left alone before it can be collected.
	GCGrace time.Duration
	// TrashRetention is how long a deletion is kept before the sweep destroys
	// it, and zero means never (#296). The variable spells that "never"
	// rather than 0, because 0 turns the other intervals off and here it would
	// read as the opposite of what it does.
	TrashRetention time.Duration
	// IndexInterval is how often the media indexer looks for work nobody told
	// it about. Zero disables indexing altogether, notices included.
	IndexInterval time.Duration
	// IncomingInterval is how often the import folder is swept. It is also how
	// long a file has to sit at the same size before it counts as finished, so
	// it is the one number that trades "imported sooner" against "imported
	// half-written". Zero disables the sweep.
	IncomingInterval time.Duration
	// VideoTranscode is whether a film is also offered re-encoded to H.264:
	// VideoTranscodeAuto, VideoTranscodeOn or VideoTranscodeOff (#50).
	VideoTranscode string
	// ThumbsAhead is whether the indexer's second half makes the pictures a
	// grid will ask for before it asks (#341). It follows IndexInterval,
	// since it is that loop's pass: with the indexer off there is nothing to
	// carry it.
	ThumbsAhead bool
	// MusicLookup is whether outside sources are asked about the music
	// library (#217): album identity and covers from MusicBrainz and the
	// Cover Art Archive, lyrics from LRCLIB. Off by default, because on
	// means tags leave the machine.
	MusicLookup bool
	// SemanticSearch is whether the indexer's third half reads each
	// photograph's content, so that a search finds it by what is in it
	// (#505). Off by default, because it needs stratus-embed and a model of
	// some 390 MB, and a first pass over a library is hours of CPU.
	SemanticSearch bool
	// Faces is whether photographs are read for faces, which are grouped
	// into people (#519). Off by default, and off deletes every face, person
	// and name: they are biometric data, kept here and nowhere else.
	Faces bool
	// Zone is what the calendar page draws times in (#111). Unset is UTC: a
	// page with no script cannot ask the browser for its own.
	Zone *time.Location
	// WeekStart is the day the calendar page's weeks begin on: Monday, or
	// Sunday.
	WeekStart time.Weekday
	// BackupInterval is how often the database is copied into the blob store
	// (#398). Zero disables it.
	BackupInterval time.Duration
	// BackupDir is the folder of the tree the backups are filed in, which is
	// /files/stratus-db-backups for "stratus-db-backups".
	BackupDir string
	// SFTP is whether the tree is also served over SFTP (#642), and SFTPPort
	// the port it listens on. Both are followed while the server runs: the
	// listener opens, closes or moves when either changes.
	SFTP     bool
	SFTPPort int
	// HSTS is whether a response that arrived over HTTPS tells the browser
	// never to ask this host over plain HTTP again (#631).
	HSTS bool
	// Language is what the web UI is written in (#738): LanguageAuto, which
	// is whatever the browser asks for, or one of Languages.
	Language string
}

// LanguageAuto leaves the web UI's language to each request.
const LanguageAuto = "auto"

// Languages are the ones the web UI has, English first because it is what
// the pages are written in. internal/web/i18n holds the words, and a test
// there keeps the two lists the same.
var Languages = []string{"en", "es"}

// Setting is one of Values as a variable: its name, what it is when nobody
// set it, and how a value is read. The environment, the stored settings and
// the web UI's form all go through the same one, so a value one of them
// refuses the others refuse too.
type Setting struct {
	// Key is the environment variable, and the key it is stored under.
	Key string
	// Default is the value when neither the environment nor the stored
	// settings have one, written the way somebody would type it.
	Default string
	// Choices are the only values it takes, for one that is a choice; empty
	// for one that is typed.
	Choices []string
	// Help says what it does, in a line, for the page that offers it, and
	// Section is the heading it is under there.
	Help    string
	Section string
	// Under is what the value is written after, for one that is a path inside
	// something: the page shows it in front of the field, so nobody types it
	// twice.
	Under string
	apply func(v *Values, raw string) error
}

// Apply reads raw into v, or says what is wrong with it. Empty is the
// default, which is what an unset variable means everywhere here.
func (s Setting) Apply(v *Values, raw string) error {
	if raw == "" {
		raw = s.Default
	}
	return s.apply(v, raw)
}

// Settings are every editable setting, in the order a page shows them, and a
// section's settings together: the page heads a section wherever it changes.
var Settings = []Setting{
	{
		Key: "STRATUS_TRASH_RETENTION", Section: "Trash and sweep", Default: "720h",
		Help: "How long a deletion stays in the trash: at least 24h, or never.",
		apply: func(v *Values, raw string) (err error) {
			v.TrashRetention, err = trashRetention(raw)
			return err
		},
	},
	{
		Key: "STRATUS_GC_INTERVAL", Section: "Trash and sweep", Default: "24h",
		Help: "How often the blob store is swept for what no row claims; 0 never sweeps.",
		apply: func(v *Values, raw string) (err error) {
			v.GCInterval, err = interval(raw, "not a duration, try 24h or 0 to disable")
			return err
		},
	},
	{
		Key: "STRATUS_GC_GRACE", Section: "Trash and sweep", Default: "1h",
		Help: "How old a blob has to be before the sweep may touch it.",
		apply: func(v *Values, raw string) error {
			grace, err := time.ParseDuration(raw)
			if err != nil {
				return errors.New("not a duration, try 1h")
			}
			// Zero is refused rather than taken as "collect immediately".
			// Writes go blob first and row second, so with no grace a sweep
			// landing between an upload's blob and its row deletes a blob
			// whose row is about to exist, and the upload is gone with it.
			// That is a correctness requirement rather than an operator
			// preference, the same argument the SQLite pragmas get.
			if grace <= 0 {
				return errors.New("must be greater than zero, or a sweep can delete an upload still in flight")
			}
			v.GCGrace = grace
			return nil
		},
	},
	{
		Key: "STRATUS_INDEX_INTERVAL", Section: "Indexing", Default: "1h",
		Help: "How often the indexer asks what nobody told it about; 0 turns indexing off.",
		apply: func(v *Values, raw string) (err error) {
			v.IndexInterval, err = interval(raw, "not a duration, try 1m or 0 to disable")
			return err
		},
	},
	{
		Key: "STRATUS_THUMBS_AHEAD", Section: "Indexing", Default: ThumbsAheadOn, Choices: []string{ThumbsAheadOn, ThumbsAheadOff},
		Help: "Whether pictures are made before a grid asks for them, with a CPU that was idle.",
		apply: func(v *Values, raw string) (err error) {
			v.ThumbsAhead, err = onOff(raw)
			return err
		},
	},
	{
		Key: "STRATUS_SEMANTIC_SEARCH", Section: "Indexing", Default: SemanticSearchOff, Choices: []string{SemanticSearchOn, SemanticSearchOff},
		Help: "Whether photographs are read so a search finds them by what is in them; nothing leaves the machine.",
		apply: func(v *Values, raw string) (err error) {
			v.SemanticSearch, err = onOff(raw)
			return err
		},
	},
	{
		Key: "STRATUS_FACES", Section: "Indexing", Default: FacesOff, Choices: []string{FacesOn, FacesOff},
		Help: "Whether faces are found in photographs and grouped into people; off deletes them all, names included.",
		apply: func(v *Values, raw string) (err error) {
			v.Faces, err = onOff(raw)
			return err
		},
	},
	{
		Key: "STRATUS_INCOMING_INTERVAL", Section: "Import folder", Default: "1m",
		Help: "How often the import folder is swept, and how long a file must hold its size; 0 stops it.",
		apply: func(v *Values, raw string) (err error) {
			v.IncomingInterval, err = interval(raw, "not a duration, try 1m or 0 to disable")
			return err
		},
	},
	{
		Key: "STRATUS_VIDEO_TRANSCODE", Section: "Video", Default: VideoTranscodeAuto,
		Choices: []string{VideoTranscodeAuto, VideoTranscodeOn, VideoTranscodeOff},
		Help:    "Whether a film a player cannot decode is also offered re-encoded; auto is from four CPUs.",
		apply: func(v *Values, raw string) error {
			switch raw {
			case VideoTranscodeAuto, VideoTranscodeOn, VideoTranscodeOff:
				v.VideoTranscode = raw
				return nil
			}
			return errors.New("must be auto, on or off")
		},
	},
	{
		Key: "STRATUS_MUSIC_LOOKUP", Section: "Music", Default: MusicLookupOff, Choices: []string{MusicLookupOn, MusicLookupOff},
		Help: "Whether MusicBrainz, the Cover Art Archive and LRCLIB are asked about the music; on sends tags out.",
		apply: func(v *Values, raw string) (err error) {
			v.MusicLookup, err = onOff(raw)
			return err
		},
	},
	{
		Key: "TZ", Section: "Calendar", Default: "UTC",
		Help: "The zone the calendar page draws times in, such as Europe/Madrid.",
		apply: func(v *Values, raw string) error {
			zone, err := time.LoadLocation(raw)
			if err != nil {
				return errors.New("not a zone, try Europe/Madrid or UTC")
			}
			v.Zone = zone
			return nil
		},
	},
	{
		Key: "STRATUS_WEEK_START", Section: "Calendar", Default: "monday", Choices: []string{"monday", "sunday"},
		Help: "The day the calendar page's weeks begin on.",
		apply: func(v *Values, raw string) error {
			switch raw {
			case "monday":
				v.WeekStart = time.Monday
			case "sunday":
				v.WeekStart = time.Sunday
			default:
				return errors.New("must be monday or sunday")
			}
			return nil
		},
	},
	{
		Key: "STRATUS_BACKUP_INTERVAL", Section: "Backup", Default: "24h",
		Help: "How often the database is copied into the blob store, keeping the last seven; 0 stops it.",
		apply: func(v *Values, raw string) (err error) {
			v.BackupInterval, err = interval(raw, "not a duration, try 24h or 0 to disable")
			return err
		},
	},
	{
		Key: "STRATUS_BACKUP_DIR", Section: "Backup", Default: "stratus-db-backups", Under: "/files/",
		Help: "The folder the backups are filed in, where they can be fetched like any other file.",
		apply: func(v *Values, raw string) (err error) {
			v.BackupDir, err = folder(raw)
			return err
		},
	},
	{
		Key: "STRATUS_SFTP", Section: "SFTP", Default: SFTPOff, Choices: []string{SFTPOn, SFTPOff},
		Help: "Whether /files/ is also served over SFTP, with the same user name and password.",
		apply: func(v *Values, raw string) (err error) {
			v.SFTP, err = onOff(raw)
			return err
		},
	},
	{
		Key: "STRATUS_SFTP_PORT", Section: "SFTP", Default: "2222",
		Help: "The port SFTP listens on. The container runs without root, so not 22 unless something in front maps it.",
		apply: func(v *Values, raw string) (err error) {
			v.SFTPPort, err = port(raw)
			return err
		},
	},
	{
		Key: "STRATUS_HSTS", Section: "HTTPS", Default: HSTSAuto, Choices: []string{HSTSAuto, HSTSOff},
		Help: "Whether a page reached over HTTPS tells the browser to use nothing else for this host for a year.",
		apply: func(v *Values, raw string) error {
			switch raw {
			case HSTSAuto:
				v.HSTS = true
			case HSTSOff:
				v.HSTS = false
			default:
				return errors.New("must be auto or off")
			}
			return nil
		},
	},
	{
		Key: "STRATUS_LANGUAGE", Section: "Language", Default: LanguageAuto, Choices: append([]string{LanguageAuto}, Languages...),
		Help: "The language of these pages; auto is the one the browser asks for, and English when that is not one of them.",
		apply: func(v *Values, raw string) error {
			if raw != LanguageAuto && !slices.Contains(Languages, raw) {
				return errors.New("must be auto or one of the languages there are")
			}
			v.Language = raw
			return nil
		},
	},
	{
		Key: "STRATUS_LOG_LEVEL", Section: "Logs", Default: "info", Choices: []string{"debug", "info", "warn", "error"},
		Help: "The least a log line has to be to be written.",
		apply: func(v *Values, raw string) (err error) {
			v.LogLevel, err = parseLevel(raw)
			return err
		},
	},
}

// SettingByKey returns the setting a key names, and false for one that is not
// editable.
func SettingByKey(key string) (Setting, bool) {
	for _, s := range Settings {
		if s.Key == key {
			return s, true
		}
	}
	return Setting{}, false
}

// interval is a duration that may be zero, which is off, and not negative.
func interval(raw, notADuration string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, errors.New(notADuration)
	}
	if d < 0 {
		return 0, errors.New("cannot be negative, use 0 to disable")
	}
	return d, nil
}

func port(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New("must be a port number from 1 to 65535")
	}
	return n, nil
}

func onOff(raw string) (bool, error) {
	switch raw {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, errors.New("must be on or off")
}

// folder is a path inside the tree, written without the slashes at either end.
func folder(raw string) (string, error) {
	dir := strings.Trim(raw, "/")
	for seg := range strings.SplitSeq(dir, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("not a folder, try stratus-db-backups or admin/backups")
		}
	}
	return dir, nil
}
