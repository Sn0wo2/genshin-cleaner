package backend

import (
	"encoding/json"
	"errors"
	"io/fs"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
)

const (
	StatusLogInfo  = 101
	StatusLogWarn  = 102
	StatusLogError = 103

	StatusResultOK      = 200
	StatusResultFailed  = 201
	StatusResultPartial = 202

	Version = 1

	StageScan     = "scan"
	StageList     = "list"
	StageDryRun   = "dry-run"
	StageDelete   = "delete"
	StageStub     = "stub"
	StageUnstub   = "unstub"
	StageStubScan = "stub-scan"
	StageLink     = "link"
	StageUnlink   = "unlink"
	StageLinkScan = "link-scan"
)

var buildVersion = "0.0.0"

type Request struct {
	V         int             `json:"v"`
	Action    string          `json:"action"`
	Root      string          `json:"root,omitempty"`
	Selection *game.Selection `json:"selection,omitempty"`
	LinkDir   string          `json:"linkDir,omitempty"`
}

type Result struct {
	Status int    `json:"status"`
	Msg    string `json:"msg"`
	Data   any    `json:"data"`
}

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

		f := Failure{Reason: err.Error()}

		var pe *PathError
		if errors.As(err, &pe) {
			f.Path = pe.Path
		} else {
			var fpe *fs.PathError
			if errors.As(err, &fpe) {
				f.Path = fpe.Path
			}
		}

		out = append(out, f)
	}

	walk(e.Err)

	return json.Marshal(out)
}

type ListData struct {
	Data
	Genshins []game.Game `json:"genshins,omitempty"`
	Failed   *ErrorList  `json:"failed,omitempty"`
}

type DryRunData struct {
	Data
	Genshin    game.Game  `json:"genshin"`
	TotalItems int        `json:"totalItems,omitempty"`
	TotalBytes int64      `json:"totalBytes,omitempty"`
	Rules      []Rule     `json:"rules,omitempty"`
	Failed     *ErrorList `json:"failed,omitempty"`
}

type DeleteData struct {
	Data
	Genshin    game.Game  `json:"genshin"`
	TotalItems int        `json:"totalItems,omitempty"`
	TotalBytes int64      `json:"totalBytes,omitempty"`
	DoneItems  int        `json:"doneItems,omitempty"`
	FreedBytes int64      `json:"freedBytes,omitempty"`
	Failed     *ErrorList `json:"failed,omitempty"`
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

func NewListData(games []game.Game, failed error) ListData {
	data := ListData{Data{V: Version, Version: buildVersion, Stage: StageList}, games, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

func NewDryRunData(g game.Game, stage string, totalItems int, totalBytes int64, rules []Rule, failed error) DryRunData {
	data := DryRunData{Data{V: Version, Version: buildVersion, Stage: stage}, g, totalItems, totalBytes, rules, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

func NewDeleteData(g game.Game, stage string, totalItems int, totalBytes int64, doneItems int, freedBytes int64, failed error) DeleteData {
	data := DeleteData{Data{V: Version, Version: buildVersion, Stage: stage}, g, totalItems, totalBytes, doneItems, freedBytes, nil}
	if failed != nil {
		data.Failed = &ErrorList{Err: failed}
	}

	return data
}

func NoData() Data { return Data{V: Version, Version: buildVersion} }

func StageData(stage string) Data { return Data{V: Version, Version: buildVersion, Stage: stage} }
