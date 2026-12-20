# 7. Every section of the old and new criminal codes has a row; a lawyer confirms it

**Decision.** A table says what each section of the IPC, CrPC and Evidence Act became in the BNS, BNSS and BSA. Every old section has at least one row, even if nothing replaced it, and every new section can be reached or is marked as new. Each row says what kind of change it is, adds a plain note on what changed, and points at the page of both texts. All rows start as drafts. A lawyer confirms or rejects them on the law review screen.

**Kinds.** *Same* means that one section became one section and the person drafting it noticed no change of substance. *Changed* is the same with a note. *Split* means that an old section went to more than one place. *Merged* means that several old sections are now in one, and a note says if something else changed too. *Dropped* and *new* have one side only. `corpus load-codes` refuses the whole file if a section is missing or a kind does not fit the other rows.

**Which code applies.** Each answer carries a rule, because the three changes work differently. For the IPC, the date of the offence decides. For procedure and evidence, it matters what was pending on 1 July 2024. The rules are drafts too.

**A decision belongs to what the row said.** If a row or rule changes later, it has to be reviewed again. A confirmed row cannot disappear from the file until someone rejects it.

**Use.** A search that names a section of one code also looks for its counterpart, in passages that name the other code. The agent can look a section up, but the table is never a source it can cite. Under an answer that names such a section, the app says what it became and whether a lawyer has checked that. It is looked up each time, so an old answer shows today's view.

**Sources.** The texts were read from official copies, listed in `services/corpus/codes/codes.yaml`. The sites restrict copying, so the repository holds section numbers and our own words, and no text from an Act. A lawyer should confirm that this is enough. Ready-made comparison tables were not used.

**Known limits.**
- No lawyer has checked any row, rule or test.
- The old CrPC copy stops before the 2018 amendments. Notes that depend on them say so.
- The new codes are read as enacted in December 2023. Later central and State amendments are missing.
- The drafts and the test set were written by the same hand. A full score shows that they agree, not that they are right.
- A question about a sub-section is answered for the whole section.
- State amendments to the old codes are not mapped, such as section 114B of the Evidence Act in Chhattisgarh.
