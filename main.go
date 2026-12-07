//go:build windows

package main

import (
	"os"

	"github.com/Sn0wo2/genshin-cleaner/internal/backend"
)

func main() {
	if err := backend.NewCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
