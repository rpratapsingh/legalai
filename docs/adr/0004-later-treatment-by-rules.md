# 4. Plain rules find later treatment; a lawyer confirms it

**Decision.** Code reads every judgment sentence by sentence and records what it says about older ones: overruled, doubted, distinguished, followed and so on. Each record keeps the exact sentence and where it is. Nothing negative is stated as fact until a lawyer confirms it. Until then it is shown as "possibly overruled, not yet reviewed".

**Matching.** The court's own records know a judgment only by its SCR and INSC numbers, and judges mostly cite SCC and AIR. So the first pass matches references by party names and date, and learns which SCC or AIR number belongs to which judgment. The second pass uses those numbers. When two judgments fit equally well, neither is linked.

**Looked up live.** Treatment is never stored with an answer. An old thread shows what is known today. If the lookup fails, the screen says that treatment was not checked. It never shows that as a clean result.

**Why not a model first.** A rule gives the same result every time and points at its words. The small local model cannot be trusted with this. Once Claude is available, it can sort the sentences the rules are unsure about, measured against the same test set.

**How good it is.** On 20 December 2026 it read 37,020 judgments. It found 20 of the 22 well-known overrulings it could be tested on, 18 with the right later judgment, and raised no false alarm on 12 leading cases. In a random sample with one finding for each judgment, 47 of 60 read correctly. An engineer judged these, not a lawyer. Run `corpus score-treatment` after any change to the rules.

**Known limits.** It misses a case set aside without the usual words, as when a court says that earlier directions "cannot be upheld". Only Supreme Court judgments are read, so a reversal of a High Court judgment is not seen. A dissenting judge's words can be taken for the court's. A judgment whose start cannot be found is not read. Names badly damaged by scanning are not matched. "No negative treatment found" therefore never means that a judgment is safe to rely on.
