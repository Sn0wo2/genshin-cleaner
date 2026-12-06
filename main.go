//go:build windows

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/genshin"
	"github.com/Sn0wo2/genshin-cleaner/stdjson"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/spf13/pflag"
	"golang.org/x/sys/windows/registry"
)

func main() {
	os.Exit(run())
}

func run() (code int) {
	var opts struct {
		list            bool
		delete          bool
		stub            bool
		unstub          bool
		stubs           bool
		editor          bool
		debug           bool
		stdin           bool
		selectionFile   string
		resultFile      string
		protocol        int
		noManifest      bool
		restoreManifest bool
		postUpdate      bool
	}
	pflag.BoolVar(&opts.list, "list", false, "list detected installs and exit")
	pflag.BoolVar(&opts.postUpdate, "post-update", false, "re-stub cleanup targets restored by a launcher update and re-pin the manifests")
	pflag.BoolVar(&opts.noManifest, "no-manifest", false, "do not rewrite or back up the persist manifests when deleting or stubbing")
	pflag.BoolVar(&opts.restoreManifest, "restore-manifest", false, "restore the persist manifests saved before the first cleanup of this game version and exit")
	pflag.BoolVar(&opts.delete, "delete", false, "actually delete untracked files (default: dry run)")
	pflag.BoolVar(&opts.stub, "stub", false, "replace cleanup targets with plain 0-byte stubs and sync the persist manifests")
	pflag.BoolVar(&opts.unstub, "unstub", false, "remove legacy stub locks and restore their persist manifest entries")
	pflag.BoolVar(&opts.stubs, "stubs", false, "list stubbed (0-byte) cleanup targets and exit")
	pflag.BoolVar(&opts.editor, "editor", false, "also clean BeyondAssistEditor (UGC editor)")
	pflag.BoolVar(&opts.stdin, "stdin", false, `read selection JSON {"keep":[],"drop":[]} from stdin`)
	pflag.StringVar(&opts.selectionFile, "selection-file", "", `read selection JSON {"keep":[],"drop":[]} from file (used to hand state to an elevated relaunch)`)
	pflag.StringVar(&opts.resultFile, "result-file", "", "write the JSON result to a new file instead of stdout")
	pflag.BoolVar(&opts.debug, "debug", false, "pretty-print output and emit debug logs")
	pflag.IntVar(&opts.protocol, "protocol", stdjson.Protocol, "caller's max protocol version")
	pflag.Parse()

	input := os.Stdin

	var inputErr error

	if opts.selectionFile != "" {
		input, inputErr = os.Open(opts.selectionFile)
	}

	output := os.Stdout

	if opts.resultFile != "" {
		file, err := os.OpenFile(opts.resultFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			stdjson.Init(opts.debug)
			emitResult(stdjson.StatusResultFailed, "open result file: "+err.Error(), stdjson.NoData())

			return 1
		}

		output = file
	}

	stdjson.InitTo(opts.debug, output)

	// Unexpected panics must reach the caller as a failed result (with stack)
	// instead of only crashing to stderr, where the UI would lose the details.
	defer func() {
		if r := recover(); r != nil {
			emitResult(stdjson.StatusResultFailed,
				fmt.Sprintf("backend panic: %v\n%s", r, debug.Stack()), stdjson.NoData())

			code = 1
		}
	}()

	dir := ""

	if args := pflag.Args(); len(args) > 1 {
		emitResult(stdjson.StatusResultFailed, "too many arguments, pass one game dir", stdjson.NoData())

		return 1
	} else if len(args) == 1 {
		dir = args[0]
	}

	if opts.protocol < 1 {
		emitResult(stdjson.StatusResultFailed, "unsupported protocol version", stdjson.NoData())

		return 1
	}

	actions := 0

	for _, on := range []bool{opts.list, opts.delete, opts.stub, opts.unstub, opts.stubs, opts.restoreManifest, opts.postUpdate} {
		if on {
			actions++
		}
	}

	if actions > 1 {
		emitResult(stdjson.StatusResultFailed, "--list, --delete, --stub, --unstub, --stubs, --restore-manifest and --post-update are mutually exclusive", stdjson.NoData())

		return 1
	}

	sel := genshin.Selection{}

	if opts.selectionFile != "" || opts.stdin {
		var data []byte

		if inputErr == nil {
			data, inputErr = io.ReadAll(input)
			if opts.selectionFile != "" {
				_ = input.Close()
			}
		}

		if inputErr != nil {
			emitResult(stdjson.StatusResultFailed, "read selection: "+inputErr.Error(), stdjson.NoData())

			return 1
		}

		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &sel); err != nil {
				emitResult(stdjson.StatusResultFailed, "read selection: "+err.Error(), stdjson.NoData())

				return 1
			}
		}
	}

	// Mutating actions must never fall back to "every cleanup target": without
	// an explicit selection they act on nothing, and the UI always sends one.
	if (opts.delete || opts.stub || opts.unstub) && opts.selectionFile == "" && !opts.stdin {
		emitResult(stdjson.StatusResultFailed,
			"no selection given: pass --stdin or --selection-file to choose cleanup targets", stdjson.NoData())

		return 1
	}

	var (
		games  []genshin.Genshin
		failed error
	)

	if dir != "" {
		stdjson.Log(stdjson.StatusLogInfo, "scanning genshin dir: "+dir, stdjson.StageData(stdjson.StageScan))

		var err error

		games, err = genshin.DiscoverGenshins(dir)
		if err != nil {
			if len(games) == 0 {
				emitResult(stdjson.StatusResultFailed, err.Error(), stdjson.NoData())

				return 1
			}

			failed = err
			stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())
		}
	} else {
		stdjson.Log(stdjson.StatusLogInfo, "scanning registry for genshin installs", stdjson.StageData(stdjson.StageScan))

		for _, subkey := range []string{
			`Software\miHoYo\HYP\1_1\hk4e_cn`,
			`Software\Cognosphere\HYP\1_0\hk4e_global`,
			`Software\miHoYo\HYP\standalone\14_0\hk4e_cn\umfgRO5gh5\hk4e_cn`,
		} {
			k, err := registry.OpenKey(registry.CURRENT_USER, subkey, registry.QUERY_VALUE)
			if err != nil {
				continue
			}

			value, _, err := k.GetStringValue("GameInstallPath")
			_ = k.Close()

			if err != nil || value == "" {
				continue
			}

			if g, err := genshin.InspectGenshin(value); err == nil {
				games = append(games, g)
			} else {
				failed = errors.Join(failed, err)
				stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())
			}
		}

		stdjson.Log(stdjson.StatusLogInfo, fmt.Sprintf("scanned %d genshin installs", len(games)),
			stdjson.NewListData(games, failed))

		if len(games) == 0 {
			stdjson.Log(stdjson.StatusLogInfo, "scanning genshin logs in LocalLow", stdjson.StageData(stdjson.StageScan))

			home, _ := os.UserHomeDir()
			miHoYoDir := filepath.Join(home, "AppData", "LocalLow", "miHoYo")
			logSeen := map[string]struct{}{}
			logPathRe := regexp.MustCompile(`(?:[A-Za-z]:[\\/]|/)[^")]*?_Data[\\/]`)

			for _, entry := range []string{"原神", "Genshin Impact"} {
				entryDir, err := os.Stat(filepath.Join(miHoYoDir, entry))
				if err != nil || !entryDir.IsDir() {
					continue
				}

				data, err := os.ReadFile(filepath.Join(miHoYoDir, entry, "output_log.txt"))
				if err != nil {
					failed = errors.Join(failed, err)
					stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())

					continue
				}

				for _, match := range logPathRe.FindAll(data, -1) {
					root := filepath.Dir(strings.TrimRight(string(match), `\/`))
					if _, ok := logSeen[root]; ok {
						continue
					}

					logSeen[root] = struct{}{}

					if g, err := genshin.InspectGenshin(root); err == nil {
						games = append(games, g)
					} else {
						failed = errors.Join(failed, err)
						stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())
					}
				}
			}

			if len(games) == 0 {
				stdjson.Log(stdjson.StatusLogWarn, "no genshin found, scanning all drives", stdjson.StageData(stdjson.StageScan))

				for letter := 'A'; letter <= 'Z'; letter++ {
					root := string(letter) + `:\`
					if _, err := os.Stat(root); err != nil {
						continue
					}

					found, err := genshin.DiscoverGenshins(root)
					if err != nil {
						failed = errors.Join(failed, err)
						stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())
					}

					games = append(games, found...)
				}
			}
		}
	}

	seen := map[string]struct{}{}
	games = slices.DeleteFunc(games, func(g genshin.Genshin) bool {
		key := strings.ToLower(g.Root)
		if _, ok := seen[key]; ok {
			return true
		}

		seen[key] = struct{}{}

		return false
	})

	if opts.list {
		status := stdjson.StatusResultOK
		if failed != nil {
			status = stdjson.StatusResultPartial
		}

		emitResult(status, "listed detected genshin installs", stdjson.NewListData(games, failed))

		if failed != nil {
			return 2
		}

		return
	}

	if len(games) == 0 {
		emitResult(stdjson.StatusResultFailed, "genshin not found, pass the game dir (or its parent)", stdjson.NoData())

		return 1
	}

	if len(games) > 1 {
		emitResult(stdjson.StatusResultFailed, "multiple genshin installs found, pass one game dir",
			stdjson.NewListData(games, failed))

		return 1
	}

	rules, err := genshin.CollectRules(games[0], opts.editor)
	if err != nil && (opts.delete || rules == nil) {
		emitResult(stdjson.StatusResultFailed, "failed to scan cleanup targets: "+err.Error(), stdjson.NoData())

		return 1
	}

	rules = sel.Apply(rules)

	if err != nil {
		failed = errors.Join(failed, err)
		stdjson.Log(stdjson.StatusLogWarn, err.Error(), stdjson.NoData())
	}

	total := int64(0)
	rulesOut := make([]stdjson.Rule, 0, len(rules))
	count := 0

	for _, r := range rules {
		targets := make([]stdjson.Target, 0, len(r.Targets))

		for p, t := range r.Targets {
			target := stdjson.Target{Path: p}

			if info, err := t.Info(); err == nil {
				size := info.Size()

				target.SizeBytes = &size
				if (opts.stubs || opts.unstub) == (size != 0) {
					continue
				}

				total += size
			} else {
				if opts.stubs || opts.unstub {
					continue
				}

				failed = errors.Join(failed, &stdjson.PathError{Path: p, Reason: err.Error()})
			}

			targets = append(targets, target)
		}

		count += len(targets)
		slices.SortFunc(targets, func(a, b stdjson.Target) int {
			sa, sb := int64(0), int64(0)
			if a.SizeBytes != nil {
				sa = *a.SizeBytes
			}

			if b.SizeBytes != nil {
				sb = *b.SizeBytes
			}

			if sa != sb {
				return cmp.Compare(sb, sa)
			}

			return strings.Compare(a.Path, b.Path)
		})
		rulesOut = append(rulesOut, stdjson.Rule{Id: r.Id, Params: r.Params, Targets: targets})
	}

	// rulesOut keeps the CollectRules order: traveler cutscenes first, then
	// regions in story order, then audio, junk and caches. Files stay sorted
	// by size so the biggest items surface first inside each group.

	status := stdjson.StatusResultOK
	if failed != nil {
		status = stdjson.StatusResultPartial
	}

	if !opts.delete && !opts.stub && !opts.unstub && !opts.restoreManifest && !opts.postUpdate {
		stage, msg := stdjson.StageDryRun, "dry run: files that would be cleaned"
		if opts.stubs {
			stage, msg = stdjson.StageStubScan, "stub scan: locked stub files"
		}

		emitResult(status, msg,
			stdjson.NewDryRunData(games[0], stage, count, total, rulesOut, failed))

		if failed != nil {
			return 2
		}

		return
	}

	processes, err := process.Processes()
	if err != nil {
		emitResult(stdjson.StatusResultFailed, "failed to check running processes: "+err.Error(), stdjson.NoData())

		return 1
	}

	for _, proc := range processes {
		name, _ := proc.Name()

		name = strings.ReplaceAll(strings.ToLower(name), " ", "")
		if strings.Contains(name, "yuanshen") || strings.Contains(name, "genshinimpact") {
			emitResult(stdjson.StatusResultFailed, "genshin is running, close it before cleaning", stdjson.NoData())

			return 1
		}
	}

	if opts.postUpdate {
		res, perr := genshin.PostUpdate(games[0], opts.editor)
		if perr != nil {
			failed = errors.Join(failed, perr)
			status = stdjson.StatusResultPartial
		}

		doneItems := len(res.Restubbed) + len(res.Relocked)

		stdjson.Log(stdjson.StatusLogInfo, fmt.Sprintf(
			"post-update: re-stubbed %d, normalized %d, manifests %d, reclaimed %d bytes",
			len(res.Restubbed), len(res.Relocked), len(res.Manifests), res.FreedBytes), stdjson.NoData())

		emitResult(status, fmt.Sprintf("post-update finished: %d re-stubbed, %d normalized", len(res.Restubbed), len(res.Relocked)),
			stdjson.NewDeleteData(games[0], stdjson.StagePostUpdate, doneItems, res.FreedBytes, doneItems, res.FreedBytes, failed))

		if failed != nil {
			return 2
		}

		return
	}

	if opts.restoreManifest {
		restored, rerr := genshin.RestoreManifests(games[0])
		if rerr != nil && len(restored) == 0 {
			emitResult(stdjson.StatusResultFailed, "restore manifests: "+rerr.Error(), stdjson.NoData())

			return 1
		}

		failed = errors.Join(failed, rerr)
		if failed != nil {
			status = stdjson.StatusResultPartial
		}

		emitResult(status, "manifests restored",
			stdjson.NewDeleteData(games[0], stdjson.StageRestore, len(restored), 0, len(restored), 0, failed))

		if failed != nil {
			return 2
		}

		return
	}

	freed := int64(0)
	done := 0
	stubbedInstead := 0

	// Removing a manifest-tracked media asset is strictly worse than keeping a
	// stub: every launcher treats a missing file as broken, while a 0-byte file
	// is something the in-game patcher accepts once res_versions_persist says
	// the empty-file triple is the expected value.
	tracked := genshin.ManifestTracked(games[0])

	var handled, stubbed []string

	for _, r := range rulesOut {
		for _, t := range r.Targets {
			if t.SizeBytes == nil {
				continue
			}

			var err error

			_, isTracked := tracked[strings.ToLower(filepath.Clean(t.Path))]

			switch {
			case opts.stub:
				if err = genshin.StubPlain(t.Path); err == nil {
					freed += *t.SizeBytes
				}
			case opts.unstub:
				err = genshin.Unstub(t.Path)
			default:
				if isTracked {
					if err = genshin.StubPlain(t.Path); err == nil {
						freed += *t.SizeBytes
						stubbedInstead++
					}
				} else if err = os.RemoveAll(t.Path); err == nil {
					freed += *t.SizeBytes
				}
			}

			if err != nil {
				failed = errors.Join(failed, &stdjson.PathError{Path: t.Path, Reason: err.Error()})
			} else {
				done++

				handled = append(handled, t.Path)
				if opts.stub || opts.unstub || isTracked {
					stubbed = append(stubbed, t.Path)
				}
			}
		}
	}

	if !opts.noManifest && len(handled) > 0 {
		if opts.unstub {
			changed, merr := genshin.UnstubManifests(games[0], handled)
			if merr != nil {
				failed = errors.Join(failed, merr)
			}

			stdjson.Log(stdjson.StatusLogInfo, fmt.Sprintf("manifests updated: %d", len(changed)), stdjson.NoData())
		} else if len(stubbed) > 0 {
			sync, serr := genshin.SyncManifests(games[0], stubbed)
			if serr != nil {
				failed = errors.Join(failed, serr)
			}

			freed += sync.RemovedBytes

			stdjson.Log(stdjson.StatusLogInfo, fmt.Sprintf("persist manifests synchronized: %s (backup: %s)",
				sync.DescribeSync(), sync.Backup), stdjson.NoData())
		}
	}

	if len(stubbed) > 0 {
		if opts.unstub {
			if serr := genshin.RemoveStubPaths(games[0], stubbed); serr != nil {
				failed = errors.Join(failed, serr)
			}
		} else if serr := genshin.SaveStubPaths(games[0], stubbed); serr != nil {
			failed = errors.Join(failed, serr)
		}
	}

	if failed != nil {
		status = stdjson.StatusResultPartial
	}

	stage, msg := stdjson.StageDelete, "deletion finished"
	if opts.stub {
		stage, msg = stdjson.StageStub, "stubbing finished"
	} else if opts.unstub {
		stage, msg = stdjson.StageUnstub, "unlocking finished"
	}

	if stubbedInstead > 0 {
		msg = fmt.Sprintf("%s (%d manifest-tracked media file(s) stubbed instead of deleted)", msg, stubbedInstead)
		stdjson.Log(stdjson.StatusLogInfo, fmt.Sprintf(
			"%d manifest-tracked media file(s) kept as locked stubs instead of being deleted", stubbedInstead), stdjson.NoData())
	}

	emitResult(status, msg,
		stdjson.NewDeleteData(games[0], stage, count, total, done, freed, failed))

	if failed != nil {
		return 2
	}

	return 0
}

func emitResult(status stdjson.Status, msg string, data any) {
	if err := stdjson.WriteResult(status, msg, data); err != nil {
		stdjson.Log(stdjson.StatusLogError, "write result: "+err.Error(), stdjson.NoData())
		os.Exit(1)
	}
}
