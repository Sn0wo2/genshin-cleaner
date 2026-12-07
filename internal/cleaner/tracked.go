package cleaner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
)

func ManifestTracked(g game.Game) (map[string]struct{}, error) {
	bases := manifestBases(g)
	out := make(map[string]struct{}, 8192)

	found, err := manifests(g)
	if err != nil {
		return out, err
	}

	for _, p := range found {
		data, err := os.ReadFile(p)
		if err != nil {
			return out, err
		}

		for _, line := range bytes.Split(data, []byte("\n")) {
			var entry struct {
				RemoteName string `json:"remoteName"`
				LocalName  string `json:"localName"`
			}

			if json.Unmarshal(bytes.TrimSpace(line), &entry) != nil {
				if len(bytes.TrimSpace(line)) == 0 {
					continue
				}

				return out, fmt.Errorf("%s: invalid manifest record", p)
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

	return out, nil
}
