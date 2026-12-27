//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Sn0wo2/caelum"
	"github.com/Sn0wo2/genshin-cleaner/internal/cleaner"
	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/google/go-github/v94/github"
	"github.com/hashicorp/go-version"
	"github.com/spf13/cobra"
)

func main() {
	cmd := &cobra.Command{
		Use:           "genshin-cleaner-backend",
		Short:         "Clean removable Genshin Impact resource files",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	var (
		root, output string
		jsonMode     bool
	)

	type options struct {
		raw, selectionFile, linkDir string
		keep, drop                  []string
	}

	flags := cmd.PersistentFlags()
	logFormat := flags.String("log-format", "text", "console log format: text or json")
	logLevel := flags.String("log-level", "info", "minimum log level: trace, debug, info, warn, error")
	flags.StringVar(&root, "root", "", "path to the game directory or its parent")
	flags.BoolVar(&jsonMode, "json", false, "write the result as JSON")
	flags.StringVar(&output, "output", "", "write the JSON result to a file instead of stdout")

	const (
		actionUpdate cleaner.Action = "check-update"
		actionList   cleaner.Action = "list"
	)

	var emittedExitCode int

	runCommand := func(cmd *cobra.Command, action cleaner.Action, stage, msg string, opts options) error {
		type totals struct {
			TotalItems int   `json:"totalItems"`
			TotalBytes int64 `json:"totalBytes"`
		}

		type mutationData struct {
			DoneItems  int   `json:"doneItems"`
			FreedBytes int64 `json:"freedBytes"`
		}

		type failure struct {
			Path   string `json:"path,omitempty"`
			Reason string `json:"reason"`
		}

		type update struct {
			Notes string `json:"notes"`
			URL   string `json:"url"`
		}

		type resultData struct {
			LatestVersion string      `json:"latestVersion,omitempty"`
			Update        *update     `json:"update,omitempty"`
			V             int         `json:"v"`
			Version       string      `json:"version,omitempty"`
			Stage         string      `json:"stage,omitempty"`
			Genshins      []game.Game `json:"genshins,omitempty"`
			Genshin       *game.Game  `json:"genshin,omitempty"`
			*totals
			Manifests *cleaner.ManifestReport `json:"manifests,omitempty"`
			Rules     []cleaner.Rule          `json:"rules,omitempty"`
			*mutationData
			Failed []failure `json:"failed,omitempty"`
			failed error
		}

		type result struct {
			Status int         `json:"status"`
			Msg    string      `json:"msg"`
			Data   *resultData `json:"data"`
		}

		renderResult := func(res result) string {
			data := res.Data
			if data == nil {
				return res.Msg
			}

			var b strings.Builder
			b.WriteString(res.Msg)

			formatBytes := func(n int64) string {
				if n < 1024 {
					return fmt.Sprintf("%d B", n)
				}

				size := float64(n) / 1024
				unit := "KiB"

				for _, next := range []string{"MiB", "GiB", "TiB", "PiB"} {
					if size < 1024 {
						break
					}

					size /= 1024
					unit = next
				}

				return fmt.Sprintf("%.1f %s", size, unit)
			}

			switch {
			case data.totals == nil:
				for _, g := range data.Genshins {
					_, _ = fmt.Fprintf(&b, "\n  - %s [%s %s]", g.Root, g.Biz, g.Ver)
				}
			case data.mutationData == nil:
				b.WriteString("\n  game: " + data.Genshin.Root)
				_, _ = fmt.Fprintf(&b, "\n  targets: %d item(s), %s", data.TotalItems, formatBytes(data.TotalBytes))

				var shown int

			samples:
				for _, r := range data.Rules {
					for _, t := range r.Targets {
						if shown >= 5 {
							break samples
						}

						if shown == 0 {
							b.WriteString("\n  sample:")
						}

						size := "(recorded)"
						if t.SizeBytes != nil {
							size = formatBytes(*t.SizeBytes)
						}

						if r.ID == "" {
							_, _ = fmt.Fprintf(&b, "\n    - %s  %s", size, t.Path)
						} else {
							_, _ = fmt.Fprintf(&b, "\n    - [%s] %s  %s", r.ID, size, t.Path)
						}

						shown++
					}
				}

				if data.TotalItems > shown {
					_, _ = fmt.Fprintf(&b, "\n    ... +%d more", data.TotalItems-shown)
				}
			default:
				b.WriteString("\n  game: " + data.Genshin.Root)
				_, _ = fmt.Fprintf(&b, "\n  done: %d/%d item(s), %s freed of %s",
					data.DoneItems, data.TotalItems, formatBytes(data.FreedBytes), formatBytes(data.TotalBytes))
			}

			if m := data.Manifests; m != nil {
				_, _ = fmt.Fprintf(&b, "\n  inventories: %d/%d parsed, %d updated, %d entries verified, %d/%d stubs matched", m.Parsed, m.Found, m.Changed, m.Verified, m.Matched, m.Stubs)
				for _, revision := range m.Revisions {
					b.WriteString("\n  " + revision)
				}

				for _, issue := range m.Problems {
					b.WriteString("\n  warning: " + issue)
				}
			}

			if data.failed != nil {
				lines := strings.Split(data.failed.Error(), "\n")
				if len(lines) > 3 {
					_, _ = fmt.Fprintf(&b, "\n  failed: %s (+%d more)", strings.Join(lines[:3], "; "), len(lines)-3)
				} else {
					b.WriteString("\n  failed: " + strings.Join(lines, "; "))
				}
			}

			return b.String()
		}

		const (
			statusOK      = 200
			statusFailed  = 201
			statusPartial = 202

			wireVersion = 1
		)

		started := time.Now()
		source := caelum.String("source", "backend")
		operation := caelum.String("action", string(action))

		var logger *caelum.Logger

		emit := func(res result) error {
			level := caelum.LevelInfo

			switch res.Status {
			case statusPartial:
				level = caelum.LevelWarn
			case statusFailed:
				level = caelum.LevelError
			}

			fields := []caelum.Field{
				source, operation, caelum.String("stage", stage), caelum.Int("status", res.Status),
				caelum.Int64("duration_ms", time.Since(started).Milliseconds()),
			}
			if data := res.Data; data != nil {
				if action == actionList {
					fields = append(fields, caelum.Int("installs", len(data.Genshins)))
				}

				if action == actionUpdate {
					fields = append(fields, caelum.Bool("update_available", data.Update != nil))
				}

				if data.totals != nil {
					fields = append(fields, caelum.Int("total_items", data.TotalItems), caelum.Int64("total_bytes", data.TotalBytes))
				}

				if data.mutationData != nil {
					fields = append(fields, caelum.Int("done_items", data.DoneItems), caelum.Int64("freed_bytes", data.FreedBytes))
				}
			}

			if logger != nil {
				_ = logger.Log(level, "operation_result", fields...)
			}

			if jsonMode && res.Data != nil && res.Data.failed != nil {
				var failures []failure

				var walk func(error)

				walk = func(err error) {
					if err == nil {
						return
					}

					if joined, ok := err.(interface{ Unwrap() []error }); ok {
						for _, inner := range joined.Unwrap() {
							walk(inner)
						}

						return
					}

					f := failure{Reason: err.Error()}

					if pe, ok := errors.AsType[*cleaner.PathError](err); ok {
						f.Path = pe.Path
					} else if pe, ok := errors.AsType[*fs.PathError](err); ok {
						f.Path = pe.Path
					}

					failures = append(failures, f)
				}
				walk(res.Data.failed)
				res.Data.Failed = failures
			}

			if !jsonMode {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), renderResult(res))

				return err
			}

			if output == "" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
			}

			file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}

			return errors.Join(json.NewEncoder(file).Encode(res), file.Close())
		}

		setupError := func(err error) error {
			if emitErr := emit(result{Status: statusFailed, Msg: err.Error()}); emitErr != nil {
				return errors.Join(err, emitErr)
			}

			emittedExitCode = 1

			return err
		}

		level, err := caelum.ParseLevel(*logLevel)
		if err != nil {
			return setupError(err)
		}

		cfg := caelum.DefaultConfig()

		cfg.Filter = level.String()
		if level != caelum.LevelTrace {
			cfg.Stacktrace = []caelum.Level{}
		}

		cfg.Writer = cmd.ErrOrStderr()

		switch *logFormat {
		case "text":
			cfg.Writers = []caelum.Writer{{Target: caelum.WriterTargetBuffered, Format: caelum.FormatCompact}}
		case "json":
			cfg.Writers = []caelum.Writer{{Target: caelum.WriterTargetBuffered, Format: caelum.FormatJSON}}
		default:
			return setupError(errors.New("--log-format must be text or json"))
		}

		logPath := func() string {
			local, err := os.UserCacheDir()
			if err != nil {
				return ""
			}

			dir := filepath.Join(local, "genshin-cleaner", "logs")
			if os.MkdirAll(dir, 0o700) != nil {
				return ""
			}

			const logLayout = "backend-2006-01-02.jsonl"

			path := filepath.Join(dir, started.Format(logLayout))
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				entries, _ := os.ReadDir(dir)
				cutoff := started.AddDate(0, 0, -6).Format(logLayout)

				for _, entry := range entries {
					name := entry.Name()
					if _, err := time.Parse(logLayout, name); err == nil && name < cutoff && !entry.IsDir() {
						_ = os.Remove(filepath.Join(dir, name))
					}
				}
			}

			return path
		}()
		if logPath != "" {
			cfg.Writers = append(cfg.Writers, caelum.Writer{
				Target: caelum.WriterTargetFile, Format: caelum.FormatJSON,
				File: &caelum.FileConfig{Path: logPath, Rotation: caelum.RotationNone},
			})
		}

		logger, err = caelum.New(cfg)
		if err != nil && logPath != "" {
			cfg.Writers = cfg.Writers[:1]
			logger, err = caelum.New(cfg)
		}

		if err != nil {
			return setupError(err)
		}

		defer func() { _ = logger.Close() }()

		_ = logger.Debug("operation_start", source, operation, caelum.String("version", buildVersion),
			caelum.Bool("json", jsonMode), caelum.Bool("output_file", output != ""), caelum.Bool("mutating", action.Mutates()))
		if output != "" && !jsonMode {
			return setupError(errors.New("--output requires --json"))
		}

		var selection *cleaner.Selection

		if opts.raw != "" || opts.selectionFile != "" {
			var data []byte
			if opts.selectionFile == "" {
				data = []byte(opts.raw)
			} else {
				data, err = os.ReadFile(opts.selectionFile)
				if err != nil {
					return setupError(fmt.Errorf("read selection file: %w", err))
				}
			}

			data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
			if len(data) == 0 || data[0] != '{' || data[len(data)-1] != '}' {
				return setupError(errors.New("selection must be a JSON object"))
			}

			if !utf8.Valid(data) {
				return setupError(errors.New("selection must be valid UTF-8"))
			}

			selection = &cleaner.Selection{}
			if err := json.Unmarshal(data, selection); err != nil {
				return setupError(fmt.Errorf("invalid selection: %w", err))
			}
		} else if keep, drop := opts.keep, opts.drop; keep != nil || drop != nil {
			selection = &cleaner.Selection{}

			for _, value := range keep {
				if strings.TrimSpace(value) == "" {
					return setupError(errors.New("--keep requires non-empty rule ids or paths"))
				}
			}

			for _, value := range drop {
				if strings.TrimSpace(value) == "" {
					return setupError(errors.New("--drop requires non-empty rule ids or paths"))
				}
			}

			if keep != nil {
				selection.Keep = &keep
			}

			if drop != nil {
				selection.Drop = &drop
			}
		}

		res := func() (res result) {
			defer func() {
				if r := recover(); r != nil {
					res = result{Status: statusFailed, Msg: fmt.Sprintf("backend panic: %v\n%s", r, debug.Stack())}
				}
			}()

			if err := action.Validate(selection, opts.linkDir); err != nil {
				return result{Status: statusFailed, Msg: err.Error()}
			}

			data := resultData{V: wireVersion, Version: buildVersion, Stage: "list"}
			if action == actionUpdate {
				current, err := version.NewSemver(buildVersion)
				if err != nil {
					return result{Status: statusFailed, Msg: err.Error()}
				}

				client, err := github.NewClient(github.WithTimeout(10 * time.Second))
				if err != nil {
					return result{Status: statusFailed, Msg: err.Error()}
				}

				release, resp, err := client.Repositories.GetLatestRelease(cmd.Context(), "Sn0wo2", "genshin-cleaner")
				if err != nil {
					if resp == nil || (resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests) {
						return result{Status: statusFailed, Msg: err.Error()}
					}

					const releases = "https://github.com/Sn0wo2/genshin-cleaner/releases/"

					req, err := http.NewRequestWithContext(cmd.Context(), http.MethodHead, releases+"latest", nil)
					if err != nil {
						return result{Status: statusFailed, Msg: err.Error()}
					}

					web := http.Client{
						Timeout:       10 * time.Second,
						CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
					}

					redirect, err := web.Do(req)
					if err != nil {
						return result{Status: statusFailed, Msg: err.Error()}
					}

					_ = redirect.Body.Close()

					location, err := redirect.Location()
					if err != nil || redirect.StatusCode < 300 || redirect.StatusCode >= 400 || !strings.HasPrefix(location.String(), releases+"tag/") {
						return result{Status: statusFailed, Msg: "unexpected latest release response: " + redirect.Status}
					}

					tag := strings.TrimPrefix(location.String(), releases+"tag/")
					release = &github.RepositoryRelease{TagName: tag, HTMLURL: location.String()}
				}

				latest, err := version.NewSemver(release.GetTagName())
				if err != nil {
					return result{Status: statusFailed, Msg: err.Error()}
				}

				data.Stage = stage

				data.LatestVersion = release.GetTagName()
				if latest.GreaterThan(current) {
					data.Update = &update{Notes: release.GetBody(), URL: release.GetHTMLURL()}
					msg = "update available: " + release.GetTagName() + "\n" + data.Update.URL
				}

				return result{statusOK, msg, &data}
			}

			scanStart := time.Now()
			_ = logger.Trace("discovery_start", source, operation, caelum.Bool("explicit_root", root != ""))
			games, failedScan := game.Discover(root, func(err error) { _ = logger.Warn(err.Error(), source, operation) })
			_ = logger.Debug("discovery_result", source, operation, caelum.Int("installs", len(games)),
				caelum.Bool("failed", failedScan != nil), caelum.Int64("duration_ms", time.Since(scanStart).Milliseconds()))

			status := statusOK
			if failedScan != nil {
				status = statusPartial
				data.failed = failedScan
			}

			data.Genshins = games
			if action == actionList {
				if len(games) == 0 && failedScan != nil {
					return result{statusFailed, msg + ": " + failedScan.Error(), &data}
				}

				return result{status, msg, &data}
			}

			if len(games) == 0 {
				if failedScan != nil {
					return result{Status: statusFailed, Msg: "genshin not found: " + failedScan.Error()}
				}

				return result{Status: statusFailed, Msg: "genshin not found, pass the game dir (or its parent)"}
			}

			if len(games) > 1 {
				return result{statusFailed, "multiple genshin installs found, pass one game dir", &data}
			}

			data.Genshins = nil
			data.Genshin = &games[0]

			var last time.Time

			report, err := cleaner.Run(*data.Genshin, action, selection, opts.linkDir, func(force bool, filesDone, filesTotal int, doneBytes, totalBytes int64) {
				if !force {
					now := time.Now()
					if now.Sub(last) < 100*time.Millisecond {
						return
					}

					last = now
				}

				if !jsonMode || level == caelum.LevelTrace {
					log := logger.Info
					if jsonMode {
						log = logger.Trace
					}

					_ = log("progress", source, operation, caelum.Int("done_items", filesDone),
						caelum.Int("total_items", filesTotal), caelum.Int64("done_bytes", doneBytes), caelum.Int64("total_bytes", totalBytes))
				}

				if jsonMode {
					if data, err := json.Marshal(struct {
						BytesDone  int64  `json:"bytesDone"`
						BytesTotal int64  `json:"bytesTotal"`
						FilesDone  int    `json:"filesDone"`
						FilesTotal int    `json:"filesTotal"`
						Msg        string `json:"msg"`
					}{doneBytes, totalBytes, filesDone, filesTotal, "progress"}); err == nil {
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "@progress %s\n", data)
					}
				}
			})
			if err != nil {
				return result{Status: statusFailed, Msg: err.Error()}
			}

			if failed := errors.Join(failedScan, report.Failed); failed != nil {
				status = statusPartial
				data.failed = failed
			}

			data.Manifests = report.Manifests
			data.totals = &totals{report.TotalItems, report.TotalBytes}

			data.Stage = stage
			if action.Mutates() {
				data.mutationData = &mutationData{report.DoneItems, report.FreedBytes}
			} else {
				data.Rules = report.Rules
			}

			if action == cleaner.Unlink {
				_ = logger.Info(fmt.Sprintf("unlink: moved back %d independent copies", report.DoneItems), source)
			}

			if action == cleaner.Link || action == cleaner.LinkFolder {
				_ = logger.Info(fmt.Sprintf("link: moved %d, already linked %d, moved %d bytes", report.DoneItems-report.AlreadyLinked, report.AlreadyLinked, report.FreedBytes), source)
			}

			if report.StubbedInstead > 0 {
				_ = logger.Info(fmt.Sprintf("%d manifest-tracked media file(s) kept as stubs instead of being deleted", report.StubbedInstead), source)
				msg = fmt.Sprintf("%s (%d manifest-tracked media file(s) stubbed instead of deleted)", msg, report.StubbedInstead)
			}

			return result{status, msg, &data}
		}()
		if err := emit(res); err != nil {
			return err
		}

		switch res.Status {
		case statusOK:
			return nil
		case statusPartial:
			emittedExitCode = 2
		default:
			emittedExitCode = 1
		}

		return errors.New(res.Msg)
	}

	for _, spec := range []struct {
		action cleaner.Action
		short  string
		stage  string
		msg    string
	}{
		{actionUpdate, "Check for a newer release", "check-update", "already up to date"},
		{actionList, "List detected Genshin installations", "list", "listed detected genshin installs"},
		{cleaner.Dry, "Preview files that would be cleaned", "dry-run", "dry run: files that would be cleaned"},
		{cleaner.Verify, "Check local resource inventories without writing", "verify", "inventory verification finished"},
		{cleaner.Stubs, "List locked sparse and legacy stubs", "stub-scan", "stub scan: locked sparse and legacy stubs"},
		{cleaner.Duplicates, "List duplicate resource files", "duplicates", "duplicates finished"},
		{cleaner.Dedupe, "Replace identical copies with hard links", "dedupe", "dedupe finished"},
		{cleaner.Hardlinks, "List shared resource files", "hardlinks", "hardlinks finished"},
		{cleaner.Detach, "Restore independent copies of hard-linked resources", "detach", "detach finished"},
		{cleaner.Folders, "List whole StreamingAssets folders", "folders", "folders finished"},
		{cleaner.LinkFolder, "Move whole folders to a library and link them back", "link-folder", "link-folder finished"},
		{cleaner.Compressible, "List game data files eligible for NTFS LZX", "compressible", "compressible finished"},
		{cleaner.Compressed, "List WOF compressed game data files", "compressed", "compressed finished"},
		{cleaner.Compress, "Apply NTFS LZX compression", "compress", "compress finished"},
		{cleaner.Decompress, "Remove WOF compression", "decompress", "decompress finished"},
		{cleaner.Linked, "List files linked to the resource library", "link-scan", "link scan: files symbolic-linked to the resource library"},
		{cleaner.Delete, "Delete selected cleanup targets", "delete", "deletion finished"},
		{cleaner.Stub, "Replace selected contents with read-only sparse stubs", "stub", "stubbing finished"},
		{cleaner.Unstub, "Unlock selected stubs", "unstub", "unlocking finished"},
		{cleaner.Link, "Move selected files into a resource library and link them back", "link", "linking finished"},
		{cleaner.Unlink, "Restore selected linked files as independent copies", "unlink", "unlinking finished"},
	} {
		var opts options

		action := spec.action
		sub := &cobra.Command{
			Use:   string(action),
			Short: spec.short,
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runCommand(cmd, action, spec.stage, spec.msg, opts)
			},
		}

		if action == cleaner.Dry || action.Mutates() {
			const selectionSchema = `JSON selection object: {"keep":["rule-id|path"],"drop":["rule-id|path"]}`

			sub.Flags().StringArrayVar(&opts.keep, "keep", nil, "rule id or target path to keep (repeatable)")
			sub.Flags().StringArrayVar(&opts.drop, "drop", nil, "rule id or target path to drop (repeatable)")
			sub.Flags().StringVar(&opts.raw, "selection", "", selectionSchema)
			sub.Flags().StringVar(&opts.selectionFile, "selection-file", "", "UTF-8 file with "+selectionSchema)
			sub.MarkFlagsMutuallyExclusive("selection", "selection-file")

			for _, name := range []string{"keep", "drop"} {
				sub.MarkFlagsMutuallyExclusive(name, "selection")
				sub.MarkFlagsMutuallyExclusive(name, "selection-file")
			}
		}

		if action == cleaner.Link || action == cleaner.LinkFolder {
			sub.Flags().StringVar(&opts.linkDir, "link-dir", "", "resource library directory")
		}

		cmd.AddCommand(sub)
	}

	if err := cmd.Execute(); err != nil {
		if emittedExitCode == 0 {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), err)
			emittedExitCode = 1
		}

		os.Exit(emittedExitCode)
	}
}

var buildVersion = "0.0.0"
