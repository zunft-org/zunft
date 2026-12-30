-- +goose Up

-- A run's proposal about its case. Agents only propose; a person decides. A proposal says the
-- case is not needed any more (action 'stop'): its runs may ask that when they find the work
-- already done or superseded. Accepting closes the case with the agent's reason; rejecting is
-- remembered, and the case's runs are told of it so they don't propose the same again.
CREATE TABLE case_proposals (
	id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	case_id     uuid NOT NULL REFERENCES cases (id) ON DELETE CASCADE,
	run_id      uuid NOT NULL REFERENCES runs (id),
	role        text NOT NULL,
	action      text NOT NULL CHECK (action IN ('stop')),
	reason      text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 800),
	status      text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'rejected')),
	decided_by  uuid REFERENCES users (id),
	decided_at  timestamptz,
	-- The person's note on a rejection, told to the case's later runs.
	decision    text NOT NULL DEFAULT '',
	created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX case_proposals_case_idx ON case_proposals (case_id, created_at);
-- One open proposal per case: a second one would only ask the same person twice (D118's lesson).
CREATE UNIQUE INDEX case_proposals_one_open_idx ON case_proposals (case_id) WHERE status = 'proposed';
CREATE TRIGGER case_proposals_notify AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON case_proposals
	FOR EACH STATEMENT EXECUTE FUNCTION zunft_notify_change();

-- +goose Down
DROP TABLE case_proposals;
