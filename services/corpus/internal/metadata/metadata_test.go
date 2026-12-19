package metadata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const record = `<button class='btn'><font size='4'> <strong>STATE &amp; ORS.<span class='fst-italic'> versus </span>A. PERSON </strong>- <span class='escrText'>[1989] 1 S.C.R. 1000</span><span class='ncDisplay'>1989 INSC 88</span></font></button><br><strong>Coram : K.N. SINGH<sup style="x" data-tooltip="Author">*</sup>, KULDIP SINGH</strong><br> HEADNOTE EXCERPT<br><strong class='caseDetailsTD' ><span style='color:#212F3D' > Decision Date :</span><font color='green'> 13-03-1989</font><span style='color:#212F3D' > | Case No :</span><font color='green'> CIVIL APPEAL No. 307/1988</font><span style='color:#212F3D' > | Disposal Nature :</span><font color='green'> Appeal(s) allowed</font> <span style='color:#212F3D' > | Bench :</span><font color='green'> 2 Judges</font></strong>`

func wrap(h string) []byte {
	b, _ := json.Marshal(map[string]string{"raw_html": h, "path": "1989_1_1000_1011", "nc_display": "1989INSC88"})
	return b
}

func TestParse(t *testing.T) {
	j, err := Parse(wrap(record))
	if err != nil {
		t.Fatal(err)
	}
	if j.Title != "STATE & ORS. versus A. PERSON" || j.CaseNumber != "CIVIL APPEAL No. 307/1988" || j.Outcome != "Appeal(s) allowed" ||
		j.Author != "K.N. SINGH" || j.BenchSize != 2 || j.Decided.Format("2006-01-02") != "1989-03-13" {
		t.Errorf("wrong details: %+v", j)
	}
	if !reflect.DeepEqual(j.Judges, []string{"K.N. SINGH", "KULDIP SINGH"}) || !reflect.DeepEqual(j.Citations, []string{"INSC:1989:88", "SCR:1989:1:1000"}) {
		t.Errorf("wrong judges or citations: %v %v", j.Judges, j.Citations)
	}
	if strings.Contains(fmt.Sprintf("%+v", j), "HEADNOTE") {
		t.Error("headnote text was kept")
	}
}

func TestUnusableRecords(t *testing.T) {
	for name, raw := range map[string][]byte{"not JSON": []byte("x"), "empty": []byte("{}"), "no date": wrap(strings.ReplaceAll(record, "13-03-1989", "unknown"))} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Reports how the parser does on the downloaded sample, when it is present.
func TestDownloadedSample(t *testing.T) {
	files, _ := filepath.Glob("../../../../data/sc-sample/*.json")
	if len(files) == 0 {
		t.Skip("sample not downloaded")
	}
	var bad, noJudges, noSCR int
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		j, err := Parse(raw)
		if err != nil {
			bad++
			t.Logf("%s: %v", filepath.Base(f), err)
			continue
		}
		if len(j.Judges) == 0 {
			noJudges++
		}
		if len(j.Citations) < 2 {
			noSCR++
			t.Logf("%s: only %v", j.SourceID, j.Citations)
		}
	}
	t.Logf("%d records: %d unusable, %d without judges, %d with one citation", len(files), bad, noJudges, noSCR)
	if bad*50 > len(files) {
		t.Errorf("more than 2%% of records are unusable")
	}
}
