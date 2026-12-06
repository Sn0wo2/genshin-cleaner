package genshin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/ini.v1"
)

func DiscoverGenshins(root string) ([]Genshin, error) {
	var (
		games []Genshin
		errs  error
	)

	root = filepath.Clean(root)

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = errors.Join(errs, err)

			return nil
		}

		if strings.EqualFold(d.Name(), "YuanShen_Data") || strings.EqualFold(d.Name(), "GenshinImpact_Data") {
			if g, err := InspectGenshin(filepath.Dir(path)); err == nil {
				games = append(games, g)
			}

			if d.IsDir() {
				return filepath.SkipDir
			}

			return nil
		}

		if !d.IsDir() || path == root {
			return nil
		}

		switch strings.ToLower(d.Name()) {
		case backupDir, "windows", "$recycle.bin", "system volume information", "recovery",
			"$sysreset", "msocache", "perflogs", "temp", "intel", "amd", "nvidia",
			"scoop", "chocolatey", "windowsapps", "programdata", "msvc", "msvcshared",
			"node_modules", ".git", "venv", ".venv", "target":
			return filepath.SkipDir
		}

		if strings.Count(strings.TrimPrefix(path, root), string(os.PathSeparator)) > 20 { // 顶多 20 深度吧, 不然太慢了
			return filepath.SkipDir
		}

		return nil
	})

	return games, errs
}

func InspectGenshin(root string) (Genshin, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return Genshin{}, err
	}

	entries, err := os.ReadDir(absolute)
	if err != nil {
		return Genshin{}, err
	}

	for _, entry := range entries {
		game := Genshin{Root: absolute, Data: filepath.Join(absolute, entry.Name()), Ver: "%UNKNOWN%"}

		switch {
		case strings.EqualFold(entry.Name(), "YuanShen_Data"):
			game.Biz = "hk4e_cn"
		case strings.EqualFold(entry.Name(), "GenshinImpact_Data"):
			game.Biz = "hk4e_global"
		default:
			continue
		}

		if info, err := os.Stat(filepath.Join(game.Data, "StreamingAssets")); err != nil || !info.IsDir() {
			continue
		}

		config := make(map[string]string)

		if cfg, err := ini.Load(filepath.Join(absolute, "config.ini")); err == nil {
			for _, section := range cfg.Sections() {
				for _, key := range section.Keys() {
					config[key.Name()] = strings.Trim(strings.TrimSpace(key.String()), `"`)
				}
			}
		}

		if biz := config["game_biz"]; strings.HasPrefix(biz, "hk4e") { // hk4e_cn | hk4e_global | hk4e_bilibili
			game.Biz = biz
		}

		if ver := config["game_version"]; ver != "" {
			game.Ver = ver
		}

		return game, nil
	}

	return Genshin{}, fmt.Errorf("%s: not found Genshin", absolute)
}
