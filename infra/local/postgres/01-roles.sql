-- One role and one schema per service. Application roles own nothing and
-- cannot bypass row-level security; only `migrator` changes tables.
CREATE ROLE migrator LOGIN PASSWORD 'local-only' NOSUPERUSER NOBYPASSRLS;
GRANT CREATE ON DATABASE legalai TO migrator;
DO $$
DECLARE s text;
BEGIN
  FOREACH s IN ARRAY ARRAY['core','research','agents','ingest','search','modelgw','corpus','control'] LOOP
    EXECUTE format('CREATE ROLE %I LOGIN PASSWORD %L NOSUPERUSER NOBYPASSRLS', 'app_'||s, 'local-only');
    EXECUTE format('CREATE SCHEMA %I AUTHORIZATION migrator', s);
    EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I', s, 'app_'||s);
  END LOOP;
END $$;
-- Roles that log in as no one, for work no person may do. A service becomes one
-- for a single transaction (SET LOCAL ROLE) and gains nothing from it otherwise.
-- core_usage adds the model gateway's usage reports, with no one signed in.
CREATE ROLE core_usage NOLOGIN NOSUPERUSER NOBYPASSRLS;
GRANT core_usage TO app_core WITH INHERIT FALSE, SET TRUE;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
