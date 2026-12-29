// Package parts takes a zip or an e-mail apart, in a child process of its own
// (see package child), so that a hostile one can harm only that process. Each part
// comes back with its name and the folders it sat in; an e-mail also gives its own
// text. Nothing here opens a part: each is checked and read later like an upload.
package parts

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ChildArg starts this program as the child that takes one file apart.
const ChildArg = "parts-one"

// The kinds a child is asked to take apart.
const (
	Zip   byte = 'z'
	Email byte = 'e'
)

// Limits on what one file may hold. The check already refused a zip that unpacks
// to more than a gigabyte, so these only keep one file from filling a matter.
const (
	MostParts = 500
	MostPart  = 200 << 20 // the same as an upload
	MostAll   = 1 << 30
	MaxFile   = 1 << 30
)

// Exit codes of the child.
const (
	Done    = 0
	Damaged = 4
	TooMany = 5
)

// Part is one file that came out, or, with Body set, an e-mail's own text.
type Part struct {
	Name, Path string
	Data       []byte
	Body       bool
}

// One reads the kind and the file, and writes each part. It prints nothing else,
// because an error could quote the file.
func One(in io.Reader, out io.Writer) int {
	var kind [1]byte
	if _, err := io.ReadFull(in, kind[:]); err != nil {
		return Damaged
	}
	data, err := io.ReadAll(io.LimitReader(in, MaxFile+1))
	if err != nil || len(data) > MaxFile {
		return Damaged
	}
	var found []Part
	switch kind[0] {
	case Zip:
		found, err = unzip(data)
	case Email:
		found, err = unmail(data)
	default:
		return Damaged
	}
	if errors.Is(err, errTooMany) {
		return TooMany
	}
	if err != nil {
		return Damaged
	}
	w := bufio.NewWriter(out)
	for _, p := range found {
		write(w, p)
	}
	if w.Flush() != nil {
		return Damaged
	}
	return Done
}

var errTooMany = errors.New("too many parts")

func write(w io.Writer, p Part) {
	flag := byte(0)
	if p.Body {
		flag = 1
	}
	_, _ = w.Write([]byte{flag})
	for _, field := range [][]byte{[]byte(p.Name), []byte(p.Path), p.Data} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(field)))
		_, _ = w.Write(size[:])
		_, _ = w.Write(field)
	}
}

// Read turns what a child wrote back into parts.
func Read(out []byte) ([]Part, error) {
	var found []Part
	r := bytes.NewReader(out)
	for r.Len() > 0 {
		flag, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		var fields [3][]byte
		for i := range fields {
			var size [4]byte
			if _, err := io.ReadFull(r, size[:]); err != nil {
				return nil, err
			}
			n := binary.BigEndian.Uint32(size[:])
			if int64(n) > int64(r.Len()) {
				return nil, errors.New("a part is cut short")
			}
			fields[i] = make([]byte, n)
			if _, err := io.ReadFull(r, fields[i]); err != nil {
				return nil, err
			}
		}
		found = append(found, Part{Name: string(fields[0]), Path: string(fields[1]), Data: fields[2], Body: flag == 1})
	}
	return found, nil
}

// skipped are what computers leave in zips and nobody means to send.
func skipped(name string) bool {
	base := path.Base(name)
	return strings.HasPrefix(name, "__MACOSX/") || strings.Contains(name, "/__MACOSX/") || strings.HasPrefix(base, ".") ||
		strings.EqualFold(base, "Thumbs.db") || strings.EqualFold(base, "desktop.ini")
}

func unzip(data []byte) ([]Part, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var found []Part
	var total int64
	for _, f := range z.File {
		if f.FileInfo().IsDir() || skipped(f.Name) {
			continue
		}
		name, folders, ok := tidy(f.Name)
		if !ok {
			continue
		}
		if len(found) == MostParts {
			return nil, errTooMany
		}
		if f.UncompressedSize64 > MostPart {
			continue // left out, like an upload that is too large
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		got, err := io.ReadAll(io.LimitReader(rc, MostPart+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if len(got) == 0 || len(got) > MostPart {
			continue
		}
		if total += int64(len(got)); total > MostAll {
			return nil, errTooMany
		}
		found = append(found, Part{Name: name, Path: folders, Data: got})
	}
	return found, nil
}

// tidy splits a name inside a zip into a file name and its folders. Names that
// climb out (..) or start at the root are refused; a zip's names are not trusted.
func tidy(name string) (file, folders string, ok bool) {
	name = strings.ReplaceAll(name, "\\", "/")
	if !utf8.ValidString(name) || strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") {
		return "", "", false
	}
	var parts []string
	for _, p := range strings.Split(name, "/") {
		switch strings.TrimSpace(p) {
		case "", ".":
		case "..":
			return "", "", false
		default:
			parts = append(parts, strings.TrimSpace(p))
		}
	}
	if len(parts) == 0 || len(parts) > 20 {
		return "", "", false
	}
	file = parts[len(parts)-1]
	if len(file) > 255 {
		return "", "", false
	}
	return file, strings.Join(parts[:len(parts)-1], "/"), true
}

var tags = regexp.MustCompile(`(?s)<(script|style)\b.*?</(script|style)>|<[^>]*>`)

// unmail gives an e-mail's own text first, with who sent it to whom and when,
// and then each attachment as a part of its own.
func unmail(data []byte) ([]Part, error) {
	message, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var head strings.Builder
	words := new(mime.WordDecoder)
	for _, h := range []string{"From", "To", "Cc", "Date", "Subject"} {
		if v := message.Header.Get(h); v != "" {
			if d, err := words.DecodeHeader(v); err == nil {
				v = d
			}
			head.WriteString(h + ": " + v + "\n")
		}
	}
	var plain, html []string
	var found []Part
	var walk func(header map[string][]string, body io.Reader, depth int) error
	walk = func(header map[string][]string, body io.Reader, depth int) error {
		h := mail.Header(header)
		kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
		if err != nil {
			kind, params = "text/plain", map[string]string{}
		}
		if strings.HasPrefix(kind, "multipart/") && depth < 10 {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
				if err := walk(p.Header, p, depth+1); err != nil {
					return err
				}
			}
		}
		decoded, err := io.ReadAll(io.LimitReader(decode(h.Get("Content-Transfer-Encoding"), body), MostPart+1))
		if err != nil {
			return err
		}
		disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
		name := dparams["filename"]
		if name == "" {
			name = params["name"]
		}
		if d, err := words.DecodeHeader(name); err == nil {
			name = d
		}
		if name != "" || disposition == "attachment" {
			file, _, ok := tidy(name)
			if !ok {
				file = "attachment"
			}
			if len(found) == MostParts {
				return errTooMany
			}
			if len(decoded) > 0 && len(decoded) <= MostPart {
				found = append(found, Part{Name: file, Data: decoded})
			}
			return nil
		}
		switch kind {
		case "text/plain":
			plain = append(plain, string(decoded))
		case "text/html":
			html = append(html, tags.ReplaceAllString(string(decoded), " "))
		}
		return nil
	}
	if err := walk(message.Header, message.Body, 0); err != nil {
		return nil, err
	}
	text := strings.Join(plain, "\n\n")
	if strings.TrimSpace(text) == "" {
		text = strings.Join(html, "\n\n")
	}
	body := Part{Body: true, Data: []byte(strings.TrimSpace(head.String() + "\n" + strings.ToValidUTF8(text, "")))}
	return append([]Part{body}, found...), nil
}

func decode(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &noSpace{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	}
	return r
}

// noSpace drops the line breaks that base64 in mail is wrapped in.
type noSpace struct{ r io.Reader }

func (n *noSpace) Read(p []byte) (int, error) {
	got, err := n.r.Read(p)
	k := 0
	for _, c := range p[:got] {
		if c != '\r' && c != '\n' && c != ' ' && c != '\t' {
			p[k] = c
			k++
		}
	}
	if k == 0 && err == nil && got > 0 {
		return n.Read(p)
	}
	return k, err
}
