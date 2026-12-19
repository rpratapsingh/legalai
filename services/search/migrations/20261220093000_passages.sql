-- +goose Up
CREATE TABLE search.passages (
  id uuid PRIMARY KEY, firm_id uuid NOT NULL, project_id uuid NOT NULL, document_id uuid NOT NULL,
  document_name text NOT NULL, ordinal int NOT NULL, page int NOT NULL, body text NOT NULL);
CREATE INDEX ON search.passages (document_id, ordinal);
ALTER TABLE search.passages ENABLE ROW LEVEL SECURITY;
CREATE POLICY visible ON search.passages FOR SELECT USING (firm_id = (SELECT core.my_firm()) AND EXISTS
  (SELECT 1 FROM core.project_access a WHERE a.firm_id = passages.firm_id AND a.user_id = (SELECT core.me()) AND a.project_id = passages.project_id));
CREATE POLICY add ON search.passages FOR INSERT WITH CHECK (firm_id = (SELECT core.my_firm()) AND core.can_edit(project_id));
GRANT SELECT, INSERT ON search.passages TO app_search;
-- +goose Down
DROP TABLE search.passages;
