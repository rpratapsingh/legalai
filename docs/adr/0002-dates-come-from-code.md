# 2. Code finds dates; the model only sorts them

**Decision.** The chronology finds dates with plain code and shows the exact sentence from the document. The model chooses one of three kinds for each date. It cannot add, change or remove one.

**Why.** An invented or missing date in a chronology can cost a client their case. Code finds the same dates every time, and each one opens at its source. If the model fails or is wrong, the date is still listed.

**Time limits.** Phrases such as "within fifteen days of receipt" are found by code too, in English and Hindi. They are stored in `agents.time_limits`, apart from the dates, so a date we worked out is never read as one written in the file. We work out an end date only when the same passage leaves no doubt about the day it runs from. Otherwise we show the words and the lawyer types that day. "Receipt of the notice dated 14 March" does not give the day of receipt, so it waits for the lawyer.

**How we count.** Calendar days, and the first day is left out. A limit in months ends on the same day of the month, or on the month's last day if there is no such day. Holidays and court rules are not considered, and the screen says so. Hours, working days, clear days and unclear lengths are shown but never counted. A lawyer confirms an end date by sending back the date they saw. A new starting date opens the review again.

**Known limits.** These are not found: dates written in words, "in fifteen days" and "पंद्रह दिन में" without a word such as "within", dates in Indian calendars such as Saka or Vikram, and Hindi typed in English letters. The assistant does not see time limits yet. No lawyer has measured how many are missed, so the screen must never suggest that the list is complete.
