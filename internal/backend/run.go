package backend

import (
	"cmp"
	"context"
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

			input = file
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

	done := make(chan struct{})

	var once sync.Once

	release := func() { once.Do(func() { close(done) }) }
	runHandler := func(ctx context.Context, req Request) (Result, error) {
		defer release()

		return safeRun(ctx, req)
	}

	srv := jrpc2.NewServer(handler.Map{"run": handler.New(runHandler)}, &jrpc2.ServerOptions{Concurrency: 1})
	srv.Start(channel.Line(gatedReader{Reader: input, done: done}, nopWriteCloser{Writer: output}))

	err = srv.Wait()

	release()

	return err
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

	return out, count, total, failed
}

func appendMissingLinks(sel *game.Selection, linked map[string]struct{}, out []Rule, count int) ([]Rule, int) {
	covered := make(map[string]struct{}, count)

	for _, r := range out {
		for _, t := range r.Targets {
			covered[strings.ToLower(filepath.Clean(t.Path))] = struct{}{}
		}
	}

	var missing []string

	for key := range linked {
		if _, ok := covered[key]; !ok {
			missing = append(missing, key)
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

func containsFold(values []string, p string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return strings.EqualFold(v, p) })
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

	for _, r := range rules {
		for _, t := range r.Targets {
			if t.SizeBytes == nil {
				if req.Action == actionUnlink {
					handled = append(handled, t.Path)
					done++
				}

				continue
			}

			_, isTracked := tracked[strings.ToLower(filepath.Clean(t.Path))]

			var err error

			switch req.Action {
			case actionStub:
				if err = cleaner.Stub(t.Path); err == nil {
					freed += *t.SizeBytes
				}
			case actionUnstub:
				err = cleaner.Unstub(t.Path)
			case actionLink:
				handled = append(handled, t.Path)
				linkPaths = append(linkPaths, t.Path)
			case actionUnlink:
				handled = append(handled, t.Path)
			default:
				if isTracked {
					if err = cleaner.Stub(t.Path); err == nil {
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
		res, err := cleaner.Link(g, req.LinkDir, linkPaths)
		failed = errors.Join(failed, err)
		done = len(res.Linked) + len(res.Already)
		freed = res.MovedBytes

		logInfo(fmt.Sprintf("link: moved %d, already linked %d, moved %d bytes",
			len(res.Linked), len(res.Already), res.MovedBytes))
	case actionUnlink:
		unlinked, err := cleaner.Unlink(g, handled)
		failed = errors.Join(failed, err)
		done = len(unlinked)

		logInfo(fmt.Sprintf("unlink: restored %d independent copies", len(unlinked)))
	case actionStub, actionUnstub, actionDelete:
		if req.Action == actionUnstub {
			changed, err := cleaner.UnstubManifests(g, handled)
			failed = errors.Join(failed, err)

			logInfo(fmt.Sprintf("manifests updated: %d", len(changed)))

			break
		}

		if len(stubbed) > 0 {
			sync, err := cleaner.SyncManifests(g, stubbed)
			failed = errors.Join(failed, err)
			freed += sync.RemovedBytes

			logInfo(fmt.Sprintf("persist manifests synchronized: %s (backup: %s)",
				sync.DescribeSync(), sync.Backup))
		}
	}

	return done, freed, stubbedInstead, failed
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

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error { return nil }

type gatedReader struct {
	io.Reader
	done <-chan struct{}
}

func (r gatedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		<-r.done
	}

	return n, err
}
