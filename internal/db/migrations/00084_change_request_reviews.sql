-- +goose Up

-- A reviewer asked for changes on one of Zunft's pull requests (D153): the first "changes
-- requested" review of a head records what was asked, and the Engineer addresses it in a run like
-- the fix of failed checks (D97). The record's run is only ever started and stopped here; the
-- change set it makes goes through the checks and the ack like any other.
CREATE TABLE pull_request_change_requests (
	id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	pull_request_id uuid NOT NULL REFERENCES pull_requests (id) ON DELETE CASCADE,
	-- The head the review was made on, which the fix starts from.
	head_sha        text NOT NULL,
	-- GitHub's review that asked, and who asked it.
	review_id       bigint NOT NULL,
	reviewer        text NOT NULL,
	-- What the review asked: its body, and the comments it made on lines of the diff.
	body            text NOT NULL DEFAULT '',
	comments        jsonb NOT NULL DEFAULT '[]',
	-- The Engineer's run that addresses the review.
	run_id          uuid REFERENCES runs (id),
	-- Why no fix started, e.g. the Engineer is already on the task.
	note            text NOT NULL DEFAULT '',
	created_at      timestamptz NOT NULL DEFAULT now(),
	updated_at      timestamptz NOT NULL DEFAULT now(),
	UNIQUE (pull_request_id, head_sha)
);
CREATE UNIQUE INDEX pull_request_change_requests_run_idx ON pull_request_change_requests (run_id) WHERE run_id IS NOT NULL;
CREATE TRIGGER pull_request_change_requests_notify AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON pull_request_change_requests
	FOR EACH STATEMENT EXECUTE FUNCTION zunft_notify_change();

-- The id of the one comment that tells a reviewer Zunft's Engineer addresses their requested
-- changes (D153); 0 for none.
ALTER TABLE pull_requests ADD COLUMN change_request_notice_comment_id bigint NOT NULL DEFAULT 0;

-- A reviewer's requested changes are a reason an Engineer run starts (D153).
ALTER TABLE runs DROP CONSTRAINT runs_reason_check;
ALTER TABLE runs ADD CONSTRAINT runs_reason_check
	CHECK (reason IN ('start', 'checks', 'conflict', 'dependencies', 'answer', 'revision', 'input', 'moved', 'review'));

-- +goose Down
UPDATE runs SET reason = 'start' WHERE reason = 'review';
ALTER TABLE runs DROP CONSTRAINT runs_reason_check;
ALTER TABLE runs ADD CONSTRAINT runs_reason_check
	CHECK (reason IN ('start', 'checks', 'conflict', 'dependencies', 'answer', 'revision', 'input', 'moved'));
DROP TABLE pull_request_change_requests;
ALTER TABLE pull_requests DROP COLUMN change_request_notice_comment_id;
