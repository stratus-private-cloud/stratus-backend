package s3

import (
	"errors"
	"fmt"
	"testing"

	"github.com/minio/minio-go/v7"

	"github.com/stratus-private-cloud/stratus-backend/internal/storage"
)

// TestIsNotFound covers the mapping without a server, including the case that
// matters most: a bucket that has vanished must not read as an empty library.
func TestIsNotFound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"no such key, from a GET", minio.ErrorResponse{Code: "NoSuchKey"}, true},
		{"not found, from a HEAD", minio.ErrorResponse{Code: "NotFound"}, true},
		{"wrapped", fmt.Errorf("get: %w", minio.ErrorResponse{Code: "NoSuchKey"}), true},
		{"a missing bucket is not a missing object", minio.ErrorResponse{Code: "NoSuchBucket"}, false},
		{"access denied", minio.ErrorResponse{Code: "AccessDenied"}, false},
		{"a plain error", errors.New("connection refused"), false},
		{"no error", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isNotFound(tt.err); got != tt.want {
				t.Errorf("isNotFound(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestMapErr(t *testing.T) {
	t.Parallel()

	if err := mapErr("k", minio.ErrorResponse{Code: "NoSuchKey"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("mapErr = %v, want ErrNotFound", err)
	}

	unavailable := minio.ErrorResponse{StatusCode: 503, Code: "ServiceUnavailable"}
	err := mapErr("k", unavailable)
	if !errors.Is(err, storage.ErrUnavailable) || !errors.As(err, new(minio.ErrorResponse)) {
		t.Errorf("mapErr = %v, want ErrUnavailable with the store's answer still in it", err)
	}

	// Anything else has to come back with its chain intact, so a caller can
	// still tell a timeout from a permission problem.
	want := errors.New("boom")
	if err := mapErr("k", fmt.Errorf("put: %w", want)); !errors.Is(err, want) {
		t.Errorf("mapErr = %v, want the original error", err)
	}
}

// TestIsUnavailable: a store that asks to be asked later, by status or by code,
// and not one that failed in some other way (#609).
func TestIsUnavailable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"503 with no body, from a HEAD", minio.ErrorResponse{StatusCode: 503}, true},
		{"B2's", minio.ErrorResponse{StatusCode: 503, Code: "ServiceUnavailable", Message: "Service unavailable"}, true},
		{"S3's throttle", minio.ErrorResponse{StatusCode: 503, Code: "SlowDown"}, true},
		{"wrapped", fmt.Errorf("put: %w", minio.ErrorResponse{Code: "SlowDown"}), true},
		{"an internal error is not an outage", minio.ErrorResponse{StatusCode: 500, Code: "InternalError"}, false},
		{"access denied", minio.ErrorResponse{StatusCode: 403, Code: "AccessDenied"}, false},
		{"a plain error", errors.New("connection refused"), false},
		{"no error", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isUnavailable(tt.err); got != tt.want {
				t.Errorf("isUnavailable(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
