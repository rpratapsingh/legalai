-- +goose Up
-- Moving business steps into Go: starting and finishing the record of a model
-- call is now Go, in services/modelgw/internal/modelcalls/record.go, instead of
-- the functions modelgw.start_call and modelgw.finish_call.
--
-- The gateway writes records with no one signed in, so it writes as
-- modelgw_record: a role that logs in as no one and that app_modelgw becomes for
-- one transaction, without gaining its rights otherwise
-- (infra/local/postgres/01-roles.sql). It may add a record and its sources, read
-- a record's ID, model and state, and finish a record that is still running.
-- Nothing else: a finished record never changes, and sources are added only in
-- the transaction that started their record (modelgw.keep_record), so a record
-- never grows later. app_modelgw itself still only reads.
GRANT USAGE ON SCHEMA modelgw TO modelgw_record;
-- The readers' rule needs a signed-in reader, so it is for the gateway's reads only.
ALTER POLICY readers ON modelgw.model_calls TO app_modelgw;
ALTER POLICY readers ON modelgw.model_call_sources TO app_modelgw;

GRANT INSERT (id, firm_id, matter_id, person_id, kind, work, reference, job, provider, model, settings, instructions, tools, json_schema, turns, passages, prompt_sha256),
  SELECT (id, model, outcome),
  UPDATE (model, reply, reply_calls, input_tokens, output_tokens, cached_tokens, ms, attempts, outcome) ON modelgw.model_calls TO modelgw_record;
GRANT INSERT (call_id, ordinal, firm_id, matter_id, label, passage_id, text) ON modelgw.model_call_sources TO modelgw_record;
CREATE POLICY record_start ON modelgw.model_calls FOR INSERT TO modelgw_record WITH CHECK (true);
CREATE POLICY record_read ON modelgw.model_calls FOR SELECT TO modelgw_record USING (true);
CREATE POLICY record_finish ON modelgw.model_calls FOR UPDATE TO modelgw_record USING (outcome = 'running') WITH CHECK (true);
CREATE POLICY record_sources ON modelgw.model_call_sources FOR INSERT TO modelgw_record WITH CHECK (true);

-- Whether this transaction started the record, which is running, of that firm
-- and matter: its xmin is this transaction's ID. It reads the record past the
-- row rules, and says only yes or no.
-- +goose StatementBegin
CREATE FUNCTION modelgw.started_here(p_call uuid, p_firm uuid, p_matter uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, modelgw AS $$
  SELECT EXISTS (SELECT 1 FROM modelgw.model_calls c WHERE c.id = p_call AND c.outcome = 'running' AND c.firm_id = p_firm AND c.matter_id = p_matter
    AND c.xmin::text::bigint = pg_current_xact_id()::text::bigint % 4294967296) $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION modelgw.started_here(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION modelgw.started_here(uuid, uuid, uuid) TO modelgw_record;
-- It runs as the caller, so current_user is the role writing.
-- +goose StatementBegin
CREATE FUNCTION modelgw.keep_record() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, modelgw AS $$
BEGIN
  IF current_user <> 'modelgw_record' THEN RETURN NEW; END IF; -- erasing, migrations and tests
  IF NOT modelgw.started_here(NEW.call_id, NEW.firm_id, NEW.matter_id) THEN
    RAISE EXCEPTION 'a record gets its sources when it starts' USING ERRCODE = '42501';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION modelgw.keep_record() FROM PUBLIC;
CREATE TRIGGER keep_record BEFORE INSERT ON modelgw.model_call_sources FOR EACH ROW EXECUTE FUNCTION modelgw.keep_record();

DROP FUNCTION modelgw.start_call(uuid,uuid,uuid,uuid,text,text,text,text,text,text,jsonb,text,jsonb,text,jsonb,jsonb,text[],text),
  modelgw.finish_call(uuid,text,text,jsonb,bigint,bigint,bigint,bigint,int,text);

-- +goose Down
-- +goose StatementBegin
CREATE FUNCTION modelgw.start_call(p_id uuid, p_firm uuid, p_matter uuid, p_person uuid, p_kind text, p_work text, p_reference text, p_job text,
  p_provider text, p_model text, p_settings jsonb, p_instructions text, p_tools jsonb, p_schema text, p_turns jsonb, p_sources jsonb, p_passages text[], p_sha text) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, modelgw AS $$
  INSERT INTO modelgw.model_calls (id, firm_id, matter_id, person_id, kind, work, reference, job, provider, model, settings, instructions, tools, json_schema, turns, passages, prompt_sha256)
  VALUES (p_id, p_firm, p_matter, p_person, p_kind, p_work, p_reference, p_job, p_provider, p_model, p_settings, p_instructions, p_tools, p_schema, p_turns, p_passages, p_sha);
  INSERT INTO modelgw.model_call_sources (call_id, ordinal, firm_id, matter_id, label, passage_id, text)
  SELECT p_id, n, p_firm, p_matter, s->>'id', nullif(s->>'passageId', ''), coalesce(s->>'text', '')
  FROM jsonb_array_elements(p_sources) WITH ORDINALITY x(s, n);
$$;
-- +goose StatementEnd
-- Ends it once. A call that is over cannot be written again.
-- +goose StatementBegin
CREATE FUNCTION modelgw.finish_call(p_id uuid, p_model text, p_reply text, p_calls jsonb, p_input bigint, p_output bigint, p_cached bigint, p_ms bigint, p_attempts int, p_outcome text) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, modelgw AS $$
  UPDATE modelgw.model_calls SET model = coalesce(nullif(p_model, ''), model), reply = p_reply, reply_calls = p_calls, input_tokens = p_input, output_tokens = p_output,
    cached_tokens = p_cached, ms = p_ms, attempts = p_attempts, outcome = p_outcome
  WHERE id = p_id AND outcome = 'running';
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION modelgw.start_call(uuid,uuid,uuid,uuid,text,text,text,text,text,text,jsonb,text,jsonb,text,jsonb,jsonb,text[],text), modelgw.finish_call(uuid,text,text,jsonb,bigint,bigint,bigint,bigint,int,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION modelgw.start_call(uuid,uuid,uuid,uuid,text,text,text,text,text,text,jsonb,text,jsonb,text,jsonb,jsonb,text[],text), modelgw.finish_call(uuid,text,text,jsonb,bigint,bigint,bigint,bigint,int,text) TO app_modelgw;
DROP TRIGGER keep_record ON modelgw.model_call_sources;
DROP FUNCTION modelgw.keep_record();
DROP FUNCTION modelgw.started_here(uuid, uuid, uuid);
DROP POLICY record_sources ON modelgw.model_call_sources;
DROP POLICY record_finish ON modelgw.model_calls;
DROP POLICY record_read ON modelgw.model_calls;
DROP POLICY record_start ON modelgw.model_calls;
REVOKE ALL ON modelgw.model_call_sources FROM modelgw_record;
REVOKE ALL ON modelgw.model_calls FROM modelgw_record;
ALTER POLICY readers ON modelgw.model_call_sources TO public;
ALTER POLICY readers ON modelgw.model_calls TO public;
REVOKE USAGE ON SCHEMA modelgw FROM modelgw_record;
