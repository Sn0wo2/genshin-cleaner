package cleaner

import (
	"errors"
	"os"

	"github.com/Sn0wo2/genshin-cleaner/internal/win"
)

func Stub(path string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to stub a symbolic link; unlink it first")
	}

	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
	}

	werr := os.WriteFile(path, nil, 0o600)
	if werr == nil {
		return nil
	}

	if uerr := Unstub(path); uerr != nil {
		return errors.Join(werr, uerr)
	}

	return os.WriteFile(path, nil, 0o600)
}

func Unstub(path string) error {
	if err := win.NormalizeDACL(path); err != nil {
		return err
	}

	return win.ClearReadOnly(path)
}

func prepareWrite(path string) error {
	err := win.ClearReadOnly(path)
	if err == nil {
		return nil
	}

	if uerr := Unstub(path); uerr != nil {
		return errors.Join(err, uerr)
	}

	return nil
}
