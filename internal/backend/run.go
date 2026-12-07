package backend

import (
	"bytes"
	"cmp"
	"context"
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
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sn0wo2/genshin-cleaner/internal/cleaner"
	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/creachadair/jrpc2"
	"github.com/creachadair/jrpc2/channel"
	"github.com/creachadair/jrpc2/handler"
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

func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:  "genshin-cleaner-backend",
		Args: cobra.NoArgs,
	}

	cmd.Flags().String("request", "", "read JSON-RPC requests from a file instead of stdin")
	cmd.Flags().String("result", "", "write JSON-RPC responses to a file instead of stdout")

	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		input := cmd.InOrStdin()
		output := cmd.OutOrStdout()

		requestPath, err := cmd.Flags().GetString("request")
		if err != nil {
			return err
		}

		if requestPath != "" {
			file, err := os.Open(requestPath)
			if err != nil {
				return err
			}

			defer func() { _ = file.Close() }()

			data, err := io.ReadAll(file)
			if err != nil {
				return err
			}

			if len(data) == 0 {
				return errors.New("request file is empty")
			}

			// The channel splitter trims the trailing delimiter byte, so a
			// request file without a final newline would lose the last byte
			// of its JSON.
			if data[len(data)-1] != '\n' {
				data = append(data, '\n')
			}

			input = bytes.NewReader(data)
		}

		resultPath, err := cmd.Flags().GetString("result")
		if err != nil {
			return err
		}

		if resultPath != "" {
			file, err := os.OpenFile(resultPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}

			defer func() { _ = file.Close() }()

			output = file
		}

		return Serve(input, output)
	}

	return cmd
}

func Serve(input io.Reader, output io.Writer) error {
	logger, err := initLog()
	if err != nil {
		return err
	}

	defer func() {
		_ = logger.Flush()
		_ = logger.Close()
	}()

	gate := newGate()

	srv := jrpc2.NewServer(handler.Map{"run": handler.New(safeRun)}, &jrpc2.ServerOptions{Concurrency: 1})
	srv.Start(channel.Line(gatedReader{Reader: input, gate: gate}, gatedWriter{Writer: output, gate: gate}))

	// The input gate holds back end-of-input until the response to the last
	// request has been written; an immediate end of input would make the
	// server stop and drop that response.
	return srv.Wait()
}

func safeRun(ctx context.Context, req Request) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = failed(fmt.Sprintf("backend panic: %v\n%s", r, debug.Stack()), nil)
			err = nil
		}
	}()

	return run(ctx, req), nil
}

func run(_ context.Context, req Request) Result {
	if req.V != Version {
		return failed("unsupported protocol version", nil)
	}

	if !actions[req.Action] {
		return failed("unknown action: "+req.Action, nil)
	}

	if mutatingActions[req.Action] && !hasSelection(req.Selection) {
		return failed("no selection given for mutating action", nil)
	}

	if (req.Action == actionLink) && req.LinkDir == "" {
		return failed("no link library given", nil)
	}

	games, failedScan := discoverGames(req.Root)

	if req.Action == actionList {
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

	fmt.Fprintf(os.Stderr, "@progress %s\n", line)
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
