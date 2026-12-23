-- An invented firm the size of a large Indian firm, for measuring the database.
-- Everything here is made up. IDs are made from numbers, so a run is repeatable:
-- person 7 is always the same UUID. Triggers are off while rows go in; access is
-- built afterwards, once, and timed on its own.
SET session_replication_role = replica;
SELECT setseed(0.42);

CREATE FUNCTION pg_temp.id(kind text, n int) RETURNS uuid LANGUAGE sql IMMUTABLE AS $$ SELECT md5(kind || n)::uuid $$;

INSERT INTO core.firms (id, name, monthly_tokens) VALUES (pg_temp.id('firm', 1), 'Load Test Firm', 1000000000000);

-- 2,000 people. The first five are admins; none of them is on a matter.
INSERT INTO core.people (id, firm_id, email, name, is_admin)
SELECT pg_temp.id('person', n), pg_temp.id('firm', 1), format('p%s@load.test', lpad(n::text, 4, '0')), format('Person %s', n), n <= 5
FROM generate_series(1, 2000) n;

-- 150 groups: one of 500 people, ten of 100, the rest of 5 to 40.
INSERT INTO core.groups (id, firm_id, name)
SELECT pg_temp.id('group', g), pg_temp.id('firm', 1), format('Group %s', g) FROM generate_series(1, 150) g;
INSERT INTO core.group_members (firm_id, group_id, person_id)
SELECT DISTINCT pg_temp.id('firm', 1), pg_temp.id('group', g), pg_temp.id('person', 6 + floor(random() * 1995)::int)
FROM generate_series(1, 150) g,
     LATERAL generate_series(1, CASE WHEN g = 1 THEN 520 WHEN g <= 11 THEN 105 ELSE 5 + floor(random() * 36)::int END) k;

-- 2,000 clients. Client 1 has 300 matters, for the wall test; the rest share 19,700.
INSERT INTO core.clients (id, firm_id, name, created_by)
SELECT pg_temp.id('client', c), pg_temp.id('firm', 1), format('Client %s', c), pg_temp.id('person', 6) FROM generate_series(1, 2000) c;
INSERT INTO core.matters (id, firm_id, client_id, name, kind, created_at)
SELECT pg_temp.id('matter', m), pg_temp.id('firm', 1),
       pg_temp.id('client', CASE WHEN m <= 300 THEN 1 ELSE 2 + (m % 1999) END),
       format('Matter %s', m), (ARRAY['litigation','due_diligence','contract','advisory'])[1 + m % 4],
       now() - (random() * interval '1000 days')
FROM generate_series(1, 20000) m;

-- Teams of 3 to 15. Person 6 + (m % 1995) owns each; twenty senior people are on
-- about a thousand matters each, as partners are.
INSERT INTO core.matter_members (firm_id, matter_id, person_id, role)
SELECT pg_temp.id('firm', 1), pg_temp.id('matter', m), pg_temp.id('person', 6 + m % 1995), 'owner' FROM generate_series(1, 20000) m;
INSERT INTO core.matter_members (firm_id, matter_id, person_id, role)
SELECT DISTINCT ON (m, p) pg_temp.id('firm', 1), pg_temp.id('matter', m), pg_temp.id('person', p), (ARRAY['editor','editor','viewer'])[1 + floor(random() * 3)::int]
FROM (SELECT m, 6 + floor(random() * 1995)::int p FROM generate_series(1, 20000) m, LATERAL generate_series(1, 2 + floor(random() * 13)::int) k) x
WHERE p <> 6 + m % 1995
ON CONFLICT DO NOTHING;
INSERT INTO core.matter_members (firm_id, matter_id, person_id, role)
SELECT pg_temp.id('firm', 1), pg_temp.id('matter', m), pg_temp.id('person', p), 'editor'
FROM generate_series(6, 25) p, generate_series(1, 20000) m WHERE random() < 0.05
ON CONFLICT DO NOTHING;

-- One matter in ten is shared with a group; the 500-person group with fifty matters.
INSERT INTO core.matter_groups (firm_id, matter_id, group_id, role)
SELECT pg_temp.id('firm', 1), pg_temp.id('matter', m), pg_temp.id('group', 2 + floor(random() * 149)::int), 'viewer'
FROM generate_series(1, 20000) m WHERE random() < 0.1
ON CONFLICT DO NOTHING;
INSERT INTO core.matter_groups (firm_id, matter_id, group_id, role)
SELECT pg_temp.id('firm', 1), pg_temp.id('matter', m), pg_temp.id('group', 1), 'viewer' FROM generate_series(1001, 1050) m
ON CONFLICT DO NOTHING;

-- 300 walls, each against access someone really had: 240 people kept from a
-- matter they are on, 50 from the client of one of their matters, and 10 groups
-- from a matter they were given.
INSERT INTO core.ethical_walls (firm_id, person_id, matter_id, reason, created_by)
SELECT * FROM (SELECT pg_temp.id('firm', 1), pg_temp.id('person', 100 + w) p,
       (SELECT mm.matter_id FROM core.matter_members mm WHERE mm.person_id = pg_temp.id('person', 100 + w) AND mm.role <> 'owner' ORDER BY mm.matter_id LIMIT 1) t,
       'invented conflict', pg_temp.id('person', 1)
FROM generate_series(1, 240) w) x WHERE t IS NOT NULL;
INSERT INTO core.ethical_walls (firm_id, person_id, client_id, reason, created_by)
SELECT * FROM (SELECT pg_temp.id('firm', 1), pg_temp.id('person', 400 + w) p,
       (SELECT m.client_id FROM core.matter_members mm JOIN core.matters m ON m.id = mm.matter_id
        WHERE mm.person_id = pg_temp.id('person', 400 + w) AND mm.role <> 'owner' ORDER BY m.id LIMIT 1) t,
       'invented conflict', pg_temp.id('person', 1)
FROM generate_series(1, 50) w) x WHERE t IS NOT NULL;
INSERT INTO core.ethical_walls (firm_id, group_id, matter_id, reason, created_by)
SELECT pg_temp.id('firm', 1), g.group_id, g.matter_id, 'invented conflict', pg_temp.id('person', 1)
FROM (SELECT DISTINCT ON (group_id) group_id, matter_id FROM core.matter_groups WHERE group_id <> pg_temp.id('group', 1) ORDER BY group_id, matter_id LIMIT 10) g;

-- 50 legal holds on matters.
INSERT INTO core.legal_holds (id, firm_id, matter_id, name, client, reason, placed_by)
SELECT pg_temp.id('hold', h), pg_temp.id('firm', 1), pg_temp.id('matter', 300 + h * 7), format('Matter %s', 300 + h * 7), 'a client', 'an invented order', pg_temp.id('person', 1)
FROM generate_series(1, 50) h;

-- 400,000 files: ten matters of 2,000, the rest about 19 each. Mostly ready; some
-- failed, waiting for a password, or copies. No bytes are stored anywhere.
INSERT INTO core.files (id, firm_id, matter_id, name, bytes, status, problem, pages, uploaded_by, created_at, fingerprint)
SELECT pg_temp.id('file', f), pg_temp.id('firm', 1), pg_temp.id('matter', mt), format('file %s.pdf', f), 1000 + floor(random() * 5000000)::int,
       s, CASE WHEN s = 'failed' THEN 'This file is damaged and can''t be opened.' ELSE '' END,
       CASE WHEN s = 'ready' THEN 1 + floor(random() * 80)::int ELSE 0 END,
       pg_temp.id('person', 6 + mt % 1995), now() - (random() * interval '900 days'),
       decode(md5('a' || f) || md5('b' || f), 'hex')
FROM (SELECT f, CASE WHEN f <= 20000 THEN 1 + (f - 1) / 2000 ELSE 11 + (f % 19990) END mt,
             CASE WHEN f % 100 = 0 THEN 'failed' WHEN f % 250 = 1 THEN 'needs_password' ELSE 'ready' END s
      FROM generate_series(1, 400000) f) x;
-- 2,000 files in the trash, which every list leaves out.
INSERT INTO core.deletions (firm_id, matter_id, client_id, file_id, matter, client, state, asked_by, erase_after)
SELECT pg_temp.id('firm', 1), d.matter_id, m.client_id, d.id, m.name, 'a client', 'trash', d.uploaded_by, now() + interval '20 days'
FROM core.files d JOIN core.matters m ON m.firm_id = d.firm_id AND m.id = d.matter_id
WHERE d.firm_id = pg_temp.id('firm', 1) AND d.status = 'ready' AND random() < 0.005 LIMIT 2000;

-- Two million entries over a year, of what lawyers do most.
INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail, at)
SELECT pg_temp.id('firm', 1), pg_temp.id('person', 6 + floor(random() * 1995)::int), pg_temp.id('matter', 1 + floor(random() * 20000)::int),
       (ARRAY['question.asked','file.opened','source.opened','file.added','files.searched','file.saved'])[1 + floor(random() * 6)::int],
       '{}', now() - (random() * interval '365 days')
FROM generate_series(1, 2000000);

-- A year of model use, as daily totals.
INSERT INTO core.usage (day, firm_id, matter_id, person_id, job, model, calls, input_tokens, output_tokens, cached_tokens)
SELECT DISTINCT ON (1, 3, 4, 5) (now() - (floor(random() * 365) * interval '1 day'))::date, pg_temp.id('firm', 1),
       pg_temp.id('matter', 1 + floor(random() * 20000)::int), pg_temp.id('person', 6 + floor(random() * 1995)::int),
       (ARRAY['answer','check','agent','table'])[1 + floor(random() * 4)::int], 'local', 1 + floor(random() * 20)::int,
       floor(random() * 200000)::int, floor(random() * 20000)::int, floor(random() * 100000)::int
FROM generate_series(1, 300000)
ON CONFLICT DO NOTHING;

-- What the matter tabs list: a thread in every matter, a table in one of four.
INSERT INTO research.threads (id, firm_id, matter_id, title, created_by)
SELECT pg_temp.id('thread', m), pg_temp.id('firm', 1), pg_temp.id('matter', m), format('Thread %s', m), pg_temp.id('person', 6 + m % 1995)
FROM generate_series(1, 20000) m;
INSERT INTO agents.tables (id, firm_id, matter_id, title, recipe_version, started_by)
SELECT pg_temp.id('table', m), pg_temp.id('firm', 1), pg_temp.id('matter', m), format('Table %s', m), 1, pg_temp.id('person', 6 + m % 1995)
FROM generate_series(1, 20000, 4) m;

SET session_replication_role = origin;
