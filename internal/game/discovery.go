package game

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"gopkg.in/ini.v1"
)

func Discover(root string, warn func(error)) ([]Game, error) {
	var (
		games    []Game
		failures []error
	)

	installed := make(map[string]bool)
	dataBiz := func(name string) string {
		switch {
		case strings.EqualFold(name, "YuanShen_Data"):
			return "hk4e_cn"
		case strings.EqualFold(name, "GenshinImpact_Data"):
			return "hk4e_global"
		}

		return ""
	}

	addData := func(absolute, dataName, biz string) error {
		g := Game{Root: absolute, Data: filepath.Join(absolute, dataName), Biz: biz, Ver: "%UNKNOWN%"}

		info, err := os.Lstat(filepath.Join(g.Data, "StreamingAssets"))
		if err != nil {
			return fmt.Errorf("%s: no StreamingAssets: %w", g.Data, err)
		}

		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: no StreamingAssets", g.Data)
		}

		key := strings.ToLower(absolute)
		if installed[key] {
			return nil
		}

		if cfg, err := ini.Load(filepath.Join(absolute, "config.ini")); err == nil {
			var configuredBiz, ver string

			for _, section := range cfg.Sections() {
				for _, k := range section.Keys() {
					switch k.Name() {
					case "game_biz":
						configuredBiz = strings.Trim(strings.TrimSpace(k.String()), `"`)
					case "game_version":
						ver = strings.Trim(strings.TrimSpace(k.String()), `"`)
					}
				}
			}

			if strings.HasPrefix(configuredBiz, "hk4e") &&
				strings.HasPrefix(configuredBiz, "hk4e_global") == (biz == "hk4e_global") {
				g.Biz = configuredBiz
			}

			if ver != "" && ver != "." && ver != ".." &&
				!strings.ContainsFunc(ver, func(r rune) bool {
					return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '.' && r != '_' && r != '-'
				}) {
				g.Ver = ver
			}
		}

		installed[key] = true

		games = append(games, g)

		return nil
	}

	discoverUnder := func(root string) error {
		var errs []error

		_ = fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				errs = append(errs, err)

				return nil
			}

			if d.Type().IsRegular() {
				return nil
			}

			if biz := dataBiz(d.Name()); biz != "" {
				if absolute, err := filepath.Abs(filepath.Join(root, filepath.Dir(path))); err == nil {
					_ = addData(absolute, d.Name(), biz)
				}

				if d.IsDir() {
					return fs.SkipDir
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
				return fs.SkipDir
			}

			if strings.Count(path, "/") >= 20 {
				return fs.SkipDir
			}

			return nil
		})

		return errors.Join(errs...)
	}

	if root != "" {
		err := discoverUnder(filepath.Clean(root))

		return games, err
	}

	warnFailure := func(err error) {
		failures = append(failures, err)
		if warn != nil {
			warn(err)
		}
	}

	addInstall := func(path string) {
		path = filepath.Clean(path)

		absolute, err := filepath.Abs(path)
		if err == nil {
			if installed[strings.ToLower(absolute)] {
				return
			}

			var entries []os.DirEntry

			entries, err = os.ReadDir(absolute)
			if err == nil {
				for _, entry := range entries {
					if biz := dataBiz(entry.Name()); biz != "" && addData(absolute, entry.Name(), biz) == nil {
						return
					}
				}
			}
		}

		var dataName string

		biz := strings.ToLower(filepath.Base(path))
		if filepath.IsAbs(path) {
			switch biz {
			case "hk4e_cn":
				dataName = "YuanShen_Data"
			case "hk4e_global":
				dataName = "GenshinImpact_Data"
			}
		}

		if dataName != "" {
			absolute, err = filepath.Abs(filepath.Dir(path))
			if err == nil {
				err = addData(absolute, dataName, biz)
			}
		} else if err == nil {
			err = fmt.Errorf("%s: not found Genshin", absolute)
		}

		if err != nil {
			warnFailure(err)
		}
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
			failures = append(failures, err)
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

				for {
					match := logPathRe.FindIndex(data)
					if match == nil {
						break
					}

					root := filepath.Dir(string(data[match[0] : match[1]-1]))
					data = data[match[1]:]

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
		drives, err := windows.GetLogicalDrives()
		for letter := 'A'; letter <= 'Z'; letter++ {
			if err == nil && drives&(1<<(letter-'A')) == 0 {
				continue
			}

			root := fmt.Sprintf("%c:\\", letter)
			if _, err := os.Stat(root); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}

				failures = append(failures, err)

				continue
			}

			if err := discoverUnder(root); err != nil {
				warnFailure(err)
			}
		}
	}

	return games, errors.Join(failures...)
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
		name := strings.Map(func(r rune) rune {
			if r == ' ' {
				return -1
			}

			return unicode.ToLower(r)
		}, windows.UTF16ToString(entry.ExeFile[:]))

		switch name {
		case "yuanshen", "yuanshen.exe", "genshinimpact", "genshinimpact.exe":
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
