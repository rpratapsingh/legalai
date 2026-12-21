# 0012. Edits come back as Word's own tracked changes

A lawyer accepts each edit, and our own code writes it into a copy of the Word file. The original never changes. The model only proposes words; it never sees or writes the file's XML.

- **An edit is spliced into the bytes of the document.** We do not read a file into a model of our own and write it out again, because whatever we did not understand would be lost. Parts that are not edited keep even their packed bytes.
- **An edit names a paragraph and the exact old words.** It is refused when they are not there exactly once, when edits overlap, or when the paragraph already holds someone's tracked changes. It is also refused inside links, cross-references, locked form fields and hidden text, across a picture or a note, and where it would cut a Hindi letter apart. The other edits go on, and the answer says which were refused and why.
- **Every copy is checked before it leaves.** The engine reads it again: refusing every change must give the old text, and accepting every change must give the new one. If not, there is no copy.
- **Only the new words are marked.** When the old and the new words share their first or last words, those are left alone and keep their look.
- **A file is hostile until shown otherwise.** `ingest` opens it in a child process with limits on time and memory, as it does for locked PDFs. No link, template, macro or embedded object is followed or added. What the file already holds is copied unopened.
- **The copy goes to quarantine, like an upload.** The caller then starts the reading of the new document, which scans it. Until then nobody can open it. This is why `ingest` may now write to quarantine.

- **The reasons stay out unless a lawyer asks for them.** As comments they would show the firm's position to whoever gets the file.
- **New clauses go in together, after the last numbered paragraph.** That is before the signatures. The screen says where, because only a lawyer knows where they belong.
- **`agents` sends only edits that its database says were accepted.** `core` finds the paragraph for each one, adds the copy to the matter and starts its reading. An edit that cannot be made is named with the reason.

What a reader does not get: pictures, formulas and symbols leave nothing in the text. An edit breaks a digital signature in the copy; the original keeps it.

No library was added.
