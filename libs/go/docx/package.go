package docx

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
)

// pack is an opened file. Parts we do not need are never unpacked.
type pack struct {
	zip   *zip.Reader
	parts map[string]*zip.File // by name in small letters, as Word compares them
	main  string               // the document's own part
	rels  []rel                // what the document's part points to
	read  int
}

// rel is a pointer from one part to another. One that leads out of the file is
// remembered as such and never followed.
type rel struct {
	id, kind, target string
	outside          bool
}

func openPackage(file []byte) (*pack, error) {
	if len(file) > MaxFile {
		return nil, ErrTooBig
	}
	if !bytes.HasPrefix(file, []byte("PK\x03\x04")) {
		return nil, ErrNotWord
	}
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, ErrDamaged
	}
	if len(z.File) > maxParts {
		return nil, ErrTooBig
	}
	archive := &pack{zip: z, parts: map[string]*zip.File{}}
	var packed, unpacked uint64
	for _, f := range z.File {
		name := strings.ToLower(f.Name)
		// Two parts with one name are read differently by different programs, so a
		// scanner could look at one while Word opens the other.
		if archive.parts[name] != nil || name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") || path.Clean(name) != strings.TrimSuffix(name, "/") || strings.HasPrefix(name, "../") {
			return nil, ErrUnsafe
		}
		archive.parts[name] = f
		if f.Method != zip.Store && f.Method != zip.Deflate || f.Flags&1 != 0 {
			return nil, ErrUnsafe
		}
		if f.UncompressedSize64 > maxUnpacked || f.CompressedSize64 > uint64(len(file)) {
			return nil, ErrTooBig
		}
		packed, unpacked = packed+f.CompressedSize64, unpacked+f.UncompressedSize64
	}
	// Parts that share their bytes are how a small file unpacks to an endless one.
	if packed > uint64(len(file)) {
		return nil, ErrUnsafe
	}
	if unpacked > maxUnpacked {
		return nil, ErrTooBig
	}
	top, err := archive.relsOf("")
	if err != nil {
		return nil, err
	}
	for _, r := range top {
		if r.kind == "officeDocument" && !r.outside && archive.parts[strings.ToLower(r.target)] != nil {
			archive.main = archive.parts[strings.ToLower(r.target)].Name
			break
		}
	}
	if archive.main == "" {
		return nil, ErrNotWord
	}
	if archive.rels, err = archive.relsOf(archive.main); err != nil {
		return nil, err
	}
	return archive, nil
}

// get unpacks one part. The size a file declares is never trusted.
func (p *pack) get(name string) ([]byte, error) {
	f := p.parts[strings.ToLower(name)]
	if f == nil {
		return nil, ErrDamaged
	}
	r, err := f.Open()
	if err != nil {
		return nil, ErrDamaged
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxPart+1))
	if p.read += len(b); len(b) > maxPart || p.read > maxRead {
		return nil, ErrTooBig
	}
	if err != nil {
		return nil, ErrDamaged
	}
	return b, nil
}

func (p *pack) relPart(r rel) ([]byte, error) {
	if r.outside {
		return nil, ErrUnsafe
	}
	return p.get(r.target)
}

// relsName is where the pointers of a part are kept.
func relsName(part string) string {
	dir, base := path.Split(part)
	return dir + "_rels/" + base + ".rels"
}

func (p *pack) relsOf(part string) (all []rel, err error) {
	name := relsName(part)
	if p.parts[strings.ToLower(name)] == nil {
		return nil, nil
	}
	raw, err := p.get(name)
	if err != nil {
		return nil, err
	}
	return all, walk(raw, func(e *event) error {
		if e.kind != opens || e.local != "Relationship" {
			return nil
		}
		target := e.attr("Target")
		r := rel{id: e.attr("Id"), kind: path.Base(e.attr("Type")), outside: e.attr("TargetMode") == "External"}
		if strings.HasPrefix(target, "/") {
			r.target = strings.TrimPrefix(path.Clean(target), "/")
		} else {
			r.target = path.Join(path.Dir(part), target)
		}
		all = append(all, r)
		return nil
	})
}

// save copies the file. Parts that are not in changed keep even their packed bytes.
func (p *pack) save(changed map[string][]byte) ([]byte, error) {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	done := map[string]bool{}
	for _, f := range p.zip.File {
		body, ok := changed[f.Name]
		if !ok {
			if err := w.Copy(f); err != nil {
				return nil, ErrDamaged
			}
			continue
		}
		done[f.Name] = true
		to, err := w.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := to.Write(body); err != nil {
			return nil, err
		}
	}
	// There is at most a list of comments and its pointers to add.
	for _, name := range sortedKeys(changed) {
		if done[name] {
			continue
		}
		to, err := w.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := to.Write(changed[name]); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// unused finds a name or an ID that nothing has yet.
func unused(form string, taken func(string) bool) string {
	for n := 1; ; n++ {
		if s := fmt.Sprintf(form, n); !taken(s) {
			return s
		}
	}
}
