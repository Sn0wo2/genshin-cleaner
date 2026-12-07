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
	stateSchema    = 1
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

func legacyLinkPath(g game.Game) string {
	return filepath.Join(BackupRoot(g), LegacyLinkFile)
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

// GameLock is the per-game-version section of the unified lock file (lock.json). All
// bookkeeping the tool needs to undo its actions lives here: symbolic links
// into the resource library, files truncated and locked by the stub action,
// and manifests whose entries were rewritten. Slash-separated paths relative
// to the game root, original case preserved.
type GameLock struct {
	Library   string   `json:"library,omitempty"`
	Links     []string `json:"links,omitempty"`
	Stubbed   []string `json:"stubbed,omitempty"`
	Manifests []string `json:"manifests,omitempty"`
}

// Lock is the unified mapping file <root>/genshin-cleaner-backup/lock.json.
// It is the single index of everything the tool changed in a game directory;
// payload data (manifest backups) stays in regular files beside it.
type Lock struct {
	file *lockFile
	g    game.Game
}

type lockFile struct {
	Schema int                  `json:"version"`
	Games  map[string]*GameLock `json:"games"`
}

// LoadLock reads the lock file for the game. A missing file yields an empty
// section; a damaged file is an error, never silently dropped. A legacy
// links.json is migrated into the unified file.
func LoadLock(g game.Game) (*Lock, error) {
	st := &Lock{file: &lockFile{Schema: stateSchema}, g: g}

	data, err := os.ReadFile(LockPath(g))
	switch {
	case err == nil:
		// Tolerate editors that write a byte order mark (e.g. Notepad).
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

		if json.Unmarshal(data, st.file) != nil || st.file.Games == nil {
			return nil, fmt.Errorf("%s: invalid lock file", LockPath(g))
		}

		if st.file.Schema != 0 && st.file.Schema != stateSchema {
			return nil, fmt.Errorf("%s: unsupported lock file version %d", LockPath(g), st.file.Schema)
		}
	case errors.Is(err, fs.ErrNotExist):
		legacy, legacyVer, lerr := loadLegacyLinks(g)
		if lerr != nil && !errors.Is(lerr, fs.ErrNotExist) {
			return nil, lerr
		}

		if legacy != nil {
			key := legacyVer
			if key == "" || !validLockSectionKey(key) {
				key = g.Ver
			}

			st.file.Games = map[string]*GameLock{key: legacy}
		}
	default:
		return nil, err
	}

	if st.file.Games == nil {
		st.file.Games = map[string]*GameLock{}
	}

	// A hand-edited file may carry null sections; drop them instead of
	// handing nil to callers that dereference the fields.
	for ver, sec := range st.file.Games {
		if sec == nil {
			delete(st.file.Games, ver)
		}
	}

	return st, nil
}

// validLockSectionKey mirrors the version directory name rules: a section key
// becomes a directory component for backups, so it must stay a plain name.
func validLockSectionKey(v string) bool {
	return v != "." && v != ".." && !strings.ContainsAny(v, `/\:`) && !strings.ContainsFunc(v, func(r rune) bool {
		return r < 0x20 || strings.ContainsRune(`<>",|?*`, r)
	})
}

func loadLegacyLinks(g game.Game) (*GameLock, string, error) {
	data, err := os.ReadFile(legacyLinkPath(g))
	if err != nil {
		return nil, "", err
	}

	var legacy struct {
		Version string   `json:"version"`
		Library string   `json:"library"`
		Links   []string `json:"links"`
	}
	if json.Unmarshal(data, &legacy) != nil || legacy.Library == "" {
		return nil, "", fmt.Errorf("%s: invalid link state", legacyLinkPath(g))
	}

	return &GameLock{Library: legacy.Library, Links: legacy.Links}, legacy.Version, nil
}

// Game returns the section for the loaded game version, creating it if
// needed.
func (s *Lock) Game() *GameLock {
	sec, ok := s.file.Games[s.g.Ver]
	if !ok {
		sec = &GameLock{}
		s.file.Games[s.g.Ver] = sec
	}

	return sec
}

func (s *Lock) Peek() *GameLock {
	return s.file.Games[s.g.Ver]
}

// All returns every version section, for bookkeeping that spans game
// version upgrades.
func (s *Lock) All() map[string]*GameLock {
	return s.file.Games
}

// Save publishes the lock file atomically and drops the legacy links.json
// once the unified file exists. An empty file is removed outright: a game
// directory with nothing recorded carries no state.
func (s *Lock) Save() error {
	s.prune()

	path := LockPath(s.g)
	if len(s.file.Games) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		_ = os.Remove(legacyLinkPath(s.g))

		return nil
	}

	s.file.Schema = stateSchema

	data, err := json.MarshalIndent(s.file, "", "  ")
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

	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	_ = os.Remove(legacyLinkPath(s.g))

	return nil
}

func (s *Lock) prune() {
	for ver, sec := range s.file.Games {
		if sec == nil || (sec.Library == "" && len(sec.Links) == 0 && len(sec.Stubbed) == 0 && len(sec.Manifests) == 0) {
			delete(s.file.Games, ver)
		}
	}
}
