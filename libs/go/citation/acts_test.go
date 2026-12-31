package citation

import "testing"

func TestAnActIsNamed(t *testing.T) {
	for _, c := range []struct {
		text, source string
		want         bool
	}{
		{"section 25 of the Indian Penal Code", "Section 25 bars such a confession.", false},
		{"section 25 of the Indian Penal Code", "Section 25 of the Evidence Act bars it.", false},
		{"section 25 of the Evidence Act", "Section 25 of the Indian Evidence Act, 1872", true},
		{"section 302 IPC", "convicted under the Penal Code", true},
		{"section 302 of the Indian Penal Code", "u/s 302 I.P.C.", true},
		{"section 376 IPC", "section 376 of the Ranbir Penal Code", false},
		{"section 161 CrPC", "section 161 of the Code of Criminal Procedure, 1973", true},
		{"section 161 CrPC", "section 161 of the Code", false},
		{"section 80 CPC", "a notice under the Code of Civil Procedure", true},
		{"section 80 CPC", "section 80 Cr.P.C.", false},
		{"section 103 BNS", "section 103 of the BNSS", false},
		{"section 103 BNS", "the Bharatiya Nyaya Sanhita", true},
		{"section 67 of the NDPS Act", "the Narcotic Drugs and Psychotropic Substances Act, 1985", true},
		{"section 3 PMLA", "the Prevention of Money-Laundering Act, 2002", true},
		{"section 138 of the NI Act", "section 138 of the Negotiable Instruments Act, 1881", true},
		{"section 138 of the Negotiable Instruments Act", "section 138 of the N.I. Act", true},
		{"section 138 of the Negotiable Instruments Act", "section 138 of the Act", false},
		{"section 138 of the Negotiable Instruments Act", "section 27 of the Arms Act", false},
		{"section 8 of the RTI Act", "the Right to Information Act, 2005", true},
		{"section 15 of the JJ Act", "the Juvenile Justice (Care and Protection of Children) Act, 2015", true},
		{"section 4 of the Gratuity Act", "THE PAYMENT OF GRATUITY ACT, 1972", true},
		{"section 34 of the Arbitration Act", "the Arbitration and Conciliation Act, 1996", true},
		{"sections 25 to 27 of the Arms Act, 1959", "carrying arms. The Act forbids it.", false},
		{"sections 25 to 27 of the Arms Act, 1959", "under the arms act", true},
		{"the Arms Act, 1959, section 27", "the Limitation Act", false},
		{"section 14 of the Limitation Act and section 27 of the Arms Act", "the Limitation Act", false},
		{"section 14 of the Limitation Act and section 27 of the Arms Act", "the Limitation Act and the Arms Act", true},
		{"section 73 of the Indian Contract Act", "section 73 of the Contract Act", true},
		// These name no Act.
		{"section 25 of the Act", "", true},
		{"section 25 of the said Act", "", true},
		{"section 25 of the Central Act", "", true},
		{"Section 25 bars it. The High Court agreed.", "", true},
		{"Article 21 of the Constitution", "Article 21", true},
	} {
		got := true
		for _, act := range ActsNamed(c.text) {
			got = got && act.NamedIn(c.source)
		}
		if got != c.want {
			t.Errorf("%q by %q: %v (%v)", c.text, c.source, got, ActsNamed(c.text))
		}
	}
}
