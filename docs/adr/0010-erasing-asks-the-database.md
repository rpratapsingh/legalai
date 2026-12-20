# 10. Erasing asks the database what it may erase

## Why
Thirty days after a matter was deleted, a background job must remove it from four
services, the search index and the file storage. No person is signed in then, and
the one who asked may have left. A job that may erase anything would be the most
dangerous thing in the system.

## Decision
- The job carries the ID of a deletion and nothing else: no firm, no matter, no
  identity.
- Each service has one database function that erases. It asks `core.erasing`, which
  answers only while a deletion is approved, due and not under a legal hold. With
  any other ID the function does nothing.
- The job counts first, erases, and counts again. The record is written only when
  every count is zero. Each step can be repeated after a crash.
- A hold and a deletion lock the client and the matter in the same order, so one of
  them always sees the other.

## What follows
- A new table with a `project_id` must be added to its service's erase function. A
  test fails when one is missing.
- When one file is erased, answers already written stay, because they are the
  lawyer's work. Their quotes from the file go, and so do the working notes of every
  task that read it.
- Backups, and space a database or index has not reused yet, can hold erased data
  for a while. Backups expire within 35 days.
- The activity log and the count of model use keep the matter's ID and numbers, with
  no words from it.
- The record keeps the names of the matter and the client, so that the firm can show
  what was erased.
