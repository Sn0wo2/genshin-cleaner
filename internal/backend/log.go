package backend

import (
	"io"

	"github.com/Sn0wo2/caelum"
)

func initLog(w io.Writer) (*caelum.Logger, error) {
	cfg := caelum.DefaultConfig()
	cfg.Writer = w
	cfg.Writers = []caelum.Writer{{
		Target: caelum.WriterTargetBuffered,
		Format: caelum.FormatJSON,
	}}

	return caelum.Init(cfg)
}

func logInfo(msg string) {
	_ = caelum.Info(msg)
}

func logWarn(msg string) {
	_ = caelum.Warn(msg)
}
