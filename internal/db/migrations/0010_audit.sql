-- Audit log: action group column and composite indexes for keyset (id) pagination with the
-- panel filters. Existing rows are grouped the same way Record groups new ones: the prefix
-- before the first dot ("auth.login" -> "auth"), or the whole action when there is no dot.
ALTER TABLE audit_log ADD COLUMN action_group TEXT NOT NULL DEFAULT '';
UPDATE audit_log SET action_group = CASE WHEN instr(action, '.') > 0
    THEN substr(action, 1, instr(action, '.') - 1) ELSE action END;
DROP INDEX audit_log_at;
CREATE INDEX audit_log_at_id ON audit_log (at, id);
CREATE INDEX audit_log_action_id ON audit_log (action, id);
CREATE INDEX audit_log_group_id ON audit_log (action_group, id);
CREATE INDEX audit_log_result_id ON audit_log (result, id);
CREATE INDEX audit_log_target_id ON audit_log (target, id);
