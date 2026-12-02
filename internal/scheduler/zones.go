package scheduler

import (
	"archive/zip"
	"io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// zoneDirectories are where the Go runtime looks for the zone database on the
// platforms KilasFlow ships for, after $ZONEINFO. The release image carries
// the first one.
var zoneDirectories = []string{
	"/usr/share/zoneinfo",
	"/usr/share/lib/zoneinfo",
	"/usr/lib/locale/TZ",
	"/etc/zoneinfo",
}

var (
	zonesOnce sync.Once
	zonesList []string
)

// Zones lists the IANA zones this server can read a schedule in: every
// Area/City name in the zone database the process loads zones from, each one
// confirmed with time.LoadLocation, and UTC first.
//
// The list is what a TZ= prefix may name on this instance, so a picker built
// from it cannot offer a zone the scheduler would refuse. A host with no zone
// database (a scratch image without tzdata) answers UTC alone, which is the
// truth there. The database does not change under a running process, so the
// listing is read once.
func Zones() []string {
	zonesOnce.Do(func() { zonesList = readZones(os.Getenv("ZONEINFO"), zoneDirectories) })
	return append([]string(nil), zonesList...)
}

func readZones(override string, directories []string) []string {
	var candidates []string
	sources := directories
	if override != "" {
		sources = append([]string{override}, directories...)
	}
	for _, source := range sources {
		if candidates = zoneNames(source); len(candidates) > 0 {
			break
		}
	}
	zones := []string{"UTC"}
	for _, name := range candidates {
		if _, err := time.LoadLocation(name); err == nil {
			zones = append(zones, name)
		}
	}
	sort.Strings(zones[1:])
	return zones
}

// zoneNames reads the Area/City names out of one zone database, which is a
// directory tree or, for $ZONEINFO, possibly a zip of the same tree.
func zoneNames(source string) []string {
	info, err := os.Stat(source)
	if err != nil {
		return nil
	}
	var names []string
	if !info.IsDir() {
		archive, err := zip.OpenReader(source)
		if err != nil {
			return nil
		}
		defer func() { _ = archive.Close() }()
		for _, file := range archive.File {
			if !file.FileInfo().IsDir() && zoneName(file.Name) {
				names = append(names, file.Name)
			}
		}
		return names
	}
	root := os.DirFS(source)
	_ = fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			// posix/ and right/ repeat the whole tree under another clock.
			if path == "posix" || path == "right" {
				return fs.SkipDir
			}
			return nil
		}
		if zoneName(path) {
			names = append(names, path)
		}
		return nil
	})
	return names
}

// zoneName keeps the Area/City names a person picks from: a capitalised
// region, at least one slash, and none of the database's own bookkeeping
// (Etc/GMT+5 reads backwards, and the tables are not zones).
func zoneName(path string) bool {
	area, city, found := strings.Cut(path, "/")
	if !found || city == "" || area == "Etc" || strings.Contains(path, ".") {
		return false
	}
	return unicode.IsUpper(rune(area[0]))
}
