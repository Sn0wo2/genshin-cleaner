package cleaner

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
)

func TestSyncUpdatesBaseHash(t *testing.T) {
	root := t.TempDir()
	g := game.Game{Root: root, Data: filepath.Join(root, "YuanShen_Data"), Ver: "test"}
	write := func(path, value string) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}
	manifest := filepath.Join(g.Data, "StreamingAssets", "res_versions_streaming")
	target := filepath.Join(g.Data, "StreamingAssets", "VideoAssets", "StandaloneWindows64", "test.usm")
	hash := filepath.Join(g.Data, "Persistent", "base_res_version_hash")
	old := `{"remoteName":"StandaloneWindows64/test.usm","fileSize":1,"md5":"9dd4e461268c8034f5c8564e155c67a6"}`

	write(target, "x")
	write(manifest, old)
	write(hash, fmt.Sprintf("%x", md5.Sum([]byte(old))))

	if err := Stub(g, target); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(target, 0o600) })

	res, err := SyncManifests(g, []string{target})
	if err != nil {
		t.Fatal(err)
	}

	if res.Entries != 1 || read(target) != "" {
		t.Fatal("fixture did not rewrite target and manifest")
	}

	if want, got := fmt.Sprintf("%x", md5.Sum([]byte(read(manifest)))), read(hash); got != want {
		t.Fatalf("recorded %s, expected %s", got, want)
	}
}
