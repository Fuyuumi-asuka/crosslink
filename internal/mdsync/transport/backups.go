package transport

import (
	"path/filepath"
	"sort"
	"strings"
)

func sortBackups(paths []string) {
	sort.Slice(paths, func(i, j int) bool {
		ti := backupTS(paths[i])
		tj := backupTS(paths[j])
		if ti != tj {
			return ti > tj
		}
		return paths[i] > paths[j]
	})
}

func backupTS(path string) string {
	name := filepath.Base(path)
	i := strings.LastIndex(name, ".bak-")
	if i < 0 {
		return ""
	}
	return name[i+5:]
}
