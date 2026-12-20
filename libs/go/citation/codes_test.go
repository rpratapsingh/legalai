package citation

import (
	"fmt"
	"testing"
)

func TestCodeSections(t *testing.T) {
	for in, want := range map[string]string{
		"Is section 420 IPC bailable?": "[{IPC 420}]",
		"420 IPC":                      "[{IPC 420}]",
		"IPC 420 and IPC 406":          "[{IPC 420} {IPC 406}]",
		"u/s 302/34 IPC":               "[{IPC 302} {IPC 34}]",
		"Sections 498-A, 406 and 34 of the Indian Penal Code": "[{IPC 498A} {IPC 406} {IPC 34}]",
		"Section 304B of the Penal Code, 1860":                "[{IPC 304B}]",
		"the Indian Penal Code, 1860, section 302":            "[{IPC 302}]",
		"section 318(4) of the BNS":                           "[{BNS 318}]",
		"s. 528 BNSS, earlier section 482 of the Cr.P.C.":     "[{BNSS 528} {CRPC 482}]",
		"section 482 of the Code of Criminal Procedure, 1973": "[{CRPC 482}]",
		"Section 65B of the Evidence Act":                     "[{IEA 65B}]",
		"section 63 of the Bharatiya Sakshya Adhiniyam":       "[{BSA 63}]",
		"Section 302 I.P.C. and section 27 of the Arms Act":   "[{IPC 302}]",
		"section 302 read with section 34 of the IPC":         "[{IPC 302} {IPC 34}]",
		"the IPC applies; section 14 of the Limitation Act":   "[]",
		"He faced 3 IPC offences":                             "[]",
		"on the 5th IPC was amended":                          "[]",
		"section 376 of the Ranbir Penal Code":                "[]",
		"section 138 of the Negotiable Instruments Act":       "[]",
		"The BNS, 2023 replaced the IPC, 1860 on 1 July 2024": "[]",
		"section 420": "[]",
		"":            "[]",
	} {
		if got := fmt.Sprint(CodeSections(in)); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
