//go:build windows

package genshin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testUSM    = "StandaloneWindows64/Ambor_Readings.usm"
	testBlk    = "blocks/00/06537046.blk"
	zeroMD5    = "d41d8cd98f00b204e9800998ecf8427e"
	zeroXXH    = "ef46db3751d8e999"
	realUSMmd5 = "450563795c572f4a337e633b7c580e7f"
	realUSMsz  = 116366048
)

type manifestRec struct {
	RemoteName string `json:"remoteName"`
	MD5        string `json:"md5"`
	Hash       string `json:"hash"`
	FileSize   int64  `json:"fileSize"`
}

func mustWriteManifest(t *testing.T, path string, recs ...manifestRec) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	var buf []byte

	// The real manifests are written by the launcher with a space after each
	// colon; the rewrite regexes match that exact layout, so the fixture has to
	// reproduce it rather than emit compact json.Marshal output.
	for _, rec := range recs {
		line := fmt.Sprintf(`{"remoteName": "%s", "md5": "%s", "hash": "%s", "fileSize": %d}`,
			rec.RemoteName, rec.MD5, rec.Hash, rec.FileSize)
		buf = append(append(buf, line...), '\n')
	}

	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readManifest(t *testing.T, path string) []manifestRec {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var out []manifestRec

	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var rec manifestRec
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		out = append(out, rec)
	}

	return out
}

func findRec(recs []manifestRec, remoteName string) *manifestRec {
	for i := range recs {
		if recs[i].RemoteName == remoteName {
			return &recs[i]
		}
	}

	return nil
}

// newTestInstall mirrors the real layout: a cutscene under
// StreamingAssets/VideoAssets/StandaloneWindows64, a .blk under
// StreamingAssets/AssetBundles/blocks, and the two manifests that list them
// with different relative bases (video_versions_streaming is rooted at
// VideoAssets, res_versions_streaming mixes both kinds of line).
func newTestInstall(t *testing.T) (g Genshin, usmPath, stubPath, blkPath string) {
	t.Helper()

	root := t.TempDir()
	data := filepath.Join(root, "YuanShen_Data")
	streaming := filepath.Join(data, "StreamingAssets")
	video := filepath.Join(streaming, "VideoAssets")

	usmPath = filepath.Join(video, filepath.FromSlash(testUSM))
	stubPath = filepath.Join(video, "StandaloneWindows64", "battlePass.usm")
	blkPath = filepath.Join(streaming, "AssetBundles", filepath.FromSlash(testBlk))

	for _, p := range []string{usmPath, stubPath, blkPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// updateBaseHash() writes Persistent/base_res_version_hash, so the folder
	// has to exist even though no persist manifest is present in this fixture
	if err := os.MkdirAll(filepath.Join(data, "Persistent"), 0o755); err != nil {
		t.Fatal(err)
	}

	// the launcher restored this cutscene to its full size
	if err := os.WriteFile(usmPath, []byte("restored by a launcher update"), 0o644); err != nil {
		t.Fatal(err)
	}

	// this one is already a 0-byte stub, but without the lock
	if err := os.WriteFile(stubPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(blkPath, []byte("BLK-block-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	mustWriteManifest(t, filepath.Join(streaming, "res_versions_streaming"),
		manifestRec{testUSM, realUSMmd5, "0e49653f1f722cce", realUSMsz},
		manifestRec{testBlk, "9f2c1e7a4b6d8053c1e2f7a9b0d4e6c8", "0e49653f1f722cce", 15},
	)

	mustWriteManifest(t, filepath.Join(video, "video_versions_streaming"),
		manifestRec{testUSM, realUSMmd5, "0e49653f1f722cce", realUSMsz},
		manifestRec{"StandaloneWindows64/battlePass.usm", realUSMmd5, "2eb975ee5999c12d", 64855840},
	)

	// The in-game checker trusts the persist set, so that is the only set the
	// cleaner may rewrite. The streaming manifests above stay untouched and
	// act as the control group for the assertions below.
	mustWriteManifest(t, filepath.Join(data, "Persistent", "res_versions_persist"),
		manifestRec{testUSM, realUSMmd5, "0e49653f1f722cce", realUSMsz},
		manifestRec{"StandaloneWindows64/battlePass.usm", realUSMmd5, "2eb975ee5999c12d", 64855840},
	)

	mustWriteManifest(t, filepath.Join(data, "Persistent", "data_versions_persist"),
		manifestRec{testBlk, "9f2c1e7a4b6d8053c1e2f7a9b0d4e6c8", "0e49653f1f722cce", 15},
	)

	t.Cleanup(func() {
		// everything the pass touches ends up with a deny-write ACL (the
		// manifests and base_res_version_hash are locked too), and TempDir
		// cleanup cannot remove those. Unlock the whole tree first.
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}

			_ = Unstub(p)

			return nil
		})
	})

	return Genshin{Root: root, Data: data, Biz: "hk4e_cn", Ver: "7.2.0"}, usmPath, stubPath, blkPath
}

func TestPostUpdateRestubsRestoredAssets(t *testing.T) {
	g, usmPath, _, _ := newTestInstall(t)

	before, err := os.Stat(usmPath)
	if err != nil {
		t.Fatal(err)
	}

	if before.Size() == 0 {
		t.Fatal("precondition: the cutscene should start at full size")
	}

	res, perr := PostUpdate(g, false)
	if perr != nil {
		t.Fatalf("PostUpdate reported errors: %v", perr)
	}

	after, err := os.Stat(usmPath)
	if err != nil {
		t.Fatal(err)
	}

	if after.Size() != 0 {
		t.Fatalf("usm not re-stubbed: still %d bytes", after.Size())
	}

	if len(res.Restubbed) != 1 || res.Restubbed[0] != usmPath {
		t.Errorf("Restubbed = %v, want [%s]", res.Restubbed, usmPath)
	}

	if res.FreedBytes != before.Size() {
		t.Errorf("FreedBytes = %d, want %d", res.FreedBytes, before.Size())
	}
}

func TestPostUpdateRepinsPersistManifests(t *testing.T) {
	g, _, _, blkPath := newTestInstall(t)

	if _, err := PostUpdate(g, false); err != nil {
		t.Fatalf("PostUpdate: %v", err)
	}

	for _, remote := range []string{testUSM, "StandaloneWindows64/battlePass.usm"} {
		rec := findRec(readManifest(t, filepath.Join(g.Data, "Persistent", "res_versions_persist")), remote)
		if rec == nil {
			t.Errorf("res_versions_persist no longer lists %s", remote)

			continue
		}

		if rec.MD5 != zeroMD5 || rec.Hash != zeroXXH || rec.FileSize != 0 {
			t.Errorf("res_versions_persist: %s = %s/%s/%d, want the empty-file triple",
				remote, rec.MD5, rec.Hash, rec.FileSize)
		}
	}

	// Streaming manifests are launcher-facing and must stay pristine.
	rec := findRec(readManifest(t, filepath.Join(g.Data, "StreamingAssets", "res_versions_streaming")), testUSM)
	if rec == nil {
		t.Fatalf("%s vanished from res_versions_streaming", testUSM)
	}

	if rec.MD5 != realUSMmd5 || rec.FileSize != realUSMsz {
		t.Errorf("res_versions_streaming was modified: %s/%d", rec.MD5, rec.FileSize)
	}

	// The .blk sharing data_versions_persist must keep its real values.
	rec = findRec(readManifest(t, filepath.Join(g.Data, "Persistent", "data_versions_persist")), testBlk)
	if rec == nil {
		t.Fatalf("%s vanished from data_versions_persist", testBlk)
	}

	raw, err := os.ReadFile(blkPath)
	if err != nil {
		t.Fatal(err)
	}

	if rec.FileSize != int64(len(raw)) {
		t.Errorf(".blk fileSize = %d, want %d", rec.FileSize, len(raw))
	}

	if rec.MD5 == zeroMD5 {
		t.Error(".blk md5 was blanked; only stubs should be blanked")
	}
}

func TestPostUpdateNormalizesExistingStubs(t *testing.T) {
	g, _, stubPath, _ := newTestInstall(t)

	res, err := PostUpdate(g, false)
	if err != nil && len(res.Relocked) == 0 {
		t.Fatalf("PostUpdate: %v", err)
	}

	if len(res.Relocked) != 1 || res.Relocked[0] != stubPath {
		t.Fatalf("Relocked = %v, want [%s]", res.Relocked, stubPath)
	}

	info, statErr := os.Stat(stubPath)
	if statErr != nil {
		t.Fatal(statErr)
	}

	if info.Size() != 0 {
		t.Errorf("%s: size = %d, want 0", stubPath, info.Size())
	}

	// v14 deliberately uses plain stubs: no ReadOnly attribute and no ACL.
	if info.Mode().Perm()&0o200 == 0 {
		t.Errorf("%s: still read-only, v14 stubs must be writable", stubPath)
	}

	if hasEveryoneDenyWrite(t, stubPath) {
		t.Errorf("%s: legacy deny-write ACE survived", stubPath)
	}
}

func TestPostUpdateIsIdempotent(t *testing.T) {
	g, _, _, _ := newTestInstall(t)

	first, err := PostUpdate(g, false)
	if err != nil {
		t.Fatalf("first PostUpdate: %v", err)
	}

	if len(first.Restubbed) == 0 {
		t.Fatal("first pass should have re-stubbed the restored cutscene")
	}

	second, err := PostUpdate(g, false)
	if err != nil {
		t.Fatalf("second PostUpdate: %v", err)
	}

	if len(second.Restubbed) != 0 {
		t.Errorf("second pass re-stubbed %d file(s), want 0", len(second.Restubbed))
	}

	if len(second.Manifests) != 0 {
		t.Errorf("second pass changed %d manifest(s), want 0", len(second.Manifests))
	}

	if second.FreedBytes != 0 {
		t.Errorf("second pass reclaimed %d bytes, want 0", second.FreedBytes)
	}
}

func TestManifestTrackedCoversVideoAssetsBase(t *testing.T) {
	g, usmPath, _, blkPath := newTestInstall(t)

	tracked := ManifestTracked(g)

	// the .usm is only reachable via the VideoAssets base, the .blk only via
	// AssetBundles -- both must be reported
	for _, want := range []string{usmPath, blkPath} {
		if _, ok := tracked[strings.ToLower(filepath.Clean(want))]; !ok {
			t.Errorf("%s not reported as manifest-tracked", want)
		}
	}

	untracked := filepath.Join(g.Root, "YuanShen.exe.i64")
	if _, ok := tracked[strings.ToLower(filepath.Clean(untracked))]; ok {
		t.Errorf("%s should not be manifest-tracked", untracked)
	}
}
