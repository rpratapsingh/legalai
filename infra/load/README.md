# Load test
`make load` signs in as a sample person and asks for what the app loads when a lawyer
opens a matter. It refuses any address except this computer and the test cluster.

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
