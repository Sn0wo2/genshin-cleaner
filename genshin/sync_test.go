//go:build windows

package genshin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistManifestsOnlyPersistSet(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "YuanShen_Data")
	persist := filepath.Join(data, "Persistent")
	streaming := filepath.Join(data, "StreamingAssets")

	files := []string{
		filepath.Join(persist, "res_versions_persist"),
		filepath.Join(persist, "data_versions_persist"),
		filepath.Join(persist, "silence_data_versions_persist"),
		filepath.Join(persist, "AudioAssets", "audio_versions"),
		filepath.Join(persist, "res_versions_persist.bak"),
		filepath.Join(persist, "res_versions_persist.fufu_orig"),
		filepath.Join(persist, "res_versions_remote"),
		filepath.Join(streaming, "res_versions_streaming"),
		filepath.Join(root, "pkg_version"),
	}

	for _, p := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	g := Genshin{Root: root, Data: data, Biz: "hk4e_cn", Ver: "7.2.0"}

	got, err := PersistManifests(g)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 4 {
		t.Fatalf("PersistManifests = %v, want the four persist/audio manifests", got)
	}

	for _, p := range got {
		base := strings.ToLower(filepath.Base(p))
		if strings.Contains(base, "streaming") || base == "pkg_version" || strings.HasSuffix(base, ".bak") || strings.Contains(base, ".fufu_orig") || strings.Contains(base, "remote") {
			t.Errorf("unexpected manifest in persist set: %s", p)
		}
	}
}

func TestSyncManifestsPinsTripleAndCleansArtifacts(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "YuanShen_Data")
	persist := filepath.Join(data, "Persistent")
	streaming := filepath.Join(data, "StreamingAssets")

	stub := filepath.Join(streaming, "VideoAssets", "StandaloneWindows64", "Cs_Test.usm")
	twin := filepath.Join(persist, "VideoAssets", "StandaloneWindows64", "Cs_Test.usm")
	unique := filepath.Join(persist, "VideoAssets", "StandaloneWindows64", "OnlyHere.usm")
	tmp := filepath.Join(persist, "VideoAssets", "StandaloneWindows64", "partial.usm.tmp")
	remote := filepath.Join(persist, "res_versions_remote")

	for _, p := range []string{stub, twin, unique, tmp, remote} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(stub, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(twin, []byte("patched copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(unique, []byte("only persistent copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(tmp, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(remote, []byte("remote"), 0o644); err != nil {
		t.Fatal(err)
	}

	mustWriteManifest(t, filepath.Join(persist, "res_versions_persist"),
		manifestRec{"StandaloneWindows64/Cs_Test.usm", "11111111111111111111111111111111", "2222222222222222", 12345},
		manifestRec{"StandaloneWindows64/OnlyHere.usm", "33333333333333333333333333333333", "4444444444444444", 10},
	)
	mustWriteManifest(t, filepath.Join(streaming, "res_versions_streaming"),
		manifestRec{"StandaloneWindows64/Cs_Test.usm", "11111111111111111111111111111111", "2222222222222222", 12345},
	)
	mustWriteManifest(t, filepath.Join(persist, "res_revision"), manifestRec{})

	// use a revision larger than any real server value so the test is not
	// affected by the host machine's info.txt
	if err := os.WriteFile(filepath.Join(persist, "res_revision"), []byte("999999999999"), 0o644); err != nil {
		t.Fatal(err)
	}

	g := Genshin{Root: root, Data: data, Biz: "hk4e_cn", Ver: "7.2.0"}

	res, err := SyncManifests(g, []string{stub})
	if err != nil {
		t.Fatalf("SyncManifests: %v", err)
	}

	rec := findRec(readManifest(t, filepath.Join(persist, "res_versions_persist")), "StandaloneWindows64/Cs_Test.usm")
	if rec == nil || rec.MD5 != zeroMD5 || rec.Hash != zeroXXH || rec.FileSize != 0 {
		t.Fatalf("stub entry not pinned: %+v", rec)
	}

	// The unique Persistent copy must survive; the twin and the .tmp must go.
	if _, err := os.Stat(unique); err != nil {
		t.Errorf("unique Persistent file was deleted: %v", err)
	}

	for _, p := range []string{twin, tmp, remote} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s was not removed (err=%v)", p, err)
		}
	}

	if res.RemovedCount != 3 {
		t.Errorf("RemovedCount = %d, want 3", res.RemovedCount)
	}

	if res.KeptCount != 1 {
		t.Errorf("KeptCount = %d, want 1", res.KeptCount)
	}

	// Streaming manifest is the control group.
	control := findRec(readManifest(t, filepath.Join(streaming, "res_versions_streaming")), "StandaloneWindows64/Cs_Test.usm")
	if control == nil || control.MD5 != "11111111111111111111111111111111" || control.FileSize != 12345 {
		t.Errorf("streaming manifest was modified: %+v", control)
	}

	if res.Revision != "999999999999" {
		t.Errorf("Revision = %s, want 999999999999", res.Revision)
	}

	for _, name := range []string{"res_revision", "res_revision_eternal"} {
		raw, err := os.ReadFile(filepath.Join(persist, name))
		if err != nil {
			t.Fatal(err)
		}

		if string(raw) != "999999999999" {
			t.Errorf("%s = %q, want 999999999999", name, raw)
		}
	}
}

func TestSyncManifestsIsIdempotent(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "YuanShen_Data")
	persist := filepath.Join(data, "Persistent")
	stub := filepath.Join(data, "StreamingAssets", "VideoAssets", "StandaloneWindows64", "Cs_Test.usm")

	if err := os.MkdirAll(filepath.Dir(stub), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(persist, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(stub, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	mustWriteManifest(t, filepath.Join(persist, "res_versions_persist"),
		manifestRec{"StandaloneWindows64/Cs_Test.usm", "11111111111111111111111111111111", "2222222222222222", 12345},
	)

	if err := os.WriteFile(filepath.Join(persist, "res_revision"), []byte("999999999999"), 0o644); err != nil {
		t.Fatal(err)
	}

	g := Genshin{Root: root, Data: data, Biz: "hk4e_cn", Ver: "7.2.0"}

	first, err := SyncManifests(g, []string{stub})
	if err != nil || first.Entries != 1 {
		t.Fatalf("first sync: entries=%d err=%v", first.Entries, err)
	}

	second, err := SyncManifests(g, []string{stub})
	if err != nil {
		t.Fatal(err)
	}

	if second.Entries != 0 || len(second.Manifests) != 0 {
		t.Errorf("second sync changed %d entries / %d manifests, want 0", second.Entries, len(second.Manifests))
	}
}
