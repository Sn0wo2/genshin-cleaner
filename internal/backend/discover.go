package backend

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"golang.org/x/sys/windows/registry"
)

var logPathRe = regexp.MustCompile(`(?:[A-Za-z]:[\\/]|/)[^"\r\n]*?_Data[\\/]`)

var registryKeys = []string{
	`Software\miHoYo\HYP\1_1\hk4e_cn`,
	`Software\Cognosphere\HYP\1_0\hk4e_global`,
	`Software\miHoYo\HYP\standalone\14_0\hk4e_cn\umfgRO5gh5\hk4e_cn`,
}

func discoverGames(root string) ([]game.Game, error) {
	if root != "" {
		games, err := game.Discover(root)

		return dedupe(games), err
	}

	var (
		games  []game.Game
		failed error
	)

	for _, subkey := range registryKeys {
		key, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
		if err != nil {
			continue
		}

		value, _, err := key.GetStringValue("GameInstallPath")
		_ = key.Close()

		if err != nil || value == "" {
			continue
		}

		if g, err := game.Inspect(value); err == nil {
			games = append(games, g)
		} else {
			failed = errors.Join(failed, err)
			logWarn(err.Error())
		}
	}

	if len(games) == 0 {
		games, failed = discoverFromLogs(games, failed)
	}

	if len(games) == 0 {
		games, failed = discoverFromDrives(games, failed)
	}

	return dedupe(games), failed
}

func discoverFromLogs(games []game.Game, failed error) ([]game.Game, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return games, errors.Join(failed, err)
	}

	miHoYoDir := filepath.Join(home, "AppData", "LocalLow", "miHoYo")
	seen := map[string]struct{}{}

	for _, entry := range []string{"原神", "Genshin Impact"} {
		entryDir, err := os.Stat(filepath.Join(miHoYoDir, entry))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil || !entryDir.IsDir() {
			if err != nil {
				failed = errors.Join(failed, err)
				logWarn(err.Error())
			}

			continue
		}

		data, err := os.ReadFile(filepath.Join(miHoYoDir, entry, "output_log.txt"))
		if err != nil {
			failed = errors.Join(failed, err)
			logWarn(err.Error())

			continue
		}

		for _, match := range logPathRe.FindAll(data, -1) {
			root := filepath.Dir(strings.TrimRight(string(match), `\/`))
			if _, ok := seen[root]; ok {
				continue
			}

			seen[root] = struct{}{}

			if g, err := game.Inspect(root); err == nil {
				games = append(games, g)
			} else {
				failed = errors.Join(failed, err)
				logWarn(err.Error())
			}
		}
	}

	return games, failed
}

func discoverFromDrives(games []game.Game, failed error) ([]game.Game, error) {
	for letter := 'A'; letter <= 'Z'; letter++ {
		root := fmt.Sprintf("%c:\\", letter)
		if _, err := os.Stat(root); err != nil {
			// A missing drive letter is normal; anything else (a card reader
			// without media, an access denial) is worth reporting.
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}

			failed = errors.Join(failed, err)

			continue
		}

		found, err := game.Discover(root)
		if err != nil {
			failed = errors.Join(failed, err)
			logWarn(err.Error())
		}

		games = append(games, found...)
	}

	return games, failed
}

func dedupe(games []game.Game) []game.Game {
	seen := map[string]struct{}{}

	return slices.DeleteFunc(games, func(g game.Game) bool {
		key := strings.ToLower(g.Root)
		if _, ok := seen[key]; ok {
			return true
		}

		seen[key] = struct{}{}

		return false
	})
}
