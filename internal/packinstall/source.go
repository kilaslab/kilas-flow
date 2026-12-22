package packinstall

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/nodepack"
)

// What one pack may weigh. The loader reads whole files into memory at every
// boot, so a limit here is a limit on what a pack costs each process. They are
// far above what a real pack needs: the largest manifest this repository ships
// is under 100 KiB, and a guest built with the standard Go toolchain is a few
// MiB.
const (
	MaxManifestBytes = 8 << 20
	MaxModuleBytes   = 64 << 20
	MaxDocumentBytes = 1 << 20
	// MaxSourceEntries bounds the listing, so pointing the command at the
	// wrong directory answers instead of reading it all.
	MaxSourceEntries = 1000
	// maxChecksumBytes is generous for one line of `sha256sum` output.
	maxChecksumBytes = 4 << 10
)

// namePattern is what a pack may be installed as. The name becomes one
// directory, so there is no separator, no leading dot and no "..".
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// documentPattern is the files that travel with a pack although no server
// reads them: what it is, and the licence it is under.
var documentPattern = regexp.MustCompile(`(?i)^(readme|changelog|licen[cs]e|copying|notice)([._-][a-z0-9._-]*)?$`)

// file is one file as it was read, once.
type file struct {
	name    string
	content []byte
}

// source is a pack directory as it was read.
type source struct {
	manifest []byte
	pack     *nodepack.Pack
	module   *file
	// checksum is the pack.sha256 beside the manifest, or nil without one.
	checksum  []byte
	documents []file
	// skipped are the entries of the directory that are not installed.
	skipped []string
}

// remoteSource is a source that names somewhere else: a URL in any scheme, or
// the scp-like form git takes.
var remoteSource = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://|[A-Za-z0-9_.-]+@[A-Za-z0-9.-]+:)`)

// CheckLocal refuses a source that is an address rather than a directory.
func CheckLocal(source string) error {
	if remoteSource.MatchString(source) {
		return refuse(KindUsage, "%s is not a directory on this machine: a pack is installed from a local directory only, "+
			"and nothing is downloaded. Fetch it yourself, read it, and name the directory", source)
	}

	return nil
}

// readSource reads what an install copies out of dir, each file once.
//
// It opens dir itself, following a link the operator named, and nothing inside
// it that is not a regular file.
func readSource(dir string) (*source, error) {
	if err := CheckLocal(dir); err != nil {
		return nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, refuse(KindUsage, "cannot read %s: %v", dir, err)
	}
	if !info.IsDir() {
		return nil, refuse(KindUsage, "%s is not a directory: name the directory that holds the pack's %s", dir, nodepack.ManifestName)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, refuse(KindUsage, "cannot read %s: %v", dir, err)
	}
	defer root.Close()

	entries, err := listEntries(root, dir)
	if err != nil {
		return nil, err
	}

	read := &source{}
	if read.manifest, err = readEntry(root, entries, nodepack.ManifestName, MaxManifestBytes); err != nil {
		return nil, err
	}
	if read.manifest == nil {
		return nil, refuse(KindSource, "%s holds no %s, so it is not a pack directory", dir, nodepack.ManifestName)
	}
	if read.checksum, err = readEntry(root, entries, nodepack.ChecksumName, maxChecksumBytes); err != nil {
		return nil, err
	}
	if read.pack, err = nodepack.Decode(read.manifest); err != nil {
		return nil, &Error{
			Kind:    KindInvalid,
			Message: fmt.Sprintf("%s is not a manifest this server reads: %v", nodepack.ManifestName, err),
			Issues:  nodepack.ValidateBytes(read.manifest, nodepack.ManifestName),
		}
	}
	wanted := map[string]bool{nodepack.ManifestName: true, nodepack.ChecksumName: true}
	if read.pack.Module != nil {
		// The name is looked up among the directory's own entries, so a path
		// in it, absolute or climbing, names nothing.
		name := read.pack.Module.File
		if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || wanted[name] {
			return nil, refuse(KindSource, "the manifest names module %q: a module is one file beside %s, named without a path", name, nodepack.ManifestName)
		}
		content, err := readEntry(root, entries, name, MaxModuleBytes)
		if err != nil {
			return nil, err
		}
		if content == nil {
			return nil, refuse(KindSource, "the manifest names module %q, which is not in %s", name, dir)
		}
		read.module = &file{name: name, content: content}
		wanted[name] = true
	}
	for name, entry := range entries {
		switch {
		case wanted[name]:
		case entry.Mode().IsRegular() && documentPattern.MatchString(name):
			content, err := readEntry(root, entries, name, MaxDocumentBytes)
			if err != nil {
				return nil, err
			}
			read.documents = append(read.documents, file{name: name, content: content})
		case entry.IsDir():
			read.skipped = append(read.skipped, name+"/")
		default:
			read.skipped = append(read.skipped, name)
		}
	}
	sort.Slice(read.documents, func(i, j int) bool { return read.documents[i].name < read.documents[j].name })
	sort.Strings(read.skipped)

	return read, nil
}

// listEntries is the directory's own entries by name, without following any.
//
// A symbolic link, socket, pipe or device refuses the whole source, wherever it
// points and whether or not the loader would have read it: a pack is plain
// files, and a directory that holds something else is not what its author
// shipped.
func listEntries(root *os.Root, dir string) (map[string]os.FileInfo, error) {
	opened, err := root.Open(".")
	if err != nil {
		return nil, refuse(KindFailed, "cannot list %s: %v", dir, err)
	}
	defer opened.Close()

	names, err := opened.Readdirnames(MaxSourceEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, refuse(KindFailed, "cannot list %s: %v", dir, err)
	}
	if len(names) > MaxSourceEntries {
		return nil, refuse(KindSource, "%s holds more than %d entries, so it is not a pack directory", dir, MaxSourceEntries)
	}
	sort.Strings(names)
	entries := make(map[string]os.FileInfo, len(names))
	for _, name := range names {
		info, err := root.Lstat(name)
		if err != nil {
			return nil, refuse(KindFailed, "cannot read %s: %v", filepath.Join(dir, name), err)
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil, refuse(KindSource, "%s is a %s: a pack directory holds regular files only", filepath.Join(dir, name), describeMode(info.Mode()))
		}
		entries[name] = info
	}

	return entries, nil
}

func describeMode(mode os.FileMode) string {
	switch {
	case mode&os.ModeSymlink != 0:
		return "symbolic link"
	case mode&os.ModeNamedPipe != 0:
		return "named pipe"
	case mode&os.ModeSocket != 0:
		return "socket"
	default:
		return "special file"
	}
}

// readEntry reads one listed file whole, or answers nil for a name the
// directory does not hold.
//
// The file that is open has to be the one that was listed: a name swapped for a
// symbolic link between the two is refused rather than followed.
func readEntry(root *os.Root, entries map[string]os.FileInfo, name string, limit int64) ([]byte, error) {
	listed, present := entries[name]
	if !present {
		return nil, nil
	}
	if !listed.Mode().IsRegular() {
		return nil, refuse(KindSource, "%s is a directory, not a file", name)
	}
	// Non-blocking, so a name swapped for a pipe is refused below and does not
	// wait for a writer here.
	opened, err := root.OpenFile(name, os.O_RDONLY|openNonBlocking, 0)
	if err != nil {
		return nil, refuse(KindSource, "cannot read %s: %v", name, err)
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil {
		return nil, refuse(KindSource, "cannot read %s: %v", name, err)
	}
	if !os.SameFile(listed, info) {
		return nil, refuse(KindSource, "%s changed while it was being read; run the install again", name)
	}
	content, err := io.ReadAll(io.LimitReader(opened, limit+1))
	if err != nil {
		return nil, refuse(KindSource, "cannot read %s: %v", name, err)
	}
	if int64(len(content)) > limit {
		return nil, refuse(KindSource, "%s is larger than the %d bytes an install accepts for it", name, limit)
	}

	return content, nil
}
