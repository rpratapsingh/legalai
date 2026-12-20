package judgment

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sync/errgroup"
)

const headnote = "A PERSON v. B PERSON\nHELD: This summary was written by the reporter, not by the court.\n"

func TestHeadnoteIsNeverReturned(t *testing.T) {
	body := "The appeal is allowed because the notice was served after the period had already expired."
	for name, opening := range map[string]string{
		"usual":           "CIVIL APPELLATE JURISDICTION : Civil Appeal No. 1 of 1980.\nThe Judgment of the Court was delivered by\n",
		"misread letters": "CRIMINAL APPELLATE JURISDICTION: Criminal Appeal No. 2.\nThe Judgment o~ the Conrt was delivered by\n",
		"following order": "The following Order of the Court was delivered:\n",
		"heading":         "CIVIL APPELLATE JURISDICTION: Civil Appeal No. 3.\nJ U D G M E N T\n",
	} {
		got, err := Split([]Page{{1, headnote + opening + body}})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0].Text, "period had already expired") || strings.Contains(got[0].Text, "reporter") {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	if _, err := Split([]Page{{1, headnote + body}}); !errors.Is(err, ErrNoStart) {
		t.Errorf("a file with no clear start must be held back, got %v", err)
	}
	if _, err := Split([]Page{{1, "HELD: summary\nJUDGMENT\n" + body}}); !errors.Is(err, ErrNoStart) {
		t.Errorf("a bare heading could be inside a headnote, got %v", err)
	}
}

func TestHeadnoteMarksMoveTheStart(t *testing.T) {
	early := "CIVIL APPELLATE JURISDICTION: Civil Appeal No. 1.\nThe Judgment of the Court was delivered by\nThe reporter says the appeal fails for want of notice. [175G-H; 176A]\n"
	if _, err := Split([]Page{{1, early + "The court's own words follow but nothing marks where they begin."}}); !errors.Is(err, ErrNoStart) {
		t.Errorf("want the file held back, got %v", err)
	}
	got, err := Split([]Page{{1, early + "The Judgment of the Court was delivered by\nThe court's own words are these and they allow the appeal."}})
	if err != nil || strings.Contains(fmt.Sprint(got), "reporter") {
		t.Errorf("headnote text was kept: %v %v", got, err)
	}
	if got, err := Split([]Page{{1, "The Judgment of the Court was delivered by\nSection 10(29A) and rule (12A) were relied on by the appellant here."}}); err != nil || len(got) != 1 {
		t.Errorf("an ordinary section reference was taken for a headnote mark: %v %v", got, err)
	}
}

func TestPrintedHeaders(t *testing.T) {
	for row, want := range map[string]bool{
		"B.K. NAIK v. COAL INDIA LTD. [SINGH, J.] 1049":                      true,
		"MONSANTO CO. v. CORAMANDAL INDAG [CHINNAPPA REDDY, J.] 123.":        true,
		"[N. L. UNTWALIA AND A. P. SEN, JJ.] B":                              true,
		"1 [S.B. SINHA, J.]":                                                 true,
		"[ALTAMAS KABIR, J.] . tender for the Fourth Container Terminal was": false,
		"as held by my learned brother [SINGH, J.] in the earlier appeal":    false,
		"THE APPEAL IS ALLOWED":                                              false,
	} {
		if got := printedHeader(row); got != want {
			t.Errorf("%q: got %v", row, got)
		}
	}
}

func TestParagraphsPagesAndClutter(t *testing.T) {
	first := "CIVIL APPELLATE JURISDICTION: Civil Appeal No. 1.\nThe Judgment of the Court was delivered by\nSHAH, J.\n1. Leave granted in this special leave petition by the court.\nA\nB\n2. The employer with-\nheld the gratuity payable to the employee for three years."
	second := "126 SUPREME COURT REPORTS [1978] 1 S.C.R.\nC\n[KRISHNA MURARI, J.]\n3. The employee relied on section 4 and on these grounds:\n1. The order was late and gave no reasons at all.\n4. We find that the employer had no power to do so."
	got, err := Split([]Page{{7, first}, {8, second}})
	if err != nil {
		t.Fatal(err)
	}
	var paras []int
	for _, p := range got {
		paras = append(paras, p.Paragraph)
	}
	if fmt.Sprint(paras) != "[1 2 3 4]" && fmt.Sprint(paras) != "[0 1 2 3 4]" {
		t.Fatalf("paragraphs %v", paras)
	}
	all := fmt.Sprint(got)
	if !strings.Contains(all, "withheld the gratuity") {
		t.Error("a word split across lines was not joined")
	}
	if strings.Contains(all, "SUPREME COURT REPORTS") || strings.Contains(all, "MURARI") || strings.Contains(all, " B ") {
		t.Errorf("page clutter was kept: %s", all)
	}
	for _, p := range got {
		if p.Paragraph == 2 && (p.PageFrom != 7 || p.PageTo != 7) || p.Paragraph == 4 && p.PageFrom != 8 {
			t.Errorf("wrong page: %+v", p)
		}
		if p.Paragraph == 3 && !strings.Contains(p.Text, "The order was late") {
			t.Error("a list inside a paragraph was cut off")
		}
	}
}

// Reporters end headnote points with marks such as [Para 8][1014-G-H] or
// [126 A-C]. The court never writes them, so they reveal headnote text.
var reporterMark = regexp.MustCompile(`\[\s*Paras?\s[^\]]{1,40}\]\s*\[|[\[(]\s*\d{2,4}\s?[-–]?\s?[A-H](?:\s?[-–,;]\s?(?:\d{2,4}\s?[-–]?\s?)?[A-H])*\s*[\])]`)

// Measures the splitter on every downloaded judgment, when present.
func TestDownloadedSample(t *testing.T) {
	files, _ := filepath.Glob("../../../../data/sc-text/*.json")
	if len(files) == 0 {
		t.Skip("sample not extracted")
	}
	var held, withParas, passages, header, long int
	var examples, late, leaked []string
	before := 0 // files whose whole text has such marks, to prove the check can see them
	// Files are independent, so they are checked on every core. Only the counting is shared.
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(runtime.GOMAXPROCS(0))
	for _, f := range files {
		g.Go(func() error {
			raw, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			var doc struct{ Pages []Page }
			if err := json.Unmarshal(raw, &doc); err != nil {
				return err
			}
			got, err := Split(doc.Pages)
			mu.Lock()
			defer mu.Unlock()
			for _, p := range doc.Pages {
				if reporterMark.MatchString(p.Text) {
					before++
					break
				}
			}
			if err != nil {
				held++
				if len(examples) < 8 {
					examples = append(examples, filepath.Base(f))
				}
				return nil
			}
			if got[0].PageFrom > 4 && got[0].PageFrom*10 > len(doc.Pages)*7 {
				late = append(late, filepath.Base(f))
			}
			passages += len(got)
			for _, p := range got {
				if m := reporterMark.FindString(p.Text); m != "" {
					leaked = append(leaked, fmt.Sprintf("%s p%d of %d %q", filepath.Base(f), p.PageFrom, len(doc.Pages), m))
					break
				}
			}
			numbered := false
			for _, p := range got {
				numbered = numbered || p.Paragraph > 0
				if strings.Contains(strings.ToUpper(p.Text), "SUPREME COURT REPORTS") {
					header++
				}
				if len([]rune(p.Text)) > 2*limit {
					long++
				}
			}
			if numbered {
				withParas++
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(late)
	sort.Strings(leaked)
	sort.Strings(examples)
	t.Logf("%d files: %d held back %v, %d with paragraph numbers, %d passages, %d still hold a page header, %d too long, start very late in %v",
		len(files), held, examples, withParas, passages, header, long, late)
	t.Logf("headnote marks: in %d files before splitting, in %d after", before, len(leaked))
	for _, l := range leaked[:min(len(leaked), 25)] {
		t.Log("  ", l)
	}
	for _, l := range leaked {
		if strings.Contains(l, "[") {
			t.Error("headnote text got through:", l)
		}
	}
	if held*100 > len(files)*5 {
		t.Error("more than 5% of judgments are held back")
	}
}

func TestThePrintedLineMarksTheStart(t *testing.T) {
	text := "Headnotes\nImpugned order set aside. [Paras 16, 17, 18]\nFrom the Judgment and Order dated 23.08.2023 of the High Court\nJudgment / Order of the Supreme Court\nOrder\n1. The appeal is allowed for the reasons that follow.\n"
	got, err := Split([]Page{{Number: 1, Text: text}})
	if err != nil || len(got) == 0 {
		t.Fatalf("%v %v", got, err)
	}
	for _, p := range got {
		if strings.Contains(p.Text, "Impugned") || strings.Contains(p.Text, "23.08.2023") {
			t.Errorf("the headnote was kept: %q", p.Text)
		}
	}
}
