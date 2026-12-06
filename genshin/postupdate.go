package genshin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// slimmablePrefixes mirrors the paths a launcher is willing to treat as
// optional media rather than required game data. FufuLauncher >= 1.7.2.5
// skips such a file during its update verify pass when the file is 0 bytes
// *and* carries a deny-write ACL (GameUpdateService.Verify.cs ->
// IsSlimmableAssetPath + CutsceneProtectionService.IsStubbedAndLocked).
//
// The consequence matters: a deleted file can never be recognised that way,
// because IsStubbedAndLocked requires the file to exist. Deleting a tracked
// media asset is therefore strictly worse than leaving a locked stub behind.
var slimmablePrefixes = []string{
	"/streamingassets/videoassets/standalonewindows64/",
	"/streamingassets/audioassets/",
}

// ManifestTracked returns every absolute path mentioned by any installer
// manifest, lower-cased. It uses the same base list as rewrite() so that
// manifest-relative names and install-root-relative names both resolve.
func ManifestTracked(g Genshin) map[string]struct{} {
	bases := manifestBases(g)
	out := make(map[string]struct{}, 8192)

	for _, path := range g.manifests() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		for line := range bytes.SplitSeq(data, []byte("\n")) {
			var entry struct {
				RemoteName string `json:"remoteName"`
				LocalName  string `json:"localName"`
			}

			if json.Unmarshal(bytes.TrimSpace(line), &entry) != nil {
				continue
			}

			for _, name := range []string{entry.RemoteName, entry.LocalName} {
				if name == "" {
					continue
				}

				rel := filepath.FromSlash(name)
				for _, base := range bases {
					out[strings.ToLower(filepath.Join(base, rel))] = struct{}{}
				}
			}
		}
	}

	return out
}

// PostUpdateResult reports what a post-update pass changed.
type PostUpdateResult struct {
	Restubbed  []string   // were restored to full size by the launcher, now stubs again
	Relocked   []string   // already 0 bytes; a legacy lock (if any) was removed
	Manifests  []string   // persist manifests rewritten
	Backup     string     // manifest backup directory, empty when nothing changed
	FreedBytes int64      // bytes reclaimed by re-stubbing and artifact cleanup
	Sync       SyncResult // full manifest-sync result
}

// PostUpdate recovers a cleaned install after a launcher update.
//
// It intentionally does not try to prevent the download: an official launcher
// re-hashes every asset after updating, so any stub is refilled before the pass
// can run. What it does is reclaim the space again and put the manifests and
// the stub locks back into the state the cleaner would have produced.
func PostUpdate(g Genshin, editor bool) (PostUpdateResult, error) {
	var (
		res  PostUpdateResult
		errs error
	)

	var targets []string

	if state := LoadStubPaths(g); len(state) > 0 {
		// Only re-stub what the user actually cleaned. A launcher update may
		// restore one file; re-stubbing every cutscene in the install would be
		// a nasty surprise (and 80+ GB of deletions).
		for path := range state {
			targets = append(targets, path)
		}

		sort.Strings(targets)
	} else {
		rules, err := CollectRules(g, editor)
		if err != nil {
			errs = errors.Join(errs, err)
		}

		for _, rule := range rules {
			for path := range rule.Targets {
				targets = append(targets, path)
			}
		}
	}

	var handled []string

	for _, path := range targets {
		info, ierr := os.Stat(path)
		if ierr != nil {
			continue
		}

		if info.Size() == 0 {
			// Already empty: just normalize any legacy ReadOnly/ACL so the
			// v14-style plain stub is what the game sees.
			if lerr := StubPlain(path); lerr != nil {
				errs = errors.Join(errs, fmt.Errorf("%s: %w", path, lerr))

				continue
			}

			res.Relocked = append(res.Relocked, path)
		} else {
			if serr := StubPlain(path); serr != nil {
				errs = errors.Join(errs, fmt.Errorf("%s: %w", path, serr))

				continue
			}

			res.Restubbed = append(res.Restubbed, path)
			res.FreedBytes += info.Size()
		}

		// Feed already-stubbed paths to the manifest pass too: the launcher
		// may have overwritten the manifest with remote values while the
		// file stayed empty, and the entry has to be re-pinned either way.
		handled = append(handled, path)
	}

	if len(handled) > 0 {
		sync, serr := SyncManifests(g, handled)
		res.Backup, res.Manifests = sync.Backup, sync.Manifests
		res.FreedBytes += sync.RemovedBytes
		res.Sync = sync

		if serr != nil {
			errs = errors.Join(errs, serr)
		}
	}

	return res, errs
}
