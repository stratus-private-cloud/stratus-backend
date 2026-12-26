package app

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// TestFlyWaitsForTheDrain is #681: Fly kills a machine five seconds after
// signalling it unless the manifest says otherwise, which is less than the
// drain below it and far less than the minute the S3 backend gives the tail
// of an upload (flushTimeout there). Both manifests, since each was written
// without it.
func TestFlyWaitsForTheDrain(t *testing.T) {
	t.Parallel()
	need := shutdownTimeout + time.Minute
	set := regexp.MustCompile(`(?m)^kill_timeout = (\d+)$`)
	for _, manifest := range []string{"../../fly.toml", "../../deploy/demo/fly.toml"} {
		body, err := os.ReadFile(manifest) //nolint:gosec // the repo's own files
		if err != nil {
			t.Fatal(err)
		}
		m := set.FindSubmatch(body)
		if m == nil {
			t.Errorf("%s sets no kill_timeout, and Fly's default is 5 s", manifest)
			continue
		}
		seconds, _ := strconv.Atoi(string(m[1]))
		if got := time.Duration(seconds) * time.Second; got < need {
			t.Errorf("%s: kill_timeout is %s, under the %s a shutdown may take", manifest, got, need)
		}
	}
}
