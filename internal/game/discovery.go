package game

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"gopkg.in/ini.v1"
)

func Discover(root string, warn func(error)) ([]Game, error) {
	dedupe := func(games []Game) []Game {
		seen := map[string]struct{}{}

		return slices.DeleteFunc(games, func(g Game) bool {
			key := strings.ToLower(g.Root)
			if _, ok := seen[key]; ok {
				return true
			}

			seen[key] = struct{}{}

			return false
		})
	}

	inspectData := func(root, dataName string) (Game, error) {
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

		if biz := config["game_biz"]; strings.HasPrefix(biz, "hk4e") &&
			strings.HasPrefix(biz, "hk4e_global") == (g.Biz == "hk4e_global") {
			g.Biz = biz
		}

		if ver := config["game_version"]; ver != "" && ver != "." && ver != ".." &&
			!strings.ContainsFunc(ver, func(r rune) bool {
				return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '.' && r != '_' && r != '-'
			}) {
			g.Ver = ver
		}

		return g, nil
	}

	discoverUnder := func(root string) ([]Game, error) {
		var (
			games []Game
			errs  error
		)

		root = filepath.Clean(root)

		_ = fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				errs = errors.Join(errs, err)

				return nil
			}

			if strings.EqualFold(d.Name(), "YuanShen_Data") || strings.EqualFold(d.Name(), "GenshinImpact_Data") {
				if g, err := inspectData(filepath.Join(root, filepath.Dir(path)), d.Name()); err == nil {
					games = append(games, g)
				}

				if d.IsDir() {
					return filepath.SkipDir
				}

				return nil
			}

			if !d.IsDir() || path == "." {
				return nil
			}

			switch strings.ToLower(d.Name()) {
			case "genshin-cleaner-backup", "windows", "$recycle.bin", "system volume information", "recovery",
				"$sysreset", "msocache", "perflogs", "temp", "intel", "amd", "nvidia",
				"scoop", "chocolatey", "windowsapps", "programdata", "msvc", "msvcshared",
				"node_modules", ".git", "venv", ".venv", "target":
				return filepath.SkipDir
			}

			if strings.Count(path, "/") >= 20 {
				return filepath.SkipDir
			}

			return nil
		})

		return games, errs
	}

	if root != "" {
		games, err := discoverUnder(root)

		return dedupe(games), err
	}

	var (
		games  []Game
		failed error
	)

	warnFailure := func(err error) {
		failed = errors.Join(failed, err)
		if warn != nil {
			warn(err)
		}
	}

	inspect := func(root string) (Game, error) {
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

	addInstall := func(path string) {
		path = filepath.Clean(path)
		g, err := inspect(path)
		if err != nil && filepath.IsAbs(path) {
			switch strings.ToLower(filepath.Base(path)) {
			case "hk4e_cn":
				g, err = inspectData(filepath.Dir(path), "YuanShen_Data")
			case "hk4e_global":
				g, err = inspectData(filepath.Dir(path), "GenshinImpact_Data")
			}
		}

		if err != nil {
			warnFailure(err)

			return
		}

		games = append(games, g)
	}

	for _, subkey := range [...]string{
		`Software\miHoYo\HYP\1_1\hk4e_cn`,
		`Software\Cognosphere\HYP\1_0\hk4e_global`,
		`Software\miHoYo\HYP\standalone\14_0\hk4e_cn\umfgRO5gh5\hk4e_cn`,
	} {
		key, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
		if err != nil {
			continue
		}

		value, _, err := key.GetStringValue("GameInstallPath")
		_ = key.Close()

		if err != nil || value == "" {
			continue
		}

		addInstall(value)
	}

	if len(games) == 0 {
		if home, err := os.UserHomeDir(); err != nil {
			failed = errors.Join(failed, err)
		} else {
			miHoYoDir := filepath.Join(home, "AppData", "LocalLow", "miHoYo")
			seen := map[string]struct{}{}
			logPathRe := regexp.MustCompile(`(?:[A-Za-z]:[\\/]|/)[^"\r\n]*?_Data[\\/]`)

			for _, entry := range []string{"原神", "Genshin Impact"} {
				entryDir, err := os.Stat(filepath.Join(miHoYoDir, entry))
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}

				if err != nil || !entryDir.IsDir() {
					if err != nil {
						warnFailure(err)
					}

					continue
				}

				data, err := os.ReadFile(filepath.Join(miHoYoDir, entry, "output_log.txt"))
				if err != nil {
					warnFailure(err)

					continue
				}

				for _, match := range logPathRe.FindAll(data, -1) {
					root := filepath.Dir(strings.TrimRight(string(match), `\/`))
					if _, ok := seen[root]; ok {
						continue
					}

					seen[root] = struct{}{}

					addInstall(root)
				}
			}
		}
	}

	if len(games) == 0 {
		for letter := 'A'; letter <= 'Z'; letter++ {
			root := fmt.Sprintf("%c:\\", letter)
			if _, err := os.Stat(root); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}

				failed = errors.Join(failed, err)

				continue
			}

			found, err := discoverUnder(root)
			if err != nil {
				warnFailure(err)
			}

			games = append(games, found...)
		}
	}

	return dedupe(games), failed
}

type Game struct {
	Root string `json:"root"`
	Data string `json:"data"`
	Biz  string `json:"biz"`
	Ver  string `json:"ver"`
}

func Running() (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}

	defer func() { _ = windows.CloseHandle(snapshot) }()

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return false, err
	}

	for {
		name := strings.ReplaceAll(strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])), " ", "")

		base := strings.TrimSuffix(name, ".exe")
		if base == "yuanshen" || base == "genshinimpact" {
			return true, nil
		}

		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return false, nil
			}

			return false, err
		}
	}
}
