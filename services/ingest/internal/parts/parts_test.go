package parts

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func run(t *testing.T, kind byte, data []byte) ([]Part, int) {
	t.Helper()
	var out bytes.Buffer
	code := One(bytes.NewReader(append([]byte{kind}, data...)), &out)
	if code != Done {
		return nil, code
	}
	found, err := Read(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return found, code
}

func TestAZipGivesEachFileWithItsFolders(t *testing.T) {
	found, _ := run(t, Zip, zipOf(t, map[string]string{
		"Invented papers/02 Letters/claim.pdf": "%PDF-1.7",
		"Invented papers/ledger.xlsx":          "PK",
		"__MACOSX/Invented papers/._claim.pdf": "junk",
		"Invented papers/.DS_Store":            "junk",
		"../../escape.pdf":                     "%PDF-1.7",
		"/rooted.pdf":                          "%PDF-1.7",
		"Invented papers/empty.pdf":            "",
	}))
	got := map[string]string{}
	for _, p := range found {
		got[p.Path+"|"+p.Name] = string(p.Data)
	}
	want := map[string]string{"Invented papers/02 Letters|claim.pdf": "%PDF-1.7", "Invented papers|ledger.xlsx": "PK"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
}

func TestAZipWithTooManyFilesIsRefused(t *testing.T) {
	many := map[string]string{}
	for i := range MostParts + 1 {
		many[strings.Repeat("x", 3)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))+".pdf"] = "%PDF"
	}
	if _, code := run(t, Zip, zipOf(t, many)); code != TooMany {
		t.Errorf("got code %d, want %d", code, TooMany)
	}
}

func TestBrokenInputIsDamagedNotACrash(t *testing.T) {
	for name, in := range map[string][]byte{"no kind": nil, "odd kind": []byte("x"), "half a zip": append([]byte{Zip}, "PK\x03\x04"...), "not a mail": append([]byte{Email}, 0, 1, 2)} {
		if code := One(bytes.NewReader(in), &bytes.Buffer{}); code != Damaged {
			t.Errorf("%s: got %d, want %d", name, code, Damaged)
		}
	}
}

const invented = "From: Meera Example <meera@example.test>\r\n" +
	"To: Invented Seller <seller@example.test>\r\n" +
	"Subject: =?utf-8?q?Flood_certificate?=\r\n" +
	"Date: Mon, 2 Dec 2024 10:00:00 +0530\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n" +
	"--b1\r\nContent-Type: multipart/alternative; boundary=\"b2\"\r\n\r\n" +
	"--b2\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
	"The foundry was shut by the flood from 28 August.=0D=0AA certificate is attached.\r\n" +
	"--b2\r\nContent-Type: text/html\r\n\r\n<p>The foundry was shut</p>\r\n--b2--\r\n" +
	"--b1\r\nContent-Type: application/pdf; name=\"certificate.pdf\"\r\nContent-Disposition: attachment; filename=\"certificate.pdf\"\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0x\r\nLjcgaW52ZW50ZWQ=\r\n--b1--\r\n"

func TestAnEmailGivesItsTextAndEachAttachment(t *testing.T) {
	found, code := run(t, Email, []byte(invented))
	if code != Done || len(found) != 2 {
		t.Fatalf("got %d parts, code %d", len(found), code)
	}
	body, file := found[0], found[1]
	text := string(body.Data)
	if !body.Body || !strings.Contains(text, "Subject: Flood certificate") || !strings.Contains(text, "From: Meera Example") || !strings.Contains(text, "shut by the flood from 28 August.\r\nA certificate") {
		t.Errorf("the e-mail's own text: %q", text)
	}
	if strings.Contains(text, "<p>") {
		t.Error("the HTML copy was used although there is plain text")
	}
	if file.Body || file.Name != "certificate.pdf" || string(file.Data) != "%PDF-1.7 invented" {
		t.Errorf("the attachment: %+v", file)
	}
}

func TestNamesThatClimbOutAreRefused(t *testing.T) {
	for _, name := range []string{"../a.pdf", "a/../../b.pdf", "/etc/passwd", "a\x00b.pdf", ""} {
		if _, _, ok := tidy(name); ok {
			t.Errorf("%q was let through", name)
		}
	}
	if file, folders, ok := tidy(`Box\Letters\claim.pdf`); !ok || file != "claim.pdf" || folders != "Box/Letters" {
		t.Errorf("a Windows path: %q %q %v", file, folders, ok)
	}
}
