package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
)

const (
	BackupDir      = "genshin-cleaner-backup"
	LockFileName   = "lock.json"
	LegacyLinkFile = "links.json"
)

func BackupRoot(g game.Game) string {
	return filepath.Join(g.Root, BackupDir)
}

func ManifestBackup(g game.Game, p string) string {
	return filepath.Join(BackupRoot(g), g.Ver, GameRelative(g, p))
}

func LockPath(g game.Game) string {
	return filepath.Join(BackupRoot(g), LockFileName)
}

func GameRelative(g game.Game, p string) string {
	rel, err := filepath.Rel(g.Root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return filepath.Base(p)
	}

	return filepath.ToSlash(rel)
}

type GameLock struct {
	Library string   `json:"library,omitempty"`
	Links   []string `json:"links,omitempty"`
}

type Lock struct {
	g      game.Game
	Schema int                  `json:"version"`
	Games  map[string]*GameLock `json:"games"`
}

func LoadLock(g game.Game) (*Lock, error) {
	st := &Lock{g: g}

	path := LockPath(g)

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

		if json.Unmarshal(data, st) != nil || st.Games == nil {
			return nil, fmt.Errorf("%s: invalid lock file", path)
		}

		if st.Schema != 0 && st.Schema != 1 {
			return nil, fmt.Errorf("%s: unsupported lock file version %d", path, st.Schema)
		}

	case errors.Is(err, fs.ErrNotExist):
		legacyPath := filepath.Join(BackupRoot(g), LegacyLinkFile)

		legacyData, err := os.ReadFile(legacyPath)
		if err == nil {
			var legacy struct {
				Version string `json:"version"`
				GameLock
			}
			if json.Unmarshal(legacyData, &legacy) != nil || legacy.Library == "" {
				return nil, fmt.Errorf("%s: invalid link state", legacyPath)
			}

			key := legacy.Version
			if key == "" || key == "." || key == ".." || strings.ContainsAny(key, `/\:`) ||
				strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || strings.ContainsRune(`<>",|?*`, r) }) {
				key = g.Ver
			}

			st.Games = map[string]*GameLock{key: &legacy.GameLock}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	default:
		return nil, err
	}

	st.Schema = 1
	if st.Games == nil {
		st.Games = map[string]*GameLock{}
	}

	for ver, sec := range st.Games {
		if sec == nil {
			delete(st.Games, ver)

			continue
		}

		for _, rel := range sec.Links {
			if !filepath.IsLocal(rel) || filepath.Clean(rel) == "." {
				return nil, fmt.Errorf("%s: invalid link path %q", path, rel)
			}
		}
	}

	return st, nil
}

func (s *Lock) Game() *GameLock {
	sec, ok := s.Games[s.g.Ver]
	if !ok {
		sec = &GameLock{}
		s.Games[s.g.Ver] = sec
	}

	return sec
}

func (s *Lock) Save() error {
	maps.DeleteFunc(s.Games, func(_ string, sec *GameLock) bool {
		return sec == nil || sec.Library == "" && len(sec.Links) == 0
	})

	path := LockPath(s.g)
	if len(s.Games) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		return nil
	}

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".lock-*.json")
	if err != nil {
		return err
	}

	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())

		return err
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())

		return err
	}

	_ = os.Remove(filepath.Join(BackupRoot(s.g), LegacyLinkFile))

	return nil
}
