# Load test
`make load` signs in as a sample person and asks for what the app loads when a lawyer
opens a matter. It refuses any address except this computer and the test cluster.
`make load MIX=...` does the same for the invented large firm below.

# Large firm test
An invented firm in a database of its own, `legalai_load`, so the firms of `make dev`
are never touched. Nothing in it is real.

```
make load-firm                          once: about 1.5 minutes, 1.1 GB
LOAD_DB=legalai_load REQUESTS_PER_MINUTE=0 make dev
make load MIX=reading                   or working, or admin
make load-report                        the statements that took the time
make load-firm-drop CONFIRM=yes         deletes legalai_load
```

| In the firm | |
|---|---|
| People | 2,000, five of them admins |
| Groups | 150: one of 500 people, ten of 100, the rest of 5 to 40 |
| Clients and matters | 2,000 and 20,000. Client 1 has 300 matters |
| Teams | 3 to 15 people a matter. Twenty partners are on about 1,000 matters each |
| Ethical walls | 294, each cutting off access someone had; 50 legal holds |
| Files | 400,000 records, no bytes. Ten matters have 2,000 files |
| Activity and usage | 2 million entries over a year; 300,000 daily usage totals |

`make load-firm` checks the firm as it makes it: every matter has an owner who can open
it, no admin can open a matter, and access matches a plain count from members, groups
and walls. A walled member sees neither the matter nor its files, but sees the rest.

Postgres keeps statistics for every statement, those inside functions too
(`pg_stat_statements` in `infra/local/compose.yaml`). Each `make load MIX=` starts them
afresh, so `make load-report` covers the last run.

## Results
The same MacBook with an M3 and 16 GB, on mains power, running every service, the
databases and the load tool. Each mix ran three times; the middle run is shown.

**Reading**, 200 different invented people through the gateway:

| | |
|---|---|
| 50 people at once | 853 requests a second, slowest 196 ms |
| 200 people at once | 756 requests a second |
| A partner's list of matters, 1,099 matters | 50 ms |
| A typical lawyer's list, 79 matters | 1.1 ms |
| The list of matters in the database, on average | 10 ms |
| The admin's Usage screen, half within | 118 ms, 32 to 45 ms of it in the database |
| The session check | half a millisecond a request |

**Working**, 20 people each making a matter, adding a colleague, adding a file, taking
it through every step of reading as ingest does, trashing it and bringing it back,
while 50 read:

| | |
|---|---|
| A file job's lookup | 0.8 ms |
| File job steps, half within | 169 to 187 ms |
| Reading meanwhile | 420 requests a second, 19 of 20 within 182 ms |

**Admin changes** while 50 read:

| Change | In the database | Through the gateway |
|---|---|---|
| Someone joins or leaves the 500-person group | | 0.16 s |
| A wall: that group from a client of 300 matters | 20 ms | 237 ms |
| The wall is lifted | 23 ms | 119 ms |
| Reading meanwhile, 19 of 20 within | | 88 ms |
| Rebuilding the access of all 2,000 people | 8.5 s | |

During a wall change some reads fail: all are people of the walled group opening a
matter of the walled client, which is the wall working. Nothing waited on a lock, and
no other request failed under 200 people at once.

### What keeps it fast
- **Row rules are set-based conditions** on `core.matter_access`. A function with its
  owner's rights is never folded into the query, so inside a row rule it would run once
  for every row: a million times for one reading run.
- **The Usage screen adds up first,** finds the admin's walls as two hashed lists, and
  sends 50 people and 50 matters a page, most used first, with the rest as one "more"
  line each, so the shares still add up. People are searched by name or email, matters
  by their name or their client's. A restricted matter is never found by its name.
- **Lookups by ID have an index:** a file by its ID alone, and a person's matters by
  person. Whole-table reads that remain are of small tables inside hash joins.
- **A wall changes only the pairs it reaches,** its people and its matters, in one
  statement. Rebuilding a person writes only the rows that differ.
- **Plain lists use `db.Read`,** which a replica can serve: in core the lists of
  matters, clients, files, folders, people, groups, walls, the trash, deletions,
  matters without an owner and who is on a matter, the activity log and usage; the
  threads list in research and the tables list in agents. Opening anything, the
  session check and every change use the main database.

A replica lags. A list of the whole firm may show, for that moment, a matter someone
was just walled off; that is the most it shows. A list inside a matter first asks the
main database whether the person may open that matter, so a wall closes it at once.
Reading the activity log is itself logged on the main database, and if that fails
nothing is given. `TestALaggingReaderNeverOpensAWalledMatter` runs core against a
reader that has not seen a new wall.

**JIT.** Postgres compiles a query it guesses to be costly (`jit_above_cost`). A usage
query guessed far too costly took 478 ms to compile and 230 to run, so the Usage
report says `SET LOCAL jit = off`. Check this setting on Aurora too.

**What this does not say:** what Aurora on AWS can carry, with its own storage, a
replica and more connections. One Mac runs everything here, so the numbers are low.
What carries over is which statements dominate and how they grow. Search, reading
files and model calls are not in it; they are not Postgres.

# Big matter test
`make test-big` puts an invented matter of 10,000 pages through the whole product, and
kills a service in the middle of each stage. A scripted model finds facts hidden on known
pages, so a cell or finding that is lost, doubled or misplaced shows up.

## Results
The same MacBook, on mains power. 100 files of 100 typed pages.

| Step | Time |
|---|---|
| Reading and indexing 10,000 pages | 23 minutes, 435 pages a minute |
| A table of 300 cells, each a full reading | 54 seconds |
| Looking for problems in all files | 39 seconds |
| Opening the full table | 18 ms |

- Every file was read after two crashes. No cell was lost, doubled or wrong.
- Every answer opened at its own words on the right page.
- Every planted problem was found once, and nothing else was.

**What this does not say:** how good a real model's answers are, or how long they take,
since the scripted one answers at once. Scanned pages take much longer to read.
