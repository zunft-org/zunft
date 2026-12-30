-- +goose Up

-- A design that revises the case's earlier plan (D148): a rescope proposal's "Ask the Architect"
-- starts it, and approving it reconciles the case — the old plan's unfinished tickets are
-- cancelled, and the revision's start. A revision isn't a plan of its own: it doesn't count
-- toward how many designs the case may have.
ALTER TABLE designs ADD COLUMN revises uuid REFERENCES designs (id);
CREATE INDEX designs_revises_idx ON designs (revises) WHERE revises IS NOT NULL;

-- What place a ticket of a plan holds: the design whose plan started it (which a revision
-- revises), and when and why a revised plan cancelled it. A cancelled ticket is done, and never
-- holds the case up.
ALTER TABLE work_items ADD COLUMN design_id uuid REFERENCES designs (id);
ALTER TABLE work_items ADD COLUMN cancelled_at timestamptz;
ALTER TABLE work_items ADD COLUMN cancelled_reason text NOT NULL DEFAULT '';

-- A run's proposal doesn't only stop a case: it can ask to change its plan instead.
ALTER TABLE case_proposals DROP CONSTRAINT case_proposals_action_check;
ALTER TABLE case_proposals ADD CONSTRAINT case_proposals_action_check CHECK (action IN ('stop', 'rescope'));

-- +goose Down
ALTER TABLE case_proposals DROP CONSTRAINT case_proposals_action_check;
ALTER TABLE case_proposals ADD CONSTRAINT case_proposals_action_check CHECK (action IN ('stop'));
ALTER TABLE work_items DROP COLUMN cancelled_reason;
ALTER TABLE work_items DROP COLUMN cancelled_at;
ALTER TABLE work_items DROP COLUMN design_id;
DROP INDEX designs_revises_idx;
ALTER TABLE designs DROP COLUMN revises;
