package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

func VersionBackup(g game.Game) string {
	return filepath.Join(BackupRoot(g), g.Ver)
}

func ManifestBackup(g game.Game, p string) string {
	return filepath.Join(VersionBackup(g), filepath.FromSlash(GameRelative(g, p)))
}

func LockPath(g game.Game) string {
	return filepath.Join(BackupRoot(g), LockFileName)
}

func GameRelative(g game.Game, p string) string {
	rel, err := filepath.Rel(g.Root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Base(p)
	}

	return filepath.ToSlash(rel)
}

func LibraryPath(g game.Game, library, p string) string {
	return filepath.Join(library, filepath.FromSlash(GameRelative(g, p)))
}

type GameLock struct {
	Library string   `json:"library,omitempty"`
	Links   []string `json:"links,omitempty"`
}

type Lock struct {
	g     game.Game
	games map[string]*GameLock
}

func LoadLock(g game.Game) (*Lock, error) {
	st := &Lock{g: g}

	path := LockPath(g)

	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

		var file struct {
			Schema int                  `json:"version"`
			Games  map[string]*GameLock `json:"games"`
		}
		if json.Unmarshal(data, &file) != nil || file.Games == nil {
			return nil, fmt.Errorf("%s: invalid lock file", path)
		}

		if file.Schema != 0 && file.Schema != 1 {
			return nil, fmt.Errorf("%s: unsupported lock file version %d", path, file.Schema)
		}

		st.games = file.Games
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

			st.games = map[string]*GameLock{key: &legacy.GameLock}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	default:
		return nil, err
	}

	if st.games == nil {
		st.games = map[string]*GameLock{}
	}

	for ver, sec := range st.games {
		if sec == nil {
			delete(st.games, ver)
		}
	}

	return st, nil
}

func (s *Lock) Game() *GameLock {
	sec, ok := s.games[s.g.Ver]
	if !ok {
		sec = &GameLock{}
		s.games[s.g.Ver] = sec
	}

	return sec
}

func (s *Lock) All() map[string]*GameLock {
	return s.games
}

func (s *Lock) Save() error {
	for ver, sec := range s.games {
		if sec == nil || (sec.Library == "" && len(sec.Links) == 0) {
			delete(s.games, ver)
		}
	}

	path := LockPath(s.g)
	if len(s.games) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		return nil
	}

	data, err := json.MarshalIndent(struct {
		Schema int                  `json:"version"`
		Games  map[string]*GameLock `json:"games"`
	}{Schema: 1, Games: s.games}, "", "  ")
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

	tmpName := tmp.Name()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)

		return err
	}

	err = tmp.Close()
	if err == nil {
		err = os.Rename(tmpName, path)
	}

	if err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	_ = os.Remove(filepath.Join(BackupRoot(s.g), LegacyLinkFile))

	return nil
}
