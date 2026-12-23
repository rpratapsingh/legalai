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

## 23 December 2026
The same MacBook with an M3 and 16 GB, on mains power, running every service, the
databases and the load tool. Each mix ran three times; the middle run is shown.

**Reading.** 200 different invented people, through the gateway. 15 seconds a level.

```
at the same time    a second      half  19 of 20   slowest   failed
1                          2      11ms     1.55s     1.56s        0
10                       392    11.7ms    55.5ms     2.82s        0
25                       520    40.6ms      83ms     2.47s        0
50                       568    87.2ms   135.3ms     2.43s        0
  list of matters         81   119.6ms     251ms   389.5ms        0
  one matter              81    92.2ms   126.2ms   162.4ms        0
  its files               81      93ms   122.3ms   159.3ms        0
  its activity            81    96.2ms   128.3ms   161.6ms        0
  its threads             81    47.7ms    71.5ms   100.5ms        0
  its tables              81    50.4ms    74.3ms   104.5ms        0
  who am I                81    88.9ms   119.6ms   148.1ms        0
  usage (the admin)        -     2.24s     2.43s     2.43s        0
100                      585   179.6ms   247.2ms     2.22s        0
200                      563   391.5ms   490.6ms     2.38s        0
```

The slow "slowest" column is the admin's Usage screen at every level.

**Working.** 20 people each make a matter, add a colleague, add a file, take it through
every step of reading as ingest does, trash it and bring it back, while 50 read. 30 seconds.

```
                         half  19 of 20   failed
new matter            170.6ms   310.3ms        0
add a colleague       201.7ms   271.7ms        0
add a file            183.3ms   243.9ms        0
file job: fingerprint 329.5ms   399.1ms        0
file job: progress    316.3ms   378.3ms        0
trash a file          140.1ms   200.2ms        0
bring it back         133.3ms   203.4ms        0
reading meanwhile     166.9ms   261.7ms        0
```

**Admin changes** while 50 read.

| Change | Took | Lock waits | Reading, 19 of 20 |
|---|---|---|---|
| Nothing changing | | | 143 ms |
| Someone joins the 500-person group | 0.16 s | 0 | 145 ms |
| They leave it | 0.16 s | 0 | 148 ms |
| A wall: that group from a client of 300 matters | 7.3 s | 0 | 161 ms |
| The wall is lifted | 6.3 s | 0 | 157 ms |

Rebuilding the access of all 2,000 people at once takes 17 seconds.

During each wall change some reads failed. The tool now checks each one: all were
people of the walled group opening a matter of the walled client, which is the wall
working.

### What takes the time, most first
1. **The list of matters, 43 ms each time, the most database time of anything.** The
   clients rule (`visible` on `core.clients`) calls `core.can_see_client` for each row,
   and that checks walls again: a million calls in one reading run, four million wall
   checks inside them. A function with its owner's rights is never folded into the
   query. For a partner on 1,099 matters the list takes 127 ms, and 121 ms of it is this
   check. Access already leaves walled matters out, so the rule can be one set-based
   condition. **Fixed** in `20270113090000_clients_rule.sql`; see below.
2. **The admin's Usage screen, about 2 seconds.** `core.read_usage` checks walls for each
   of 19,000 usage rows, and sends every person and every matter of the month, 14,264
   lines, to one page. **Fixed** in `20270114090000_usage_top.sql`; see below.
3. **Every step of reading a file, 36 ms.** `core.file_job` finds the file by its ID
   alone, while the table's key begins with the firm, so each call reads all 400,000
   files. Ingest calls it at every step of every file. **Fixed** in
   `20270115090000_lookup_indexes.sql`; see below.
4. **Walls and groups change access one person at a time.** `core.refresh_access`
   deletes and writes all of a person's access, about 17 ms each; a wall on a group of
   500 does it 440 times in one transaction, 6 to 8 seconds (4 to 5 with the indexes
   of fix 3). **Fixed** in `20270116090000_access_diff.sql`; see below. Nothing waited on a lock and
   reading slowed by a tenth, so it is slow, not harmful. Updating only the rows of the
   matters concerned would make it a fraction of that.
5. **Every read goes to the main database.** Core's API asks for the writer 36 times
   and the reader never, so a replica would take none of this load. The plain lists can
   use `db.Read`. **Done**; see below.

### After the fixes
**1. The clients rule** (same database, old and new rule timed in turn):

| | Before | After |
|---|---|---|
| A partner's list, 1,099 matters | 127 ms | 50 ms |
| A typical lawyer's list, 79 matters | 10 ms | 1.1 ms |
| The list in the database, on average | 43 ms | 10 ms |
| Reading at 50 people: a second | 568 | 792 |
| Reading at 50 people: 19 of 20 within | 135 ms | 84 ms |
| The list of matters through the gateway: 19 of 20 within | 251 ms | 126 ms |
| Reading at 200 people: a second | 563 | 756 |

The Usage screen is now the biggest cost, which is finding 2.

**2. The Usage screen.** It now adds up first, finds the admin's walls as two hashed
lists, and sends 50 people and 50 matters a page, most used first, with what is not on
the page as one "more" line each, so the shares still add up. Each list can be
searched: people by name or email, matters by their name or their client's. A
restricted matter is never found by its name. Restricted and deleted matters keep a
line of their own on the first page. A page or a search takes 32 to 45 ms in the
database.

| | Before | After |
|---|---|---|
| Usage in the database, on average | 1,985 ms | 44 ms |
| Usage through the gateway, half within | 2.24 s | 118 ms |
| Lines sent | 14,264 | 106 |
| Reading at 50 people: a second | 792 | 853 |
| Reading at 50 people: slowest | 2.43 s | 196 ms |

**3. Two indexes** (`20270115090000_lookup_indexes.sql`). The table statistics, reset
and read after each mix, showed two lookups that read a whole table: a file by its ID
alone, and a person's matters by person when access is rebuilt. Both now have an
index, built without stopping writes. Other whole-table reads that remain are of
small tables (people, clients, walls) inside hash joins, which is cheaper than an index.

| | Before | After |
|---|---|---|
| A file job's lookup | 33 ms | 0.8 ms |
| Rebuilding access for all 2,000 people | 16.2 s | 8.5 s |
| File job steps while 50 read, half within | 316 to 330 ms | 169 to 187 ms |
| Reading while 20 work: a second | 295 | 420 |
| Reading while 20 work: 19 of 20 within | 262 ms | 182 ms |
| A wall on the 500-person group | 7.3 s | 4.6 s |
| Lifting it | 6.3 s | 3.8 s |

A partner's own rebuild barely changes, 44 ms to 42: writing their 1,100 rows of
access is most of it, which is finding 4.

**4. Walls change only what they reach** (`20270116090000_access_diff.sql`). A wall
changes access only for its people (the person, or the group's members) and its
matters (the matter, or the client's matters). Its trigger now compares and changes
exactly those pairs in one statement, instead of rebuilding each person in full.
Rebuilding a person also writes only the rows that differ, and checks walls and the
trash as sets, not once a matter. Across the whole load firm the access afterwards is
the same as the old way gives, row for row. Measured with the indexes of fix 3:

| | Before | After |
|---|---|---|
| A wall on the 500-person group, in the database | 1.2 s | 20 ms |
| Lifting it, in the database | 1.0 s | 23 ms |
| The same wall through the gateway, while 50 read | 4.6 s | 237 ms |
| Lifting it through the gateway | 3.8 s | 119 ms |
| Reading at 50 people, 19 of 20 within, while walls change | 161 ms | 88 ms |

**5. Lists from a reader.** Fifteen lists now use `db.Read`, which a replica can
serve: in core the lists of matters, clients, files, folders, people, groups, walls,
the trash, deletions, matters without an owner and who is on a matter, the activity
log and usage; the threads list in research and the tables list in agents. Opening
anything, the session check and every change stay on the main database.

A replica lags. A list of the whole firm may show, for that moment, a matter someone
was just walled off; that is the most it shows. A list inside a matter (its files,
folders, trash, people, threads, tables, activity) first asks the main database
whether the person may open that matter, one lookup by key, so a wall closes every
one of them at once. Reading the activity log is itself logged: the entries come from
the reader and the entry about reading them is written to the main database, and if
that fails nothing is given.

`TestALaggingReaderNeverOpensAWalledMatter` runs core against a writer and a reader
that has not seen a new wall: the list of matters still names the matter, and the
matter, its files, folders, trash, people and a file link all answer not found.
There is no replica on this Mac, so this changes nothing measurable here; on AWS it
lets readers carry the lists.

**A finding on the way: JIT.** Postgres compiles a query it guesses to be costly
(`jit_above_cost`). The first version of this function was guessed at 525,000 and spent
478 ms of 618 compiling before it ran. With the hashed lists the guess falls to 12,000,
and the function also says `SET jit = off`. Check this setting on Aurora too: a
compile that long on a short query is pure waiting.

What held: no request failed under 200 people at once, outside the walls above;
nothing waited on a lock; the matter's files, activity, threads and tables stayed
under 130 ms for 19 requests in 20 at 50 people; the session check costs half a
millisecond a request.

**What this does not say:** what Aurora on AWS can carry, with its own storage, a
replica and more connections. One Mac runs everything here, so the numbers are low.
What carries over is which statements dominate and how they grow. Search, reading
files and model calls are not in it; they are not Postgres.

## 20 December 2026
One MacBook with an M3 and 16 GB, on battery, running every service, the databases and
the load tool itself. One copy of each service, 15 seconds a level, nothing else running.

```
at the same time    a second      half  19 of 20   slowest   failed
1                        204     3.7ms    12.9ms      17ms        0
10                       864     8.7ms    30.6ms    73.2ms        0
25                       897    20.9ms    65.2ms   109.1ms        0
50                       852      58ms    94.5ms   168.7ms        0
  its files              122    60.5ms    85.9ms   110.3ms        0
  its log                122    64.1ms    85.5ms   114.4ms        0
  its tables             121    35.6ms    51.6ms    87.2ms        0
  its threads            121    35.3ms    52.1ms    84.8ms        0
  list of matters        122    86.6ms   115.8ms   168.7ms        0
  one matter             122    65.2ms    87.9ms   101.8ms        0
  who am I               122    58.4ms    80.7ms   111.5ms        0
100                      818   128.2ms     175ms   232.9ms        0
200                      759   288.1ms   364.5ms   421.6ms        0
```

- No request failed at any level.
- It levels off at about 850 requests a second. After that, more people only wait longer.
- The list of matters is the slowest page, so look there first.

**What this does not say:** what production can carry, how fast answers are, or how
uploads behave. It reads only, as one person, and no model is called.

# Big matter test
`make test-big` puts an invented matter of 10,000 pages through the whole product, and
kills a service in the middle of each stage. A scripted model finds facts hidden on known
pages, so a cell or finding that is lost, doubled or misplaced shows up.

## 21 December 2026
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
