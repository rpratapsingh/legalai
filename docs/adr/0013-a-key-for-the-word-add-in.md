# 0013. The Word add-in has a key of its own, and trusts only the document

The panel inside Word puts accepted edits of a contract review into the open document, as tracked changes. Word may hold cookies back from a panel, so it cannot use the normal session.

**The key**
- The panel opens our sign-in in a window of Word's. That window has the normal session, asks for a key and hands it to the panel. Only a page of our own address can do so.
- **The key hangs on that session.** It ends when the person signs out anywhere, is deactivated, or after an hour idle and twelve hours in all. We store only a hash. The panel keeps it in memory and nowhere else.
- **It opens five calls and nothing more:** my matters, their reviews, the edits, writing to the activity log, and deciding about an edit. The list is in `services/core/internal/signin/addin.go`. Everything else answers as if nobody were signed in, also when a cookie comes along.

**The edits**
- The server gives each edit with its whole paragraph as it was reviewed. The panel makes an edit only when that paragraph is in the document unchanged, apart from other edits of the same review. So a "not" added elsewhere in the sentence stops it.
- **What is already in is read from the document, never remembered.** A person may undo, accept or reject in Word at any time.
- The document is read again before each edit and after it. If it then reads differently from what we expect, the panel says so instead of "done".
- The activity log is written first. Without it nothing is changed.

**Outside scripts.** Word requires its own script to come from Microsoft's servers. The page's policy allows that one address and lets the page send data only to ours.

**What is not proven yet.** All of this was tested against a stand-in for Word, `apps/word-addin/src/standin.ts`. It is strict about the order of calls, but it is not Word. Before anyone relies on the add-in, it must be tried in real Word on Windows, Mac and the web: long documents, tables, numbering, and whether the page's policy lets Word's script load fully.
