package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAWebPageIsNotAJudgment(t *testing.T) {
	write := func(text string) (string, int64) {
		f := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return f, int64(len(text))
	}
	page, n := write("<!DOCTYPE html>")
	if whole(page, n, 72_000_000) {
		t.Error("a file of the wrong size was accepted")
	}
	if whole(page, n, 0) {
		t.Error("a web page was accepted as case details")
	}
	if !whole(page, n, n) {
		t.Error("the listed size is right, so the file is as good as the dataset's own")
	}
	if details, n := write(`{"path":"1989_1_1_2"}`); !whole(details, n, 0) {
		t.Error("real case details were refused")
	}
}

func TestTheLargerCopyOfAJudgmentIsKept(t *testing.T) {
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		copies := []object{{"data/pdf/year=1970/english/1971_2_197_391_EN.pdf", 22_072, 1970}, {"data/pdf/year=1971/english/1971_2_197_391_EN.pdf", 72_129_161, 1971}}
		want := map[string]object{}
		for _, i := range order {
			keep(want, copies[i])
		}
		if len(want) != 1 || want["1971_2_197_391"].year != 1971 {
			t.Errorf("kept %+v", want)
		}
	}
}
