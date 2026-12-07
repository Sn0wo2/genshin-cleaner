package cleaner

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/Sn0wo2/genshin-cleaner/internal/win"
)

// Stub truncates the file to zero bytes and locks it. The unified state
// records the stub before the file is touched, so a crash can never leave a
// stub that no later version's unlock can find.
func Stub(g game.Game, path string) error {
	st, err := storage.LoadLock(g)
	if err != nil {
		return err
	}

	rel := storage.GameRelative(g, path)
	sec := st.Game()

	added := false

	if !containsFold(sec.Stubbed, rel) {
		sec.Stubbed = append(sec.Stubbed, rel)
		added = true

		if err := st.Save(); err != nil {
			return err
		}
	}

	if err := stubFile(path); err != nil {
		if added {
			if info, serr := os.Lstat(path); serr == nil && info.Size() > 0 {
				// The file is untouched, so the record this call added has
				// no recovery value. A truncated file keeps the record: it
				// is the only way a later unlock finds the stub.
				sec.Stubbed = deleteFold(sec.Stubbed, rel)

				if serr := st.Save(); serr != nil {
					err = errors.Join(err, serr)
				}
			}
		}

		return err
	}

	return nil
}

// Unstub clears the read-only attribute and normalizes the DACL, then drops
// the stub record from every version section that mentions the file. The
// game or its launcher restores the content afterwards.
func Unstub(g game.Game, path string) error {
	if err := unstubFile(path); err != nil {
		return err
	}

	st, err := storage.LoadLock(g)
	if err != nil {
		return err
	}

	rel := storage.GameRelative(g, path)
	changed := false

	for _, sec := range st.All() {
		if sec == nil || !containsFold(sec.Stubbed, rel) {
			continue
		}

		sec.Stubbed = deleteFold(sec.Stubbed, rel)
		changed = true
	}

	if changed {
		return st.Save()
	}

	return nil
}

func stubFile(path string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to stub a symbolic link; unlink it first")
	}

	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
	}

	werr := os.WriteFile(path, nil, 0o600)
	if werr != nil {
		if uerr := unstubFile(path); uerr != nil {
			return errors.Join(werr, uerr)
		}

		werr = os.WriteFile(path, nil, 0o600)
	}

	if werr != nil {
		return werr
	}

	// A stub stays locked: the launcher must not refill the placeholder.
	return win.SetReadOnly(path)
}

func unstubFile(path string) error {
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

	if uerr := unstubFile(path); uerr != nil {
		return errors.Join(err, uerr)
	}

	return nil
}

func containsFold(list []string, v string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, v) })
}

func deleteFold(list []string, v string) []string {
	return slices.DeleteFunc(list, func(s string) bool { return strings.EqualFold(s, v) })
}
