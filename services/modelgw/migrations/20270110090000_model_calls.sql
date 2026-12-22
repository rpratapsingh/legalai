-- +goose Up
-- One row for each model call made for a matter, with exactly what went to the
-- model and what came back. Nothing here is changed after the call ends, except by
-- erasing. The gateway writes through two functions and cannot touch rows itself.
CREATE TABLE modelgw.model_calls (
  id uuid PRIMARY KEY,
  firm_id uuid NOT NULL,
  matter_id uuid NOT NULL,
  person_id uuid NOT NULL,
  at timestamptz NOT NULL DEFAULT clock_timestamp(),
  kind text NOT NULL CHECK (kind IN ('generate', 'embed')),
  work text NOT NULL DEFAULT '' CHECK (work ~ '^([a-z_]{1,20}:[0-9a-f-]{36}(/[a-z0-9_-]{1,40})?)?$'),
  reference text NOT NULL DEFAULT '' CHECK (reference ~ '^([0-9a-f]{32})?$'),
  job text NOT NULL,
  provider text NOT NULL,
  model text NOT NULL,
  settings jsonb NOT NULL,
  instructions text NOT NULL DEFAULT '',
  tools jsonb NOT NULL DEFAULT '[]',
  json_schema text NOT NULL DEFAULT '',
  turns jsonb NOT NULL DEFAULT '[]',
  passages text[] NOT NULL DEFAULT '{}', -- every passage of a file whose words went into the call
  prompt_sha256 text NOT NULL DEFAULT '',
  reply text NOT NULL DEFAULT '',
  reply_calls jsonb NOT NULL DEFAULT '[]',
  input_tokens bigint NOT NULL DEFAULT 0,
  output_tokens bigint NOT NULL DEFAULT 0,
  cached_tokens bigint NOT NULL DEFAULT 0,
  ms bigint NOT NULL DEFAULT 0,
  attempts int NOT NULL DEFAULT 0,
  outcome text NOT NULL DEFAULT 'running' CHECK (outcome IN ('running', 'ok', 'failed', 'declined', 'cut_short')),
  erased boolean NOT NULL DEFAULT false
);
CREATE INDEX ON modelgw.model_calls (firm_id, matter_id, id DESC);
CREATE INDEX ON modelgw.model_calls (firm_id, matter_id, work, id DESC);
CREATE INDEX ON modelgw.model_calls USING gin (passages);

-- The sources, one row each, so erasing a file can find its words.
CREATE TABLE modelgw.model_call_sources (
  call_id uuid NOT NULL REFERENCES modelgw.model_calls ON DELETE CASCADE,
  ordinal int NOT NULL,
  firm_id uuid NOT NULL,
  matter_id uuid NOT NULL,
  label text NOT NULL,
  passage_id text,
  text text NOT NULL,
  erased boolean NOT NULL DEFAULT false,
  PRIMARY KEY (call_id, ordinal)
);
CREATE INDEX ON modelgw.model_call_sources (firm_id, matter_id, passage_id) WHERE passage_id IS NOT NULL;

-- Only the matter's owners and editors read it, walls included: core.matter_access
-- already leaves out anyone a wall keeps away. A firm admin who is not on the
-- matter sees nothing.
ALTER TABLE modelgw.model_calls ENABLE ROW LEVEL SECURITY;
ALTER TABLE modelgw.model_call_sources ENABLE ROW LEVEL SECURITY;
CREATE POLICY readers ON modelgw.model_calls FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_calls.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_calls.matter_id AND a.role IN ('owner', 'editor')));
CREATE POLICY readers ON modelgw.model_call_sources FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.matter_access a WHERE a.firm_id = model_call_sources.firm_id AND a.person_id = (SELECT core.me()) AND a.matter_id = model_call_sources.matter_id AND a.role IN ('owner', 'editor')));
GRANT SELECT ON modelgw.model_calls, modelgw.model_call_sources TO app_modelgw;

-- Starts the record before the model is asked: no record, no call.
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

-- Erasing follows core.erasing, like every service. A whole matter loses its calls.
-- For one file, its words go from the sources, and so do the conversation and the
-- reply of every call that read it, since they may quote it. The rest stays.
-- p_passages are the file's passages, which search lists for the same deletion.
-- +goose StatementBegin
CREATE FUNCTION modelgw.erase(p_deletion uuid, p_passages text[], p_count_only boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, modelgw AS $$
DECLARE n bigint; e record;
BEGIN
  SELECT * INTO e FROM core.erasing(p_deletion);
  IF NOT FOUND THEN RETURN 0; END IF;
  IF e.file IS NULL THEN
    SELECT count(*) INTO n FROM modelgw.model_calls WHERE firm_id = e.firm AND matter_id = e.matter;
    IF NOT p_count_only THEN DELETE FROM modelgw.model_calls WHERE firm_id = e.firm AND matter_id = e.matter; END IF;
    RETURN n;
  END IF;
  SELECT count(*) INTO n FROM modelgw.model_calls c WHERE c.firm_id = e.firm AND c.matter_id = e.matter AND c.passages && p_passages
    AND (c.reply <> '' OR c.turns <> '[]' OR c.reply_calls <> '[]' OR EXISTS (SELECT 1 FROM modelgw.model_call_sources s WHERE s.call_id = c.id AND s.passage_id = ANY (p_passages) AND s.text <> ''));
  IF NOT p_count_only THEN
    UPDATE modelgw.model_call_sources SET text = '', erased = true WHERE firm_id = e.firm AND matter_id = e.matter AND passage_id = ANY (p_passages) AND text <> '';
    UPDATE modelgw.model_calls SET reply = '', turns = '[]', reply_calls = '[]', erased = true
    WHERE firm_id = e.firm AND matter_id = e.matter AND passages && p_passages AND (reply <> '' OR turns <> '[]' OR reply_calls <> '[]' OR NOT erased);
  END IF;
  RETURN n;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION modelgw.erase(uuid,text[],boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION modelgw.erase(uuid,text[],boolean) TO app_modelgw;

-- +goose Down
DROP FUNCTION modelgw.erase(uuid,text[],boolean), modelgw.finish_call(uuid,text,text,jsonb,bigint,bigint,bigint,bigint,int,text),
  modelgw.start_call(uuid,uuid,uuid,uuid,text,text,text,text,text,text,jsonb,text,jsonb,text,jsonb,jsonb,text[],text);
DROP TABLE modelgw.model_call_sources, modelgw.model_calls;
