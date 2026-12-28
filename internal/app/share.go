package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/auth"
	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// shareSecretSetting is the row the secret share links are keyed with is kept
// in (#661). Beside the settings as the SFTP host key is, and for its reason:
// it travels with the database backup, so a server restored somewhere else
// still honours the links it gave out. No variable sets it and no page shows
// it -- there is nothing about it for anybody to choose.
const shareSecretSetting = "STRATUS_SHARE_SECRET"

// shareSecret is the stored secret, made the first time.
//
// What is generated is written and then read back, as the host key is: two
// processes overlapping in a rolling deploy can both find nothing and both
// generate, and the last write is then the one both sign with.
func shareSecret(ctx context.Context, store db.Settings, now time.Time) ([]byte, error) {
	for range 2 {
		stored, err := store.Settings(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the share secret: %w", err)
		}
		if secret, derr := base64.RawURLEncoding.DecodeString(stored[shareSecretSetting]); derr == nil && len(secret) == auth.ShareSecretSize {
			return secret, nil
		}
		if err := store.PutSetting(ctx, shareSecretSetting, base64.RawURLEncoding.EncodeToString(newShareSecret()), now); err != nil {
			return nil, fmt.Errorf("store the share secret: %w", err)
		}
	}
	return nil, errors.New("the share secret was stored and is not there")
}

func newShareSecret() []byte {
	secret := make([]byte, auth.ShareSecretSize)
	// crypto/rand.Read does not fail: it aborts the process when the system
	// has no randomness to give.
	_, _ = rand.Read(secret)
	return secret
}
