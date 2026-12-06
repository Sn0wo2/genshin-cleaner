//go:build windows

package genshin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStubStateRoundTrip(t *testing.T) {
	root := t.TempDir()
	g := Genshin{Root: root, Data: filepath.Join(root, "YuanShen_Data"), Biz: "hk4e_cn", Ver: "7.2.0"}

	a := filepath.Join(root, "YuanShen_Data", "StreamingAssets", "VideoAssets", "a.usm")
	b := filepath.Join(root, "YuanShen_Data", "StreamingAssets", "VideoAssets", "b.usm")

	if err := SaveStubPaths(g, []string{a, b}); err != nil {
		t.Fatal(err)
	}

	got := LoadStubPaths(g)
	if len(got) != 2 {
		t.Fatalf("LoadStubPaths = %v, want 2 entries", got)
	}

	if err := RemoveStubPaths(g, []string{a}); err != nil {
		t.Fatal(err)
	}

	got = LoadStubPaths(g)
	if len(got) != 1 {
		t.Fatalf("after RemoveStubPaths = %v, want 1 entry", got)
	}
}

func TestPostUpdateOnlyTouchesRecordedStubs(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "YuanShen_Data")
	video := filepath.Join(data, "StreamingAssets", "VideoAssets", "StandaloneWindows64")
	persist := filepath.Join(data, "Persistent")

	if err := os.MkdirAll(video, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(persist, 0o755); err != nil {
		t.Fatal(err)
	}

	cleaned := filepath.Join(video, "cleaned.usm")
	kept := filepath.Join(video, "kept.usm")

	if err := os.WriteFile(cleaned, []byte("restored by launcher"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(kept, []byte("user wants this one"), 0o644); err != nil {
		t.Fatal(err)
	}

	mustWriteManifest(t, filepath.Join(persist, "res_versions_persist"),
		manifestRec{"StandaloneWindows64/cleaned.usm", "11111111111111111111111111111111", "2222222222222222", 22},
		manifestRec{"StandaloneWindows64/kept.usm", "33333333333333333333333333333333", "4444444444444444", 19},
	)

	g := Genshin{Root: root, Data: data, Biz: "hk4e_cn", Ver: "7.2.0"}
	if err := SaveStubPaths(g, []string{cleaned}); err != nil {
		t.Fatal(err)
	}

	if _, err := PostUpdate(g, false); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(cleaned)
	if err != nil || info.Size() != 0 {
		t.Fatalf("cleaned.usm = %v/%v, want 0 bytes", info, err)
	}

	info, err = os.Stat(kept)
	if err != nil || info.Size() == 0 {
		t.Fatalf("kept.usm was modified: %v/%v", info, err)
	}

	rec := findRec(readManifest(t, filepath.Join(persist, "res_versions_persist")), "StandaloneWindows64/kept.usm")
	if rec == nil || rec.MD5 != "33333333333333333333333333333333" {
		t.Errorf("kept.usm manifest entry changed: %+v", rec)
	}
}
