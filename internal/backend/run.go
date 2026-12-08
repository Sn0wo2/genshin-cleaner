package backend

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Sn0wo2/genshin-cleaner/internal/cleaner"
	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/spf13/cobra"
)

const (
	actionList   = "list"
	actionDry    = "dry"
	actionStubs  = "stubs"
	actionLinked = "linked"
	actionDelete = "delete"
	actionStub   = "stub"
	actionUnstub = "unstub"
	actionLink   = "link"
	actionUnlink = "unlink"
)

var actions = map[string]bool{
	actionList:   true,
	actionDry:    true,
	actionStubs:  true,
	actionLinked: true,
	actionDelete: true,
	actionStub:   true,
	actionUnstub: true,
	actionLink:   true,
	actionUnlink: true,
}

var mutatingActions = map[string]bool{
	actionDelete: true,
	actionStub:   true,
	actionUnstub: true,
	actionLink:   true,
	actionUnlink: true,
}

func supportsSelection(action string) bool {
	return action == actionDry || mutatingActions[action]
}

var actionShorts = map[string]string{
	actionList:   "List detected Genshin installations",
	actionDry:    "Preview files that would be cleaned",
	actionStubs:  "List zero-byte cleanup targets",
	actionLinked: "List files linked to the resource library",
	actionDelete: "Delete selected cleanup targets",
	actionStub:   "Truncate selected files to zero bytes",
	actionUnstub: "Unlock selected zero-byte files",
	actionLink:   "Move selected files into a resource library and link them back",
	actionUnlink: "Restore selected linked files as independent copies",
}

const selectionSchema = `JSON selection object: {"keep":["rule-id|path"],"drop":["rule-id|path"]}`

type request struct {
	action    string
	root      string
	selection *game.Selection
	linkDir   string
}

type commandError struct {
	code int
	msg  string
}

func (e *commandError) Error() string { return e.msg }

func Execute() int {
	err := NewCommand().Execute()
	if err == nil {
		return 0
	}

	var cmdErr *commandError
	if errors.As(err, &cmdErr) {
		return cmdErr.code
	}

	fmt.Fprintln(os.Stderr, err)

	return 1
}

func NewCommand() *cobra.Command {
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

	for _, action := range []string{
		actionList, actionDry, actionStubs, actionLinked,
		actionDelete, actionStub, actionUnstub, actionLink, actionUnlink,
	} {
		sub := &cobra.Command{
			Use:   action,
			Short: actionShorts[action],
			Args:  cobra.NoArgs,
			RunE:  commandFor(action),
		}

		if supportsSelection(action) {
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

		if action == actionLink {
			sub.Flags().String("link-dir", "", "resource library directory")
		}

		cmd.AddCommand(sub)
	}

	return cmd
}

func commandFor(action string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		logger, err := initLog(cmd.ErrOrStderr())
		if err != nil {
			return emitSetupError(cmd, err)
		}

		defer func() {
			_ = logger.Flush()
			_ = logger.Close()
		}()

		if err := validateOutputFlags(cmd); err != nil {
			return emitSetupError(cmd, err)
		}

		req, err := requestFromCommand(cmd, action)
		if err != nil {
			return emitSetupError(cmd, err)
		}

		res := safeRun(req, cmd.ErrOrStderr())
		if err := emitResult(cmd, res); err != nil {
			return err
		}

		if res.Status == StatusResultOK {
			return nil
		}

		return &commandError{code: exitCodeFor(res.Status), msg: res.Msg}
	}
}

func emitSetupError(cmd *cobra.Command, err error) error {
	if emitErr := emitResult(cmd, failed(err.Error(), nil)); emitErr != nil {
		return errors.Join(err, emitErr)
	}

	return &commandError{code: 1, msg: err.Error()}
}

func validateOutputFlags(cmd *cobra.Command) error {
	output, _ := cmd.Flags().GetString("output")
	if output == "" {
		return nil
	}

	jsonMode, _ := cmd.Flags().GetBool("json")
	if !jsonMode {
		return errors.New("--output requires --json")
	}

	return nil
}

func requestFromCommand(cmd *cobra.Command, action string) (request, error) {
	req := request{action: action, root: flagString(cmd, "root")}

	if supportsSelection(action) {
		sel, provided, err := selectionFromCommand(cmd)
		if err != nil {
			return req, err
		}

		if provided {
			req.selection = &sel
		}
	}

	if action == actionLink {
		req.linkDir = flagString(cmd, "link-dir")
	}

	return req, nil
}

func selectionFromCommand(cmd *cobra.Command) (game.Selection, bool, error) {
	raw := flagString(cmd, "selection")
	path := flagString(cmd, "selection-file")
	keeps, hasKeep := flagStrings(cmd, "keep")
	drops, hasDrop := flagStrings(cmd, "drop")

	if hasKeep || hasDrop {
		if raw != "" || path != "" {
			return game.Selection{}, false, errors.New("--keep and --drop cannot be combined with --selection or --selection-file")
		}

		if err := validateSelectionValues("--keep", keeps); err != nil {
			return game.Selection{}, false, err
		}

		if err := validateSelectionValues("--drop", drops); err != nil {
			return game.Selection{}, false, err
		}

		var sel game.Selection
		if hasKeep {
			sel.Keep = &keeps
		}

		if hasDrop {
			sel.Drop = &drops
		}

		return sel, true, nil
	}

	if raw != "" && path != "" {
		return game.Selection{}, false, errors.New("--selection and --selection-file are mutually exclusive")
	}

	if raw != "" {
		sel, err := parseSelection([]byte(raw))
		if err != nil {
			return game.Selection{}, false, err
		}

		return *sel, true, nil
	}

	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return game.Selection{}, false, fmt.Errorf("read selection file: %w", err)
		}

		sel, err := parseSelection(data)
		if err != nil {
			return game.Selection{}, false, err
		}

		return *sel, true, nil
	}

	return game.Selection{}, false, nil
}

func flagStrings(cmd *cobra.Command, name string) ([]string, bool) {
	flag := cmd.Flags().Lookup(name)
	if flag == nil || !flag.Changed {
		return nil, false
	}

	value, ok := flag.Value.(interface{ GetSlice() []string })
	if !ok {
		return nil, false
	}

	return value.GetSlice(), true
}

func validateSelectionValues(flag string, values []string) error {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s requires non-empty rule ids or paths", flag)
		}
	}

	return nil
}

func parseSelection(data []byte) (*game.Selection, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimSpace(data)

	if len(data) == 0 || data[0] != '{' || data[len(data)-1] != '}' {
		return nil, errors.New("selection must be a JSON object")
	}

	if !utf8.Valid(data) {
		return nil, errors.New("selection must be valid UTF-8")
	}

	var sel game.Selection
	if err := json.Unmarshal(data, &sel); err != nil {
		return nil, fmt.Errorf("invalid selection: %w", err)
	}

	return &sel, nil
}

func flagString(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)

	return value
}

func emitResult(cmd *cobra.Command, res Result) error {
	jsonMode, _ := cmd.Flags().GetBool("json")
	if !jsonMode {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), renderResult(res))

		return err
	}

	data, err := json.Marshal(res)
	if err != nil {
		return err
	}

	data = append(data, '\n')

	output, _ := cmd.Flags().GetString("output")
	if output != "" {
		return os.WriteFile(output, data, 0o600)
	}

	_, err = cmd.OutOrStdout().Write(data)

	return err
}

func renderResult(res Result) string {
	var b strings.Builder
	b.WriteString(res.Msg)

	switch data := res.Data.(type) {
	case ListData:
		for _, g := range data.Genshins {
			_, _ = fmt.Fprintf(&b, "\n  - %s [%s %s]", g.Root, g.Biz, g.Ver)
		}

		appendFailures(&b, data.Failed)
	case DryRunData:
		b.WriteString("\n  game: " + data.Genshin.Root)
		_, _ = fmt.Fprintf(&b, "\n  targets: %d item(s), %s", data.TotalItems, formatBytes(data.TotalBytes))
		appendTargets(&b, data.Rules)
		appendFailures(&b, data.Failed)
	case DeleteData:
		b.WriteString("\n  game: " + data.Genshin.Root)
		_, _ = fmt.Fprintf(&b, "\n  done: %d/%d item(s), %s freed of %s",
			data.DoneItems, data.TotalItems, formatBytes(data.FreedBytes), formatBytes(data.TotalBytes))
		appendFailures(&b, data.Failed)
	}

	return b.String()
}

func appendTargets(b *strings.Builder, rules []Rule) {
	var total, shown int

	for _, r := range rules {
		for _, t := range r.Targets {
			if shown == 0 {
				b.WriteString("\n  sample:")
			}

			total++

			if shown >= 5 {
				continue
			}

			size := "(recorded)"
			if t.SizeBytes != nil {
				size = formatBytes(*t.SizeBytes)
			}

			if r.Id == "" {
				_, _ = fmt.Fprintf(b, "\n    - %s  %s", size, t.Path)
			} else {
				_, _ = fmt.Fprintf(b, "\n    - [%s] %s  %s", r.Id, size, t.Path)
			}

			shown++
		}
	}

	if total > shown {
		_, _ = fmt.Fprintf(b, "\n    ... +%d more", total-shown)
	}
}

func appendFailures(b *strings.Builder, failed *ErrorList) {
	if failed == nil || failed.Err == nil {
		return
	}

	lines := strings.Split(failed.Err.Error(), "\n")
	if len(lines) > 3 {
		_, _ = fmt.Fprintf(b, "\n  failed: %s (+%d more)", strings.Join(lines[:3], "; "), len(lines)-3)

		return
	}

	b.WriteString("\n  failed: " + strings.Join(lines, "; "))
}

func formatBytes(n int64) string {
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

func exitCodeFor(status int) int {
	switch status {
	case StatusResultOK:
		return 0
	case StatusResultPartial:
		return 2
	default:
		return 1
	}
}

func safeRun(req request, stderr io.Writer) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			res = failed(fmt.Sprintf("backend panic: %v\n%s", r, debug.Stack()), nil)
		}
	}()

	return run(req, stderr)
}

func run(req request, stderr io.Writer) Result {
	if !actions[req.action] {
		return failed("unknown action: "+req.action, nil)
	}

	if mutatingActions[req.action] && !hasSelection(req.selection) {
		return failed("no selection given for mutating action", nil)
	}

	if req.action == actionLink && req.linkDir == "" {
		return failed("no link library given", nil)
	}

	games, failedScan := discoverGames(req.root)

	if req.action == actionList {
		if len(games) == 0 && failedScan != nil {
			return failed("listed detected genshin installs: "+failedScan.Error(), NewListData(games, failedScan))
		}

		return resultWith(statusFor(failedScan), "listed detected genshin installs", NewListData(games, failedScan))
	}

	if len(games) == 0 {
		if failedScan != nil {
			return failed("genshin not found: "+failedScan.Error(), nil)
		}

		return failed("genshin not found, pass the game dir (or its parent)", nil)
	}

	if len(games) > 1 {
		return failed("multiple genshin installs found, pass one game dir", NewListData(games, failedScan))
	}

	g := games[0]
	rules, count, total, scanErr := scanRules(g, req.Selection, req.Action)
	failedScan = errors.Join(failedScan, scanErr)

	if mutatingActions[req.Action] && scanErr != nil && (req.Action == actionDelete || len(rules) == 0) {
		return failed("failed to scan cleanup targets: "+scanErr.Error(), nil)
	}

	if req.Action == actionDry || req.Action == actionStubs || req.Action == actionLinked {
		stage, msg := StageDryRun, "dry run: files that would be cleaned"

		switch req.Action {
		case actionStubs:
			stage, msg = StageStubScan, "stub scan: 0-byte cleanup targets"
		case actionLinked:
			stage, msg = StageLinkScan, "link scan: files symbolic-linked to the resource library"
		}

		return resultWith(statusFor(failedScan), msg, NewDryRunData(g, stage, count, total, rules, failedScan))
	}

	if running, err := gameRunning(); err != nil {
		return failed("cannot check whether genshin is running: "+err.Error(), nil)
	} else if running {
		return failed("genshin is running, close it before cleaning", nil)
	}

	tracked, trackedErr := trackedFor(g, req.Action)
	if trackedErr != nil {
		return failed("cannot read the persist manifests: "+trackedErr.Error(), nil)
	}

	done, freed, stubbedInstead, mutationErr := mutate(g, req, rules, tracked)
	failedScan = errors.Join(failedScan, mutationErr)

	stage, msg := mutationOutcome(req.Action, stubbedInstead)

	return resultWith(statusFor(failedScan), msg,
		NewDeleteData(g, stage, count, total, done, freed, failedScan))
}

func hasSelection(sel *game.Selection) bool {
	return sel != nil && (sel.Keep != nil || sel.Drop != nil)
}

func scanRules(g game.Game, sel *game.Selection, action string) ([]Rule, int, int64, error) {
	collected, err := game.CollectRules(g)
	if sel != nil {
		collected = sel.Apply(collected)
	}

	failed := err

	linked, linkedErr := cleaner.LinkedPaths(g)
	if linkedErr != nil {
		return nil, 0, 0, linkedErr
	}

	var (
		out   = make([]Rule, 0, len(collected))
		count int
		total int64
	)

	for _, r := range collected {
		targets := make([]Target, 0, len(r.Targets))

		for p := range r.Targets {
			info, err := os.Lstat(p)
			if action == actionLinked {
				info, err = os.Stat(p)
			}

			if err != nil {
				key := strings.ToLower(filepath.Clean(p))

				if action == actionLinked {
					if _, ok := linked[key]; ok {
						targets = append(targets, Target{Path: p})
					}

					continue
				}

				if (action == actionStubs || action == actionUnstub) && errors.Is(err, fs.ErrNotExist) {
					continue
				}

				failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

				continue
			}

			size := info.Size()
			if (action == actionStubs || action == actionUnstub) != (size == 0) {
				continue
			}

			key := strings.ToLower(filepath.Clean(p))
			if action == actionLinked {
				if _, ok := linked[key]; !ok {
					continue
				}
			} else if action != actionLink && action != actionUnlink {
				if _, ok := linked[key]; ok {
					continue
				}
			}

			total += size
			targets = append(targets, Target{Path: p, SizeBytes: &size})
		}

		count += len(targets)
		slices.SortFunc(targets, func(a, b Target) int {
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
		out = append(out, Rule{Id: r.Id, Params: r.Params, Targets: targets})
	}

	if action == actionLinked || action == actionUnlink {
		out, count = appendMissingLinks(sel, linked, out, count)
	}

	// Dedicated backups and locked zero-byte files keep stubs visible across
	// game version upgrades; merge the ones the category scan no longer
	// enumerates so every stub stays unlockable.
	if action == actionStubs || action == actionUnstub {
		var serr error

		out, count, serr = appendRecordedStubs(sel, g, out, count)
		failed = errors.Join(failed, serr)
	}

	return out, count, total, failed
}

// appendMissingLinks synthesizes rules for recorded links the file scan did
// not cover: files gone (restore sources after a crash) or outside the
// scanned categories. Values keep the recorded original case.
func appendMissingLinks(sel *game.Selection, linked map[string]string, out []Rule, count int) ([]Rule, int) {
	covered := make(map[string]struct{}, count)

	for _, r := range out {
		for _, t := range r.Targets {
			covered[strings.ToLower(filepath.Clean(t.Path))] = struct{}{}
		}
	}

	var missing []string

	for key, path := range linked {
		if _, ok := covered[key]; !ok {
			missing = append(missing, path)
		}
	}

	if len(missing) == 0 {
		return out, count
	}

	slices.Sort(missing)
	out = append(out, Rule{Id: "linkedMissing", Targets: make([]Target, 0, len(missing))})
	rule := &out[len(out)-1]

	for _, p := range missing {
		if sel != nil {
			if sel.Keep != nil && !containsFold(*sel.Keep, p) {
				continue
			}

			if sel.Drop != nil && containsFold(*sel.Drop, p) {
				continue
			}
		}

		rule.Targets = append(rule.Targets, Target{Path: p})
		count++
	}

	return out, count
}

// appendRecordedStubs merges recorded locked files into the stub and unstub
// scans: locked files from earlier game versions stay visible and
// unlockable even when the category scan no longer enumerates them.
func appendRecordedStubs(sel *game.Selection, g game.Game, out []Rule, count int) ([]Rule, int, error) {
	stubbed, err := cleaner.StubbedPaths(g)
	if err != nil {
		return out, count, err
	}

	if len(stubbed) == 0 {
		return out, count, nil
	}

	covered := make(map[string]struct{}, count)

	for _, r := range out {
		for _, t := range r.Targets {
			covered[strings.ToLower(filepath.Clean(t.Path))] = struct{}{}
		}
	}

	var missing []string

	for _, p := range stubbed {
		if _, ok := covered[strings.ToLower(filepath.Clean(p))]; !ok {
			missing = append(missing, p)
		}
	}

	if len(missing) == 0 {
		return out, count, nil
	}

	out = append(out, Rule{Id: "stubbedIndex", Targets: make([]Target, 0, len(missing))})
	rule := &out[len(out)-1]

	for _, p := range missing {
		if sel != nil {
			if sel.Keep != nil && !containsFold(*sel.Keep, p) {
				continue
			}

			if sel.Drop != nil && containsFold(*sel.Drop, p) {
				continue
			}
		}

		rule.Targets = append(rule.Targets, Target{Path: p})
		count++
	}

	return out, count, nil
}

func containsFold(values []string, p string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return strings.EqualFold(v, p) })
}

// progressReporter streams mutation progress to stderr as JSON lines; the
// UI parses "@progress" lines and drives its progress bar.
type progressReporter struct {
	last time.Time
}

func mutate(g game.Game, req Request, rules []Rule, tracked map[string]struct{}) (int, int64, int, error) {
	var (
		handled        []string
		stubbed        []string
		linkPaths      []string
		freed          int64
		done           int
		stubbedInstead int
		failed         error
	)

	var filesTotal int

	var bytesTotal int64

	for _, r := range rules {
		for _, t := range r.Targets {
			filesTotal++

			if t.SizeBytes != nil {
				bytesTotal += *t.SizeBytes
			}
		}
	}

	reporter := &progressReporter{}

	for _, r := range rules {
		for _, t := range r.Targets {
			if t.SizeBytes == nil {
				// Missing recorded links have no size; unlink still needs
				// them so the library copy can be moved back. Recorded stubs
				// from earlier versions have no size either, but unlock like
				// any other stub.
				switch req.Action {
				case actionUnlink:
					handled = append(handled, t.Path)
					done++
				case actionUnstub:
					if err := cleaner.Unstub(g, t.Path); err != nil {
						failed = errors.Join(failed, &PathError{Path: t.Path, Reason: err.Error()})
					} else {
						handled = append(handled, t.Path)
						done++
						reporter.force(done, filesTotal, freed, bytesTotal)
					}
				}

				continue
			}

			_, isTracked := tracked[strings.ToLower(filepath.Clean(t.Path))]

			var err error

			switch req.Action {
			case actionStub:
				if err = cleaner.Stub(g, t.Path); err == nil {
					freed += *t.SizeBytes
				}
			case actionUnstub:
				err = cleaner.Unstub(g, t.Path)
			case actionLink:
				handled = append(handled, t.Path)
				linkPaths = append(linkPaths, t.Path)
			case actionUnlink:
				handled = append(handled, t.Path)
			default:
				if isTracked {
					if err = cleaner.Stub(g, t.Path); err == nil {
						freed += *t.SizeBytes
						stubbedInstead++
					}
				} else {
					err = os.RemoveAll(t.Path)
					if err == nil {
						freed += *t.SizeBytes
					}
				}
			}

			if err != nil {
				failed = errors.Join(failed, &PathError{Path: t.Path, Reason: err.Error()})

				continue
			}

			done++
			reporter.force(done, filesTotal, freed, bytesTotal)

			if req.Action != actionLink && req.Action != actionUnlink {
				handled = append(handled, t.Path)
			}

			if req.Action == actionStub || req.Action == actionUnstub || (req.Action == actionDelete && isTracked) {
				stubbed = append(stubbed, t.Path)
			}
		}
	}

	switch req.Action {
	case actionLink:
		res, err := cleaner.Link(g, req.LinkDir, linkPaths, reporter.report)
		failed = errors.Join(failed, err)
		done = len(res.Linked) + len(res.Already)
		freed = res.MovedBytes

		logInfo(fmt.Sprintf("link: moved %d, already linked %d, moved %d bytes",
			len(res.Linked), len(res.Already), res.MovedBytes))
	case actionUnlink:
		unlinked, err := cleaner.Unlink(g, handled, reporter.report)
		failed = errors.Join(failed, err)
		done = len(unlinked)

		logInfo(fmt.Sprintf("unlink: moved back %d independent copies", len(unlinked)))
	case actionStub, actionUnstub, actionDelete:
		if req.Action == actionUnstub {
			changed, err := cleaner.UnstubManifests(g, handled)
			failed = errors.Join(failed, err)

			logInfo(fmt.Sprintf("manifests updated: %d", len(changed)))

			break
		}

		// A previous run may have stubbed files without finishing the
		// manifest sync, and a rescan cannot see zero-byte files again; the
		// sync therefore always covers the recorded stubs as well.
		if recorded, rerr := cleaner.StubbedPaths(g); rerr == nil {
			stubbed = append(stubbed, recorded...)
		} else {
			failed = errors.Join(failed, rerr)
		}

		if len(stubbed) > 0 {
			sync, err := cleaner.SyncManifests(g, stubbed)
			failed = errors.Join(failed, err)
			freed += sync.RemovedBytes

			logInfo(fmt.Sprintf("persist manifests synchronized: %s (backup: %s)",
				sync.DescribeSync(), sync.Backup))
		}
	}

	reporter.force(done, filesTotal, freed, bytesTotal)

	return done, freed, stubbedInstead, failed
}

// progressReporter streams mutation progress to stderr as JSON lines; the UI
// parses "@progress" lines and drives its progress bar. File-level updates
// are forced, chunk-level ones throttled by the reporter.
func (p *progressReporter) force(filesDone, filesTotal int, doneBytes, totalBytes int64) {
	line, err := json.Marshal(map[string]any{
		"msg":        "progress",
		"filesDone":  filesDone,
		"filesTotal": filesTotal,
		"bytesDone":  doneBytes,
		"bytesTotal": totalBytes,
	})
	if err != nil {
		return
	}

	out := p.out
	if out == nil {
		out = os.Stderr
	}

	_, _ = fmt.Fprintf(out, "@progress %s\n", line)
}

// report throttles chunk-level progress to a few updates per second.
func (p *progressReporter) report(filesDone, filesTotal int, doneBytes, totalBytes int64) {
	now := time.Now()
	if now.Sub(p.last) < 100*time.Millisecond {
		return
	}

	p.last = now
	p.force(filesDone, filesTotal, doneBytes, totalBytes)
}

func trackedFor(g game.Game, action string) (map[string]struct{}, error) {
	if action != actionDelete {
		return map[string]struct{}{}, nil
	}

	return cleaner.ManifestTracked(g)
}

func mutationOutcome(action string, stubbedInstead int) (string, string) {
	switch action {
	case actionStub:
		return StageStub, "stubbing finished"
	case actionUnstub:
		return StageUnstub, "unlocking finished"
	case actionLink:
		return StageLink, "linking finished"
	case actionUnlink:
		return StageUnlink, "unlinking finished"
	default:
		msg := "deletion finished"
		if stubbedInstead > 0 {
			msg = fmt.Sprintf("%s (%d manifest-tracked media file(s) stubbed instead of deleted)",
				msg, stubbedInstead)

			logInfo(fmt.Sprintf("%d manifest-tracked media file(s) kept as stubs instead of being deleted",
				stubbedInstead))
		}

		return StageDelete, msg
	}
}

func statusFor(err error) int {
	if err != nil {
		return StatusResultPartial
	}

	return StatusResultOK
}

func resultWith(status int, msg string, data any) Result {
	return Result{Status: status, Msg: msg, Data: data}
}

func failed(msg string, data any) Result {
	return resultWith(StatusResultFailed, msg, data)
}

// gate releases end-of-input once the server has produced a response or a
// handler has finished, whichever comes first. An immediate end of input
// would make the server close the channel and drop the response still being
// written; but no handler runs for a parse error, an unknown method or an
// empty batch, so response output must release the gate for those too.
type gate struct {
	once sync.Once
	done chan struct{}
	seen atomic.Bool
}

func newGate() *gate {
	return &gate{done: make(chan struct{})}
}

func (g *gate) release() { g.once.Do(func() { close(g.done) }) }

type gatedReader struct {
	io.Reader
	gate *gate
}

func (r gatedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.gate.seen.Store(true)
	}

	// A stream that never delivered anything has no answer to wait for, and
	// holding end of input back would deadlock the server.
	if errors.Is(err, io.EOF) {
		if !r.gate.seen.Load() {
			return n, err
		}

		<-r.gate.done
	}

	return n, err
}

type gatedWriter struct {
	io.Writer
	gate *gate
}

func (w gatedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.gate.release()
	}

	return n, err
}

func (gatedWriter) Close() error { return nil }
