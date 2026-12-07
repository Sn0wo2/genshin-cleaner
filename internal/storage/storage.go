package storage

import (
	"path/filepath"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
)

const (
	BackupDir     = "genshin-cleaner-backup"
	LinkStateFile = "links.json"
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

func LinkState(g game.Game) string {
	return filepath.Join(BackupRoot(g), LinkStateFile)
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
