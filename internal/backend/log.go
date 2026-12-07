package backend

import (
	"os"

	"github.com/Sn0wo2/caelum"
)

func initLog() (*caelum.Logger, error) {
	cfg := caelum.DefaultConfig()
	cfg.Writer = os.Stderr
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
