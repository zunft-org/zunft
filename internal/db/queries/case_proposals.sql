-- A run's proposal about its case: the case is not needed, or its plan is wrong. One open
-- proposal per case (D118). A person accepts (the case closes with the agent's reason) or rejects
-- (the case goes on, and the note is told to its runs).

-- name: InsertCaseProposal :one
INSERT INTO case_proposals (case_id, run_id, role, action, reason)
VALUES (@case_id, @run_id, @role, @action, @reason)
RETURNING *;

-- name: CaseProposalsForCase :many
SELECT * FROM case_proposals WHERE case_id = @case_id ORDER BY created_at;

-- name: OpenProposalsForCase :many
SELECT * FROM case_proposals WHERE case_id = @case_id AND status = 'proposed' ORDER BY created_at;

-- name: GetCaseProposal :one
SELECT * FROM case_proposals WHERE id = @id;

-- name: AcceptedProposalReason :one
SELECT reason FROM case_proposals WHERE id = @id;

-- name: RejectedProposalsForCase :many
-- The case's rejected proposals of the last @days days, so its runs stop proposing the same.
SELECT * FROM case_proposals
WHERE case_id = @case_id AND status = 'rejected' AND decided_at > now() - make_interval(days => @days::integer)
ORDER BY decided_at DESC;

-- name: AcceptCaseProposal :one
UPDATE case_proposals SET status = 'accepted', decided_by = @decided_by, decided_at = now()
WHERE id = @id AND status = 'proposed'
RETURNING *;

-- name: RejectCaseProposal :one
UPDATE case_proposals SET status = 'rejected', decided_by = @decided_by, decided_at = now(), decision = @decision
WHERE id = @id AND status = 'proposed'
RETURNING *;
