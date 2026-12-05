package history

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Fuyuumi-asuka/crosslink/internal/mdsync/state"
)

// snapshotNameRe matches <YYYYMMDD-HHMMSS>-<shortsha>.md (7+ hex digits).
var snapshotNameRe = regexp.MustCompile(`(?i)^\d{8}-\d{6}-[0-9a-f]{7,}\.md$`)

type snapshotStore struct {
	Dir       string
	Workspace string
}

type snapFile struct {
	Key  string
	Path string
	Data []byte
}

type snapshot struct {
	Rev     string
	Time    string
	Seq     int
	Message string
	Name    string
	Files   []snapFile
}

func openSnapshot(workspace, dir string) (*snapshotStore, error) {
	return &snapshotStore{Dir: dir, Workspace: workspace}, nil
}

func (s *snapshotStore) blobName(localPath string) string {
	return state.Key(s.Workspace, localPath)
}

func (s *snapshotStore) list() ([]snapshot, error) {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, histErrorf("history: cannot read %s: %v", s.Dir, err)
	}
	var out []snapshot
	for _, e := range ents {
		if e.IsDir() || !snapshotNameRe.MatchString(e.Name()) {
			continue
		}
		sn, err := readSnapshotMeta(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			return nil, err
		}
		sn.Name = e.Name()
		out = append(out, sn)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq != out[j].Seq {
			return out[i].Seq > out[j].Seq // newest first
		}
		return out[i].Time > out[j].Time
	})
	return out, nil
}

func (s *snapshotStore) resolve(rev string) (*snapshot, error) {
	rev = strings.TrimSpace(strings.ToLower(rev))
	if rev == "" {
		return nil, histErrorf("history: revision is empty")
	}
	all, err := s.list()
	if err != nil {
		return nil, err
	}
	var hits []snapshot
	for _, sn := range all {
		id := strings.ToLower(sn.Rev)
		if id == rev || strings.HasPrefix(id, rev) {
			hits = append(hits, sn)
		}
	}
	if len(hits) == 0 {
		return nil, histErrorf("history: revision %q was not found; run mdsync log to list revisions", rev)
	}
	if len(hits) > 1 && !exactRev(hits, rev) {
		return nil, histErrorf("history: revision %q is ambiguous; run mdsync log to list revisions", rev)
	}
	if len(hits) > 1 {
		for i := range hits {
			if strings.ToLower(hits[i].Rev) == rev {
				return &hits[i], nil
			}
		}
	}
	return &hits[0], nil
}

func exactRev(hits []snapshot, rev string) bool {
	n := 0
	for _, h := range hits {
		if strings.ToLower(h.Rev) == rev {
			n++
		}
	}
	return n == 1
}

func (s *snapshotStore) Commit(localPath, message string, content []byte) (string, error) {
	all, err := s.list()
	if err != nil {
		return "", err
	}
	var tree []snapFile
	seq := 0
	if len(all) > 0 {
		latest, err := readSnapshot(filepath.Join(s.Dir, all[0].Name))
		if err != nil {
			return "", err
		}
		tree = latest.Files
		seq = all[0].Seq
		// skip empty commit: this path already has the same bytes at Head
		key := s.blobName(localPath)
		for _, f := range tree {
			if f.Key == key && string(f.Data) == string(content) {
				return latest.Rev, nil
			}
		}
	}
	seq++
	key := s.blobName(localPath)
	rel := state.RelPath(s.Workspace, localPath)
	found := false
	for i, f := range tree {
		if f.Key == key {
			tree[i].Data = append([]byte(nil), content...)
			tree[i].Path = rel
			found = true
			break
		}
	}
	if !found {
		tree = append(tree, snapFile{Key: key, Path: rel, Data: append([]byte(nil), content...)})
	}
	ts := state.FormatTS()
	rev := snapshotRev(seq, ts, message, tree)
	name := ts + "-" + rev + ".md"
	sn := snapshot{Rev: rev, Time: ts, Seq: seq, Message: message, Name: name, Files: tree}
	if err := writeSnapshot(filepath.Join(s.Dir, name), sn); err != nil {
		return "", err
	}
	return rev, nil
}

func (s *snapshotStore) Head() (string, error) {
	all, err := s.list()
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return "", nil
	}
	return all[0].Rev, nil
}

func (s *snapshotStore) Log(limit int) (string, error) {
	if limit <= 0 {
		limit = 10
	}
	all, err := s.list()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, sn := range all {
		if i >= limit {
			break
		}
		fmt.Fprintf(&b, "%s %s\n", sn.Rev, sn.Message)
	}
	return b.String(), nil
}

func (s *snapshotStore) Show(rev, localPath string) ([]byte, error) {
	sn, err := s.resolve(rev)
	if err != nil {
		// resolve already returns a not-found Error; Show should use ErrNotExist
		// only when the rev exists but the file does not. If the rev is missing,
		// keep the Error so rollback can report it.
		return nil, err
	}
	full, err := readSnapshot(filepath.Join(s.Dir, sn.Name))
	if err != nil {
		return nil, err
	}
	key := s.blobName(localPath)
	for _, f := range full.Files {
		if f.Key == key {
			return append([]byte(nil), f.Data...), nil
		}
	}
	return nil, os.ErrNotExist
}

func (s *snapshotStore) HasRev(rev string) error {
	_, err := s.resolve(rev)
	return err
}

func (s *snapshotStore) FilesInRev(rev string) ([]string, error) {
	sn, err := s.resolve(rev)
	if err != nil {
		return nil, err
	}
	full, err := readSnapshot(filepath.Join(s.Dir, sn.Name))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range full.Files {
		names = append(names, f.Key)
	}
	return names, nil
}

func snapshotRev(seq int, ts, message string, files []snapFile) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\n%s\n%s\n", seq, ts, message)
	for _, f := range files {
		fmt.Fprintf(h, "%s\n%s\n%d\n", f.Key, f.Path, len(f.Data))
		h.Write(f.Data)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func writeSnapshot(path string, sn snapshot) error {
	var b strings.Builder
	b.WriteString("<!-- mdsync-snapshot-v1\n")
	fmt.Fprintf(&b, "rev: %s\n", sn.Rev)
	fmt.Fprintf(&b, "time: %s\n", sn.Time)
	fmt.Fprintf(&b, "seq: %d\n", sn.Seq)
	fmt.Fprintf(&b, "message: %s\n", strings.ReplaceAll(sn.Message, "\n", " "))
	fmt.Fprintf(&b, "files: %d\n", len(sn.Files))
	b.WriteString("-->\n")
	for _, f := range sn.Files {
		fmt.Fprintf(&b, "file: %s\n", f.Key)
		fmt.Fprintf(&b, "path: %s\n", f.Path)
		fmt.Fprintf(&b, "bytes: %d\n", len(f.Data))
		b.WriteString(string(f.Data))
		if len(f.Data) > 0 && f.Data[len(f.Data)-1] != '\n' {
			// records are still length-prefixed; no extra bytes written
		}
		// After exactly n bytes, a newline is only added if we need a separator
		// for the next header. Include it in a way that is NOT part of bytes.
		// We write a trailing \n after the payload that is not counted in bytes.
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return histErrorf("history: cannot write snapshot %s: %v", filepath.Base(path), err)
	}
	return nil
}

func readSnapshotMeta(path string) (snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return snapshot{}, histErrorf("history: cannot read snapshot %s: %v", filepath.Base(path), err)
	}
	defer f.Close()
	return parseSnapshot(f, false)
}

func readSnapshot(path string) (snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return snapshot{}, histErrorf("history: cannot read snapshot %s: %v", filepath.Base(path), err)
	}
	defer f.Close()
	return parseSnapshot(f, true)
}

func parseSnapshot(r io.Reader, withFiles bool) (snapshot, error) {
	br := bufio.NewReader(r)
	var sn snapshot
	// Expect <!-- mdsync-snapshot-v1
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "mdsync-snapshot-v1") {
		return sn, histErrorf("history: snapshot is missing the mdsync header")
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return sn, histErrorf("history: cannot parse snapshot header: %v", err)
		}
		trim := strings.TrimSpace(line)
		if trim == "-->" || strings.HasPrefix(trim, "-->") {
			break
		}
		key, val, ok := strings.Cut(trim, ":")
		if !ok {
			if err == io.EOF {
				break
			}
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "rev":
			sn.Rev = val
		case "time":
			sn.Time = val
		case "seq":
			sn.Seq, _ = strconv.Atoi(val)
		case "message":
			sn.Message = val
		}
		if err == io.EOF {
			break
		}
	}
	if !withFiles {
		return sn, nil
	}
	for {
		// peek: "file: ..." or EOF
		line, err := br.ReadString('\n')
		if err == io.EOF && strings.TrimSpace(line) == "" {
			break
		}
		if err != nil && err != io.EOF {
			return sn, histErrorf("history: cannot parse snapshot: %v", err)
		}
		trim := strings.TrimSpace(line)
		if trim == "" {
			if err == io.EOF {
				break
			}
			continue
		}
		if !strings.HasPrefix(trim, "file:") {
			if err == io.EOF {
				break
			}
			return sn, histErrorf("history: unexpected snapshot line %q", trim)
		}
		key := strings.TrimSpace(strings.TrimPrefix(trim, "file:"))
		pathLine, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return sn, err
		}
		pathVal := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(pathLine), "path:"))
		bytesLine, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return sn, err
		}
		n, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(bytesLine), "bytes:")))
		data := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(br, data); err != nil {
				return sn, histErrorf("history: snapshot payload truncated: %v", err)
			}
		}
		// consume the separator newline written after the payload
		if b, err := br.ReadByte(); err == nil && b != '\n' {
			// put it back if a next header started without a newline (shouldn't)
			_ = br.UnreadByte()
		} else if err != nil && err != io.EOF {
			return sn, err
		}
		sn.Files = append(sn.Files, snapFile{Key: key, Path: pathVal, Data: data})
		if err == io.EOF {
			break
		}
	}
	return sn, nil
}
