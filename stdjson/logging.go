package stdjson

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/Sn0wo2/genshin-cleaner/genshin"
)

type Status int

const (
	StatusLogDebug Status = 100
	StatusLogInfo  Status = 101
	StatusLogWarn  Status = 102
	StatusLogError Status = 103

	StatusResultOK      Status = 200
	StatusResultFailed  Status = 201
	StatusResultPartial Status = 202
)

const Version = "0.0.0"

var buildVersion = Version

const Protocol = 1

const (
	StageScan       = "scan"
	StageList       = "list"
	StageDryRun     = "dry-run"
	StageDelete     = "delete"
	StageStub       = "stub"
	StageUnstub     = "unstub"
	StageStubScan   = "stub-scan"
	StageRestore    = "restore"
	StagePostUpdate = "post-update"
)

type Data struct {
	V       int    `json:"v"`
	Version string `json:"version,omitempty"`
	Stage   string `json:"stage,omitempty"`
}

type Failure struct {
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

type PathError struct {
	Path   string
	Reason string
}

func (e *PathError) Error() string { return e.Path + ": " + e.Reason }

type ErrorList struct {
	Err error
}

func (e ErrorList) MarshalJSON() ([]byte, error) {
	if e.Err == nil {
		return []byte("null"), nil
	}

	out := []Failure{}

	for stack := []error{e.Err}; len(stack) > 0; {
		err := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if err == nil {
			continue
		}

		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, inner := range slices.Backward(joined.Unwrap()) {
				stack = append(stack, inner)
			}

			continue
		}

		f := Failure{Reason: err.Error()}
		switch pe := err.(type) {
		case *PathError:
			f.Path, f.Reason = pe.Path, pe.Reason
		case *fs.PathError:
			f.Path, f.Reason = pe.Path, pe.Err.Error()
		}

		out = append(out, f)
	}

	return json.Marshal(out)
}

type ListData struct {
	Data
	Genshins []genshin.Genshin `json:"genshins,omitempty"`
	Failed   *ErrorList        `json:"failed,omitempty"`
}

type DryRunData struct {
	Data
	Genshin    genshin.Genshin `json:"genshin"`
	TotalItems int             `json:"totalItems,omitempty"`
	TotalBytes int64           `json:"totalBytes,omitempty"`
	Rules      []Rule          `json:"rules,omitempty"`
	Failed     *ErrorList      `json:"failed,omitempty"`
}

type DeleteData struct {
	Data
	Genshin    genshin.Genshin `json:"genshin"`
	TotalItems int             `json:"totalItems,omitempty"`
	TotalBytes int64           `json:"totalBytes,omitempty"`
	DoneItems  int             `json:"doneItems,omitempty"`
	FreedBytes int64           `json:"freedBytes,omitempty"`
	Failed     *ErrorList      `json:"failed,omitempty"`
}

type Rule struct {
	Id      string   `json:"id,omitempty"`
	Params  []string `json:"params,omitempty"`
	Targets []Target `json:"targets,omitempty"`
}

type Target struct {
	Path      string `json:"path,omitempty"`
	SizeBytes *int64 `json:"sizeBytes,omitempty"`
}

func NewListData(genshins []genshin.Genshin, failed error) ListData {
	data := ListData{Data{V: Protocol, Version: buildVersion, Stage: StageList}, genshins, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

func NewDryRunData(g genshin.Genshin, stage string, totalItems int, totalBytes int64, rules []Rule, failed error) DryRunData {
	data := DryRunData{Data{V: Protocol, Version: buildVersion, Stage: stage}, g, totalItems, totalBytes, rules, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

func NewDeleteData(g genshin.Genshin, stage string, totalItems int, totalBytes int64, doneItems int, freedBytes int64, failed error) DeleteData {
	data := DeleteData{Data{V: Protocol, Version: buildVersion, Stage: stage}, g, totalItems, totalBytes, doneItems, freedBytes, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

var (
	resultHandler slog.Handler
	logHandler    slog.Handler
	debug         bool
)

func Init(debugging bool) {
	InitTo(debugging, os.Stdout)
}

func InitTo(debugging bool, output io.Writer) {
	debug = debugging
	opts := slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.LevelKey {
			if lv, ok := a.Value.Any().(slog.Level); ok {
				return slog.Int("status", int(lv))
			}
		}

		return a
	}}

	var logOutput io.Writer = os.Stderr

	if debugging {
		output = &Writer{dst: output}
		logOutput = &Writer{dst: logOutput}
	}

	resultHandler = slog.NewJSONHandler(output, &opts)
	logHandler = slog.NewJSONHandler(logOutput, &opts)
}

func NoData() Data { return Data{V: Protocol, Version: buildVersion} }

func StageData(stage string) Data { return Data{V: Protocol, Version: buildVersion, Stage: stage} }

func emit(h slog.Handler, s Status, msg string, data any) error {
	ctx := context.Background()
	level := slog.Level(s)

	if !h.Enabled(ctx, level) {
		return nil
	}

	record := slog.NewRecord(time.Time{}, level, msg, 0)
	record.AddAttrs(slog.Any("data", data))

	return h.Handle(ctx, record)
}

func Log[T any](s Status, msg string, data T) {
	if s == StatusLogDebug && !debug {
		return
	}

	_ = emit(logHandler, s, msg, data)
}

func WriteResult(status Status, msg string, data any) error {
	return emit(resultHandler, status, msg, data)
}

func Result[T any](s Status, msg string, data T) {
	_ = WriteResult(s, msg, data)
}
