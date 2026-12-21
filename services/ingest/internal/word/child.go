package word

import (
	"encoding/binary"
	"errors"
	"io"
	"time"

	"google.golang.org/protobuf/proto"

	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/docx"
)

// ChildArg starts this program as the child that opens one file.
const ChildArg = "word-one"

// maxPage is how much text goes into one answer. With one more paragraph of the
// largest size it stays below the 4 MB that a call can carry.
const maxPage = 2 << 20

// One reads what to do, the request and the file. It writes the answer, and the copy
// if there is one. It prints nothing else, because an error could quote the file.
func One(in io.Reader, out io.Writer) int {
	var head [5]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return broken
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > 16<<20 {
		return broken
	}
	sent := make([]byte, size)
	if _, err := io.ReadFull(in, sent); err != nil {
		return broken
	}
	data, err := io.ReadAll(io.LimitReader(in, docx.MaxFile+1))
	if err != nil {
		return broken
	}
	var answer proto.Message
	var edited []byte
	switch head[0] {
	case readOne:
		var ask pb.ReadParagraphsRequest
		if proto.Unmarshal(sent, &ask) != nil {
			return broken
		}
		all, err := docx.Read(data)
		if err != nil {
			return codeOf(err)
		}
		answer = page(all, int(ask.From))
	case editOne:
		var ask pb.MakeEditedCopyRequest
		if proto.Unmarshal(sent, &ask) != nil {
			return broken
		}
		var edits []docx.Edit
		for _, e := range ask.Edits {
			edits = append(edits, docx.Edit{Paragraph: int(e.Paragraph), Old: e.Old, New: e.New, Comment: e.Comment})
		}
		copied, refused, err := docx.Revise(data, edits, docx.Author{Name: ask.Author, Time: time.Unix(ask.At, 0)})
		if err != nil {
			return codeOf(err)
		}
		reply := &pb.MakeEditedCopyResponse{}
		for _, r := range refused {
			reply.Refused = append(reply.Refused, &pb.WordRefusal{Edit: int32(r.Edit), Reason: pb.WordReason(r.Reason)})
		}
		answer, edited = reply, copied
	default:
		return broken
	}
	b, err := proto.Marshal(answer)
	if err != nil {
		return broken
	}
	for _, part := range [][]byte{binary.BigEndian.AppendUint32(nil, uint32(len(b))), b, edited} {
		if _, err := out.Write(part); err != nil {
			return broken
		}
	}
	return done
}

func codeOf(err error) int {
	switch {
	case errors.Is(err, docx.ErrNotWord):
		return notWord
	case errors.Is(err, docx.ErrTooBig):
		return tooBig
	case errors.Is(err, docx.ErrNoAuthor):
		return broken
	}
	return unreadable
}

// page takes as many paragraphs as fit in one answer.
func page(all []docx.Paragraph, from int) *pb.ReadParagraphsResponse {
	out := &pb.ReadParagraphsResponse{}
	size := 0
	for _, p := range all[min(max(from-1, 0), len(all)):] {
		if size > maxPage {
			out.Next = int32(p.Number)
			break
		}
		size += len(p.Text) + len(p.Label) + 32
		out.Paragraphs = append(out.Paragraphs, &pb.WordParagraph{Number: int32(p.Number), Text: p.Text, Heading: int32(p.Heading), ListLevel: int32(p.ListLevel), Label: p.Label,
			InTable: p.InTable, Changed: p.Changed, Hidden: p.Hidden, Place: pb.WordPlace(p.Place + 1)})
	}
	return out
}
