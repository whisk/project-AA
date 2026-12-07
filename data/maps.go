package data

import (
	"io/fs"
	"path"
	"sort"
	"strings"
)

// ListEmbeddedMaps auto-discovers all built-in map package directories under data/files/maps/
// (any subdirectory containing a map.json file), sorted alphabetically.
// Adding a new map directory requires zero Go code changes.
func ListEmbeddedMaps() []string {
	sub := EmbeddedFS()
	entries, err := fs.ReadDir(sub, "maps")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := fs.Stat(sub, path.Join("maps", e.Name(), "map.json")); err == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// HasEmbeddedMap reports whether a map package with name exists in data/files/maps/<name>/map.json.
func HasEmbeddedMap(name string) bool {
	if name == "" || strings.Contains(name, "..") {
		return false
	}
	_, err := fs.Stat(EmbeddedFS(), path.Join("maps", name, "map.json"))
	return err == nil
}

// ListEmbeddedSketches auto-discovers all built-in sketch files under data/files/maps/sketches/*.txt.
func ListEmbeddedSketches() []string {
	sub := EmbeddedFS()
	entries, err := fs.ReadDir(sub, "maps/sketches")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".txt"))
	}
	sort.Strings(names)
	return names
}
