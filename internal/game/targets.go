package game

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/go-version"
)

type ScanRule struct {
	Id      string                 `json:"id"`
	Params  []string               `json:"params,omitempty"`
	Targets map[string]fs.DirEntry `json:"targets"`
}

type cutsceneRule struct {
	Id       string
	Keywords []string
}

var cutsceneRules = []cutsceneRule{
	{"cutsceneBoy", []string{"boy"}},
	{"cutsceneGirl", []string{"girl"}},
	{"cutsceneMondstadt", []string{"mengde", "mdaq", "venti", "wdlq", "ambor"}},
	{"cutsceneLiyue", []string{"liyue", "lyaq", "ly_", "lq10", "lq11", "xiaopersonal", "shenhebattle", "yunjinopera"}},
	{"cutsceneInazuma", []string{"inazuma", "daoqi", "200803", "200806", "200919", "201104", "200211", "lq12", "shougunboss", "wanyexian"}},
	{"cutsceneSumeru", []string{"sumeru", "xm_", "lq13"}},
	{"cutsceneFontaine", []string{"fontaine", "lq14"}},
	{"cutsceneNatlan", []string{"natlan", "lq15"}},
	{"cutsceneNodKrai", []string{"nodkrai", "nk_", "lq16"}},
	{"cutsceneSnezhnaya", []string{"zd_", "aq70"}},
	{"cutsceneEvents", []string{"battlepass", "changeweather", "eq", "fd_", "gy", "memories", "reunion", "shieldingresources"}},
}

func CollectRules(g Game) ([]ScanRule, error) {
	for _, path := range []string{g.Root, g.Data} {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}

	streaming := filepath.Join(g.Data, "StreamingAssets")
	webCaches := filepath.Join(g.Data, "webCaches")

	entries, err := os.ReadDir(webCaches)

	var errs error

	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// The cache scan failed, but the other categories may still scan
		// fine; keep going and report the error with the results.
		errs = errors.Join(errs, err)
		entries = nil
	}

	scan := func(root string, match func(string) bool) map[string]fs.DirEntry {
		targets, err := scanFiles(root, match)
		errs = errors.Join(errs, err)

		return targets
	}

	cutscenes := make(map[string]map[string]fs.DirEntry, len(cutsceneRules)+1)
	for _, r := range cutsceneRules {
		cutscenes[r.Id] = make(map[string]fs.DirEntry)
	}

	cutscenes["cutsceneOther"] = make(map[string]fs.DirEntry)

	for _, persistent := range []bool{false, true} {
		cwd := filepath.Join(streaming, "VideoAssets")
		if persistent {
			cwd = filepath.Join(g.Data, "Persistent", "VideoAssets")
		}

		for path, entry := range scan(cwd, nil) {
			name := strings.ToLower(filepath.Base(path))

			video := strings.HasSuffix(name, ".usm") || strings.HasSuffix(name, ".usm.bak")
			if !video && !persistent {
				continue
			}

			id := "cutsceneOther"

			if video {
				for _, r := range cutsceneRules {
					if slices.ContainsFunc(r.Keywords, func(kw string) bool { return strings.Contains(name, kw) }) {
						id = r.Id

						break
					}
				}
			}

			cutscenes[id][path] = entry
		}
	}

	logs := scan(g.Data, func(rel string) bool {
		rel = strings.ToLower(rel)

		return rel == "persistent/downloaderror.log" || strings.HasSuffix(rel, ".tmp") || strings.HasSuffix(rel, ".bak")
	})
	topLogs, err := scanTopLevel(g.Root, func(rel string) bool {
		return strings.HasSuffix(rel, ".log")
	})

	errs = errors.Join(errs, err)

	maps.Copy(logs, topLogs)

	ugc := scan(filepath.Join(streaming, "AudioAssets", "BeyondUGC"), nil)
	maps.Copy(ugc, scan(filepath.Join(g.Data, "Persistent", "AudioAssets", "BeyondUGC"), nil))

	audioPacks := scan(filepath.Join(streaming, "AudioAssets"), func(rel string) bool {
		lower := strings.ToLower(rel)

		return !strings.HasPrefix(lower, "beyondugc/") && !strings.HasPrefix(lower, "musicgame/")
	})

	rules := make([]ScanRule, 0, len(cutsceneRules)+5)
	for _, r := range cutsceneRules {
		rules = append(rules, ScanRule{Id: r.Id, Targets: cutscenes[r.Id]})
	}

	rules = append(rules, ScanRule{Id: "cutsceneOther", Targets: cutscenes["cutsceneOther"]})

	rules = append(rules,
		ScanRule{Id: "beyondUgc", Targets: ugc},
		ScanRule{Id: "musicGame", Targets: scan(filepath.Join(streaming, "AudioAssets", "MusicGame"), nil)},
		ScanRule{Id: "audioAssets", Targets: audioPacks},
		ScanRule{Id: "logsJunk", Targets: logs},
	)

	var versions []*version.Version

	for _, entry := range entries {
		if entry.IsDir() {
			if ver, err := version.NewVersion(entry.Name()); err == nil {
				versions = append(versions, ver)
			}
		}
	}

	slices.SortFunc(versions, (*version.Version).Compare)

	if len(versions) > 0 {
		newest := versions[len(versions)-1]
		oldCaches := make(map[string]fs.DirEntry)

		for _, cache := range versions[:len(versions)-1] {
			if cache.Compare(newest) >= 0 {
				continue
			}

			maps.Copy(oldCaches, scan(filepath.Join(webCaches, cache.Original()), nil))
		}

		rules = append(rules, ScanRule{Id: "oldWebCaches", Params: []string{versions[len(versions)-1].String()}, Targets: oldCaches})
	}

	return slices.DeleteFunc(rules, func(r ScanRule) bool { return len(r.Targets) == 0 }), errs
}

func scanTopLevel(root string, match func(rel string) bool) (map[string]fs.DirEntry, error) {
	targets := make(map[string]fs.DirEntry)

	entries, err := os.ReadDir(root)
	if err != nil {
		return targets, err
	}

	for _, entry := range entries {
		if entry.IsDir() || !match(strings.ToLower(filepath.ToSlash(entry.Name()))) {
			continue
		}

		targets[filepath.Join(root, entry.Name())] = entry
	}

	return targets, nil
}

func scanFiles(root string, match func(string) bool) (map[string]fs.DirEntry, error) {
	targets := make(map[string]fs.DirEntry)

	info, err := os.Lstat(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return targets, err
		}

		return targets, nil
	}

	if info.Mode()&os.ModeSymlink != 0 {
		return targets, nil
	}

	var errs error

	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = errors.Join(errs, err)
			}

			return nil
		}

		if entry.IsDir() {
			return nil
		}

		relative, err := filepath.Rel(root, path)
		if err != nil {
			errs = errors.Join(errs, err)

			return nil
		}

		if match == nil || match(filepath.ToSlash(relative)) {
			targets[path] = entry
		}

		return nil
	})

	return targets, errs
}
