# 5. The agent gathers; checked code writes and shows

**Decision.** In a task, the model chooses its own steps from a fixed list of tools that only read. It does not write the answer. When it stops, the answer is written from the passages it found, by the same writer and the same checks as a quick answer.

**Why.** Every paragraph a lawyer sees must rest on a stored passage. With one writer there is one place where that is checked. The first plan had the model hand in its answer through a tool. The small local model never did, and wrote loose text instead.

**What the lawyer sees.** Step titles come from our code, made from the real tool call, so they cannot claim work that was not done. The model's own words are shown as notes, marked as not checked, and any sentence that names a case or a citation is left out. Its private reasoning is never shown or logged.

**Tools.** None can change, send, browse or run anything, and none takes a matter or a person from the model. A document that gives the agent orders therefore has nothing to misuse.

**Crashes.** Each model turn and each tool call is one Temporal step, saved in our own database before the next begins. A step that runs twice finds its first result. Temporal holds only IDs.

**Known limits.** When the model's memory is three quarters full, the task stops gathering and answers with what it has. A wrong choice of search words still gives a weak answer, so the steps can be opened and judged.
