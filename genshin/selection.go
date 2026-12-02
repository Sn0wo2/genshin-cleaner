package genshin

import "io/fs"

type Selection struct {
	Keep *[]string `json:"keep,omitempty"`
	Drop *[]string `json:"drop,omitempty"`
}

func (s Selection) Apply(rules []ScanRule) []ScanRule {
	keep, drop := selectionSet(s.Keep), selectionSet(s.Drop)

	out := make([]ScanRule, 0, len(rules))
	for _, r := range rules {
		if len(r.Targets) == 0 || drop[r.Id] {
			continue
		}

		if keep != nil || drop != nil {
			keepRule := keep == nil || keep[r.Id]

			targets := make(map[string]fs.DirEntry, len(r.Targets))
			for path, entry := range r.Targets {
				if (keepRule || keep[path]) && !drop[path] {
					targets[path] = entry
				}
			}

			r.Targets = targets
		}

		if len(r.Targets) > 0 {
			out = append(out, r)
		}
	}

	return out
}

func selectionSet(values *[]string) map[string]bool {
	if values == nil {
		return nil
	}

	set := make(map[string]bool, len(*values))
	for _, value := range *values {
		set[value] = true
	}

	return set
}
