package genshin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// stubState remembers which files the user actually asked to stub. Without
// it, --post-update would blindly re-stub every cleanup target after the
// launcher restored one file, including the 40 GB the user deliberately kept.
type stubState struct {
	Version string   `json:"version"`
	Paths   []string `json:"paths"`
}

func stubStatePath(g Genshin) string {
	return filepath.Join(g.Root, backupDir, "stubs.json")
}

func relToRoot(g Genshin, path string) string {
	rel, err := filepath.Rel(g.Root, path)
	if err != nil {
		return path
	}

	return filepath.ToSlash(rel)
}

// LoadStubPaths returns lower-case absolute paths recorded by --stub/--delete.
func LoadStubPaths(g Genshin) map[string]struct{} {
	data, err := os.ReadFile(stubStatePath(g))
	if err != nil {
		return nil
	}

	var st stubState
	if json.Unmarshal(data, &st) != nil || st.Version != g.Ver {
		return nil
	}

	out := make(map[string]struct{}, len(st.Paths))
	for _, rel := range st.Paths {
		out[strings.ToLower(filepath.Clean(filepath.Join(g.Root, filepath.FromSlash(rel))))] = struct{}{}
	}

	return out
}

// SaveStubPaths merges paths into the state file. A major-version bump starts
// a fresh file because the old relative paths may no longer mean anything.
func SaveStubPaths(g Genshin, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	existing := LoadStubPaths(g)

	st := stubState{Version: g.Ver}
	for p := range existing {
		st.Paths = append(st.Paths, relToRoot(g, p))
	}

	seen := make(map[string]struct{}, len(st.Paths))
	for _, p := range st.Paths {
		seen[strings.ToLower(p)] = struct{}{}
	}

	for _, p := range paths {
		rel := relToRoot(g, p)
		if _, ok := seen[strings.ToLower(rel)]; ok {
			continue
		}

		seen[strings.ToLower(rel)] = struct{}{}
		st.Paths = append(st.Paths, rel)
	}

	slices.Sort(st.Paths)

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	path := stubStatePath(g)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o600)
}

// RemoveStubPaths drops paths from the state file (used by --unstub).
func RemoveStubPaths(g Genshin, paths []string) error {
	drop := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		drop[strings.ToLower(relToRoot(g, p))] = struct{}{}
	}

	data, err := os.ReadFile(stubStatePath(g))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}

	var st stubState
	if json.Unmarshal(data, &st) != nil {
		return nil
	}

	st.Paths = slices.DeleteFunc(st.Paths, func(p string) bool {
		_, ok := drop[strings.ToLower(p)]

		return ok
	})

	if len(st.Paths) == 0 {
		return os.Remove(stubStatePath(g))
	}

	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(stubStatePath(g), out, 0o600)
}
