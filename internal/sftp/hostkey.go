package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// HostKeySetting is the row the host key is kept in, and the variable that
// sets it instead. It is not in config.Settings: nobody types a private key
// into a form, and the settings page shows its fingerprint instead.
const HostKeySetting = "STRATUS_SFTP_HOST_KEY"

// LoadHostKey is the key the server would present today -- configured's when
// it is set, the stored one otherwise -- and nil with no error when there is
// neither yet, which is a server that has never had SFTP on.
func LoadHostKey(ctx context.Context, configured string, store db.Settings) (ssh.Signer, error) {
	if configured != "" {
		signer, err := ssh.ParsePrivateKey([]byte(configured))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", HostKeySetting, err)
		}
		return signer, nil
	}
	signer, err := storedKey(ctx, store)
	if errors.Is(err, errNoKey) {
		return nil, nil
	}
	return signer, err
}

// HostKey is LoadHostKey with a new ed25519 key made and stored when there is
// none (#642).
//
// It is kept in the database rather than the data directory so that it travels
// with the database backup: a server restored somewhere else is still the one
// a client already trusts, where a new key would be a "host key changed"
// warning that teaches people to click through it.
//
// What is generated is written and then read back, and the key used is the one
// that was read: two processes overlapping in a rolling deploy can both find
// nothing and both generate, and the last write is then the key both serve.
func HostKey(ctx context.Context, configured string, store db.Settings, now time.Time) (ssh.Signer, error) {
	signer, err := LoadHostKey(ctx, configured, store)
	if err != nil || signer != nil {
		return signer, err
	}

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate the host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "stratus")
	if err != nil {
		return nil, fmt.Errorf("encode the host key: %w", err)
	}
	if err := store.PutSetting(ctx, HostKeySetting, string(pem.EncodeToMemory(block)), now); err != nil {
		return nil, fmt.Errorf("store the host key: %w", err)
	}
	return storedKey(ctx, store)
}

var errNoKey = errors.New("sftp: no host key stored")

func storedKey(ctx context.Context, store db.Settings) (ssh.Signer, error) {
	stored, err := store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	pemKey, ok := stored[HostKeySetting]
	if !ok {
		return nil, errNoKey
	}
	signer, err := ssh.ParsePrivateKey([]byte(pemKey))
	if err != nil {
		return nil, fmt.Errorf("the stored host key: %w", err)
	}
	return signer, nil
}

// Fingerprint is what an SSH client shows on first connection, in the form
// OpenSSH prints it: SHA256: and the base64 of the public key's digest.
func Fingerprint(signer ssh.Signer) string {
	return ssh.FingerprintSHA256(signer.PublicKey())
}
