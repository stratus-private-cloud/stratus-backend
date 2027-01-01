package config_test

import (
	"testing"

	"github.com/stratus-private-cloud/stratus-backend/internal/config"
)

// TestEverySettingHasADefaultThatParses is the list held to itself: a default
// that its own parser refused would be a server that will not start with
// nothing configured.
func TestEverySettingHasADefaultThatParses(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, s := range config.Settings {
		var v config.Values
		if err := s.Apply(&v, ""); err != nil {
			t.Errorf("%s: the default %q does not parse: %v", s.Key, s.Default, err)
		}
		for _, choice := range s.Choices {
			if err := s.Apply(&v, choice); err != nil {
				t.Errorf("%s: the choice %q does not parse: %v", s.Key, choice, err)
			}
		}
		if seen[s.Key] || s.Help == "" || s.Section == "" {
			t.Errorf("%s is listed twice, says nothing about itself or has no section", s.Key)
		}
		seen[s.Key] = true
		if got, ok := config.SettingByKey(s.Key); !ok || got.Key != s.Key {
			t.Errorf("SettingByKey(%s) = %v, %v", s.Key, got.Key, ok)
		}
	}
	// The defaults are written the way somebody would type them, and are
	// still the constants the rest of the code is written against.
	defaults, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.TrashRetention != config.DefaultTrashRetention || defaults.GCInterval != config.DefaultGCInterval ||
		defaults.GCGrace != config.DefaultGCGrace || defaults.IndexInterval != config.DefaultIndexInterval ||
		defaults.IncomingInterval != config.DefaultIncomingInterval || defaults.LogLevel != config.DefaultLogLevel {
		t.Errorf("a default written in the list is not its constant: %+v", defaults.Values)
	}
	for _, key := range []string{"STRATUS_DB_DSN", "STRATUS_INCOMING_DIR", "STRATUS_PASSWORD", "STRATUS_SENTRY_DSN"} {
		if _, ok := config.SettingByKey(key); ok {
			t.Errorf("%s is editable, and is meant to stay in the environment", key)
		}
	}
}

func TestAZoneThatIsNotOneIsRefused(t *testing.T) {
	t.Parallel()
	_, err := config.Load(func(key string) string {
		if key == "TZ" {
			return "Mars/Olympus"
		}
		return ""
	})
	if err == nil {
		t.Error("Load took a zone that is not one")
	}
}

func TestWhatTheEnvironmentFixedIsKept(t *testing.T) {
	t.Parallel()
	cfg, err := config.Load(func(key string) string {
		return map[string]string{"STRATUS_GC_INTERVAL": "2h", "STRATUS_DB_DSN": "sqlite:///x.db"}[key]
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Fixed) != 1 || cfg.Fixed["STRATUS_GC_INTERVAL"] != "2h" {
		t.Errorf("Fixed = %v, want the one editable setting the environment set", cfg.Fixed)
	}
}

func TestAWeekThatStartsOnAnotherDayIsRefused(t *testing.T) {
	t.Parallel()
	_, err := config.Load(func(key string) string {
		if key == "STRATUS_WEEK_START" {
			return "tuesday"
		}
		return ""
	})
	if err == nil {
		t.Error("Load took a week that starts on Tuesday")
	}
}

func TestHSTSIsAutoOrOff(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{"": true, "auto": true, "off": false} {
		cfg, err := config.Load(func(key string) string {
			return map[string]string{"STRATUS_HSTS": raw}[key]
		})
		if err != nil || cfg.HSTS != want {
			t.Errorf("STRATUS_HSTS=%q is %v, %v, want %v", raw, cfg.HSTS, err, want)
		}
	}
	if _, err := config.Load(func(key string) string {
		return map[string]string{"STRATUS_HSTS": "on"}[key]
	}); err == nil {
		t.Error("Load took STRATUS_HSTS=on, which is not one of its values")
	}
}

func TestTheBackupFolderIsAFolderInTheTree(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{"": "stratus-db-backups", "/admin/backups/": "admin/backups"} {
		cfg, err := config.Load(func(key string) string {
			return map[string]string{"STRATUS_BACKUP_DIR": raw}[key]
		})
		if err != nil || cfg.BackupDir != want {
			t.Errorf("STRATUS_BACKUP_DIR=%q is %q, %v, want %q", raw, cfg.BackupDir, err, want)
		}
	}
	for _, raw := range []string{"/", "a//b", "../up", "a/./b"} {
		if _, err := config.Load(func(key string) string {
			return map[string]string{"STRATUS_BACKUP_DIR": raw}[key]
		}); err == nil {
			t.Errorf("Load took %q for a folder", raw)
		}
	}
}

// TestASectionIsOneRunOfSettings: the page heads a section wherever it changes,
// so a setting added at the end of the list under an earlier section draws that
// section twice.
func TestASectionIsOneRunOfSettings(t *testing.T) {
	seen := map[string]bool{}
	last := ""
	for _, s := range config.Settings {
		if s.Section != last && seen[s.Section] {
			t.Errorf("%s is in %q, which the list has already left", s.Key, s.Section)
		}
		seen[s.Section], last = true, s.Section
	}
}

// TestSFTPIsOffAndOnAPortUntilSaidOtherwise: off by default on 2222, and a
// port that is not one refused rather than defaulted (#642).
func TestSFTPIsOffAndOnAPortUntilSaidOtherwise(t *testing.T) {
	t.Parallel()
	cfg, err := config.Load(nil)
	if err != nil || cfg.SFTP || cfg.SFTPPort != 2222 {
		t.Fatalf("default = %v on %d, %v; want off on 2222", cfg.SFTP, cfg.SFTPPort, err)
	}
	cfg, err = config.Load(func(key string) string {
		return map[string]string{"STRATUS_SFTP": "on", "STRATUS_SFTP_PORT": "22"}[key]
	})
	if err != nil || !cfg.SFTP || cfg.SFTPPort != 22 {
		t.Errorf("on 22 = %v on %d, %v", cfg.SFTP, cfg.SFTPPort, err)
	}
	for _, raw := range []string{"0", "65536", "ssh", "-1"} {
		if _, err := config.Load(func(key string) string {
			return map[string]string{"STRATUS_SFTP_PORT": raw}[key]
		}); err == nil {
			t.Errorf("Load took STRATUS_SFTP_PORT=%q", raw)
		}
	}
}

func TestTheLanguageIsAutoOrOneThereIs(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{"": "auto", "auto": "auto", "en": "en", "es": "es"} {
		cfg, err := config.Load(func(key string) string {
			return map[string]string{"STRATUS_LANGUAGE": raw}[key]
		})
		if err != nil || cfg.Language != want {
			t.Errorf("STRATUS_LANGUAGE=%q is %q, %v, want %q", raw, cfg.Language, err, want)
		}
	}
	if _, err := config.Load(func(key string) string {
		return map[string]string{"STRATUS_LANGUAGE": "tlh"}[key]
	}); err == nil {
		t.Error("Load took STRATUS_LANGUAGE=tlh, which nobody has written the pages in")
	}
}
