//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Sn0wo2/caelum"
	"github.com/Sn0wo2/genshin-cleaner/internal/cleaner"
	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/google/go-github/v93/github"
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

	cmd.PersistentFlags().String("root", "", "path to the game directory or its parent")
	cmd.PersistentFlags().Bool("json", false, "write the result as JSON")
	cmd.PersistentFlags().String("output", "", "write the JSON result to a file instead of stdout")

	const (
		actionUpdate cleaner.Action = "check-update"
		actionList   cleaner.Action = "list"
	)

	var emittedExitCode int

	runCommand := func(cmd *cobra.Command, action cleaner.Action, stage, msg string) error {
		jsonMode, _ := cmd.Flags().GetBool("json")
		output, _ := cmd.Flags().GetString("output")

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
			Rules []cleaner.Rule `json:"rules,omitempty"`
			*mutationData
			Failed *[]failure `json:"failed,omitempty"`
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

				var total, shown int

				for _, r := range data.Rules {
					total += len(r.Targets)
					for _, t := range r.Targets {
						if shown >= 5 {
							break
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

				if total > shown {
					_, _ = fmt.Fprintf(&b, "\n    ... +%d more", total-shown)
				}
			default:
				b.WriteString("\n  game: " + data.Genshin.Root)
				_, _ = fmt.Fprintf(&b, "\n  done: %d/%d item(s), %s freed of %s",
					data.DoneItems, data.TotalItems, formatBytes(data.FreedBytes), formatBytes(data.TotalBytes))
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

		emit := func(res result) error {
			if !jsonMode {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), renderResult(res))

				return err
			}

			if res.Data != nil && res.Data.failed != nil {
				failures := []failure{}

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

					var pe *cleaner.PathError
					if errors.As(err, &pe) {
						f.Path = pe.Path
					} else {
						var fpe *fs.PathError
						if errors.As(err, &fpe) {
							f.Path = fpe.Path
						}
					}

					failures = append(failures, f)
				}
				walk(res.Data.failed)
				res.Data.Failed = &failures
			}

			data, err := json.Marshal(res)
			if err != nil {
				return err
			}

			data = append(data, '\n')
			if output != "" {
				return os.WriteFile(output, data, 0o600)
			}

			_, err = cmd.OutOrStdout().Write(data)

			return err
		}

		const (
			statusOK      = 200
			statusFailed  = 201
			statusPartial = 202

			wireVersion = 1
		)

		setupError := func(err error) error {
			if emitErr := emit(result{Status: statusFailed, Msg: err.Error()}); emitErr != nil {
				return errors.Join(err, emitErr)
			}

			emittedExitCode = 1

			return err
		}

		cfg := caelum.DefaultConfig()
		cfg.Writer = cmd.ErrOrStderr()
		cfg.Writers = []caelum.Writer{{Target: caelum.WriterTargetBuffered, Format: caelum.FormatJSON}}

		logger, err := caelum.Init(cfg)
		if err != nil {
			return setupError(err)
		}

		defer func() {
			_ = logger.Flush()
			_ = logger.Close()
		}()

		if output != "" && !jsonMode {
			return setupError(errors.New("--output requires --json"))
		}

		root, _ := cmd.Flags().GetString("root")

		var linkDir string
		if action == cleaner.Link || action == cleaner.LinkFolder {
			linkDir, _ = cmd.Flags().GetString("link-dir")
		}

		var selection *cleaner.Selection

		if action == cleaner.Dry || action.Mutates() {
			raw, _ := cmd.Flags().GetString("selection")

			path, _ := cmd.Flags().GetString("selection-file")
			if raw != "" || path != "" {
				data := []byte(raw)
				if path != "" {
					data, err = os.ReadFile(path)
					if err != nil {
						return setupError(fmt.Errorf("read selection file: %w", err))
					}
				}

				data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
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
			} else if cmd.Flags().Changed("keep") || cmd.Flags().Changed("drop") {
				selection = &cleaner.Selection{}

				for _, name := range []string{"keep", "drop"} {
					flag := cmd.Flags().Lookup(name)
					if !flag.Changed {
						continue
					}

					value, ok := flag.Value.(interface{ GetSlice() []string })
					if !ok {
						continue
					}

					values := value.GetSlice()
					for _, value := range values {
						if strings.TrimSpace(value) == "" {
							return setupError(fmt.Errorf("--%s requires non-empty rule ids or paths", name))
						}
					}

					if name == "keep" {
						selection.Keep = &values
					} else {
						selection.Drop = &values
					}
				}
			}
		}

		run := func(cmd *cobra.Command, action cleaner.Action, root, linkDir string, selection *cleaner.Selection, stage, msg string) (res result) {
			defer func() {
				if r := recover(); r != nil {
					res = result{Status: statusFailed, Msg: fmt.Sprintf("backend panic: %v\n%s", r, debug.Stack())}
				}
			}()

			if action.Mutates() && (selection == nil || (selection.Keep == nil && selection.Drop == nil)) {
				return result{Status: statusFailed, Msg: "no selection given for mutating action"}
			}

			if (action == cleaner.Link || action == cleaner.LinkFolder) && linkDir == "" {
				return result{Status: statusFailed, Msg: "no link library given"}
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

				release, _, err := client.Repositories.GetLatestRelease(cmd.Context(), "Sn0wo2", "genshin-cleaner")
				if err != nil {
					return result{Status: statusFailed, Msg: err.Error()}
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

			games, failedScan := game.Discover(root, func(err error) { _ = caelum.Warn(err.Error()) })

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

			stderr := cmd.ErrOrStderr()

			report, err := cleaner.Run(*data.Genshin, action, selection, linkDir, func(force bool, filesDone, filesTotal int, doneBytes, totalBytes int64) {
				if !force {
					now := time.Now()
					if now.Sub(last) < 100*time.Millisecond {
						return
					}

					last = now
				}

				_, _ = fmt.Fprintf(stderr, "@progress {\"bytesDone\":%d,\"bytesTotal\":%d,\"filesDone\":%d,\"filesTotal\":%d,\"msg\":\"progress\"}\n",
					doneBytes, totalBytes, filesDone, filesTotal)
			})
			if err != nil {
				return result{Status: statusFailed, Msg: err.Error()}
			}

			if failed := errors.Join(failedScan, report.Failed); failed != nil {
				status = statusPartial
				data.failed = failed
			}

			data.totals = &totals{report.TotalItems, report.TotalBytes}

			data.Stage = stage
			if action.Mutates() {
				data.mutationData = &mutationData{report.DoneItems, report.FreedBytes}
			} else {
				data.Rules = report.Rules
			}

			if report.StubbedInstead > 0 {
				msg = fmt.Sprintf("%s (%d manifest-tracked media file(s) stubbed instead of deleted)", msg, report.StubbedInstead)
			}

			return result{status, msg, &data}
		}

		res := run(cmd, action, root, linkDir, selection, stage, msg)
		if err := emit(res); err != nil {
			return err
		}

		if res.Status == statusOK {
			return nil
		}

		emittedExitCode = 1
		if res.Status == statusPartial {
			emittedExitCode = 2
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
		{cleaner.Stubs, "List zero-byte cleanup targets", "stub-scan", "stub scan: 0-byte cleanup targets"},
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
		{cleaner.Stub, "Truncate selected files to zero bytes", "stub", "stubbing finished"},
		{cleaner.Unstub, "Unlock selected zero-byte files", "unstub", "unlocking finished"},
		{cleaner.Link, "Move selected files into a resource library and link them back", "link", "linking finished"},
		{cleaner.Unlink, "Restore selected linked files as independent copies", "unlink", "unlinking finished"},
	} {
		action := spec.action
		sub := &cobra.Command{
			Use:   string(action),
			Short: spec.short,
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runCommand(cmd, action, spec.stage, spec.msg)
			},
		}

		if action == cleaner.Dry || action.Mutates() {
			const selectionSchema = `JSON selection object: {"keep":["rule-id|path"],"drop":["rule-id|path"]}`

			sub.Flags().StringArray("keep", nil, "rule id or target path to keep (repeatable)")
			sub.Flags().StringArray("drop", nil, "rule id or target path to drop (repeatable)")
			sub.Flags().String("selection", "", selectionSchema)
			sub.Flags().String("selection-file", "", "UTF-8 file with "+selectionSchema)
			sub.MarkFlagsMutuallyExclusive("selection", "selection-file")
			sub.MarkFlagsMutuallyExclusive("keep", "selection")
			sub.MarkFlagsMutuallyExclusive("keep", "selection-file")
			sub.MarkFlagsMutuallyExclusive("drop", "selection")
			sub.MarkFlagsMutuallyExclusive("drop", "selection-file")
		}

		if action == cleaner.Link || action == cleaner.LinkFolder {
			sub.Flags().String("link-dir", "", "resource library directory")
		}

		cmd.AddCommand(sub)
	}

	if err := cmd.Execute(); err != nil {
		if emittedExitCode != 0 {
			os.Exit(emittedExitCode)
		}

		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var buildVersion = "0.0.0"
