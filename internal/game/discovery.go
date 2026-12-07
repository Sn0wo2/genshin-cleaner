package game

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/ini.v1"
)

const backupDir = "genshin-cleaner-backup"

func Discover(root string) ([]Game, error) {
	var (
		games []Game
		errs  error
	)

	root = filepath.Clean(root)

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = errors.Join(errs, err)

			return nil
		}

		if strings.EqualFold(d.Name(), "YuanShen_Data") || strings.EqualFold(d.Name(), "GenshinImpact_Data") {
			if g, err := inspectData(filepath.Dir(path), d.Name()); err == nil {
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

		if strings.Count(strings.TrimPrefix(path, root), string(os.PathSeparator)) > 20 {
			return filepath.SkipDir
		}

		return nil
	})

	return games, errs
}

func Inspect(root string) (Game, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return Game{}, err
	}

	entries, err := os.ReadDir(absolute)
	if err != nil {
		return Game{}, err
	}

	for _, entry := range entries {
		if g, err := inspectData(absolute, entry.Name()); err == nil {
			return g, nil
		}
	}

	return Game{}, fmt.Errorf("%s: not found Genshin", absolute)
}

func inspectData(root, dataName string) (Game, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return Game{}, err
	}

	g := Game{Root: absolute, Data: filepath.Join(absolute, dataName), Ver: "%UNKNOWN%"}

	switch {
	case strings.EqualFold(dataName, "YuanShen_Data"):
		g.Biz = "hk4e_cn"
	case strings.EqualFold(dataName, "GenshinImpact_Data"):
		g.Biz = "hk4e_global"
	default:
		return Game{}, fmt.Errorf("%s: not found Genshin", absolute)
	}

	if info, err := os.Lstat(filepath.Join(g.Data, "StreamingAssets")); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Game{}, fmt.Errorf("%s: no StreamingAssets: %w", g.Data, err)
	}

	config := make(map[string]string)

	if cfg, err := ini.Load(filepath.Join(absolute, "config.ini")); err == nil {
		for _, section := range cfg.Sections() {
			for _, key := range section.Keys() {
				config[key.Name()] = strings.Trim(strings.TrimSpace(key.String()), `"`)
			}
		}
	}

	if biz := config["game_biz"]; strings.HasPrefix(biz, "hk4e") && bizCompatible(dataName, biz) {
		g.Biz = biz
	}

	if ver := config["game_version"]; ver != "" && validVersionName(ver) {
		g.Ver = ver
	}

	return g, nil
}

func validVersionName(v string) bool {
	if v == "" || v == "." || v == ".." {
		return false
	}

	// The value names the per-version backup directory, so it must stay a
	// plain Windows-safe component: letters, digits, dot, underscore, dash.
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}

	return true
}

func bizCompatible(dataName, biz string) bool {
	if strings.EqualFold(dataName, "GenshinImpact_Data") {
		return strings.HasPrefix(biz, "hk4e_global")
	}

	return !strings.HasPrefix(biz, "hk4e_global")
}
