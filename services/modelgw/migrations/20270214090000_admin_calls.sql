-- +goose Up
-- Input the provider put into its cache is charged at a price of its own.
ALTER TABLE modelgw.model_calls ADD COLUMN cache_write_tokens bigint NOT NULL DEFAULT 0;
GRANT UPDATE (cache_write_tokens) ON modelgw.model_calls TO modelgw_record;

-- What an admin reads of the model calls: which piece of work, which kind of work, which
-- model, and figures. No column holds a word that went to a model or came back. The
-- price is the one in our settings when the call was made. It is the first model's, so
-- a call that went to the fallback model has no price here. Neither has a call still running,
-- nor one that failed before the provider said what it used.
CREATE VIEW modelgw.admin_calls WITH (security_barrier = true) AS
  SELECT split_part(c.work, '/', 1) AS work, c.job, c.provider, c.model, c.outcome, c.attempts, c.input_tokens, c.output_tokens, c.cached_tokens, c.ms,
    CASE WHEN c.settings ->> 'Model' = c.model AND c.outcome <> 'running' AND c.input_tokens + c.output_tokens > 0
      AND (c.settings ->> 'InputPrice')::numeric > 0 THEN
      ((c.input_tokens - c.cached_tokens - c.cache_write_tokens) * (c.settings ->> 'InputPrice')::numeric + c.cached_tokens * (c.settings ->> 'CachedPrice')::numeric
        + c.cache_write_tokens * (c.settings ->> 'CacheWritePrice')::numeric
        + c.output_tokens * (c.settings ->> 'OutputPrice')::numeric) / 1000000 END AS dollars
  FROM modelgw.model_calls c
  WHERE c.firm_id = (SELECT core.my_firm()) AND (SELECT core.am_admin());
GRANT SELECT ON modelgw.admin_calls TO app_modelgw;
CREATE INDEX model_calls_firm_work_idx ON modelgw.model_calls (firm_id, split_part(work, '/', 1));

-- +goose Down
DROP INDEX modelgw.model_calls_firm_work_idx;
DROP VIEW modelgw.admin_calls;
ALTER TABLE modelgw.model_calls DROP COLUMN cache_write_tokens;
