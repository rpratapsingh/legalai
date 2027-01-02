package writer

import "testing"

// Our note on how the documents belong together guides the writer and is never an answer.
func TestOurOwnNoteIsNeverShown(t *testing.T) {
	note := "How they belong together.\nS3 changes S1, S4. On a point where they differ, S3 holds from the day it gives.\n"
	for text, want := range map[string]string{
		"S3 changes S1, S4. On a point where they differ, S3 holds from the day it gives.": "",
		"S3 changes S1, S4. The rent is now Rs. 36,000.":                                   "The rent is now Rs. 36,000.",
		"The rent is Rs. 36,000 since 1 February 2025.":                                    "The rent is Rs. 36,000 since 1 February 2025.",
	} {
		if got := withoutNote(text, note); got != want {
			t.Errorf("%q became %q", text, got)
		}
	}
}
