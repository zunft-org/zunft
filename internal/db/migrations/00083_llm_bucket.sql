-- +goose Up

-- The model proxy's token bucket (D150): one row, how many tokens chat calls may still spend
-- now, and when the balance was last refilled. The gate refills it continuously at the
-- configured rate and spends it as calls end; a negative balance is debt from a burst, and no
-- new call starts while the bucket is empty. stalls counts how often a grant was held back
-- because the bucket was empty while a call waited, so the capacity page can show whether the
-- cap is doing anything. Like the gate it shares, one row in Postgres keeps the cap the same
-- across server replicas.
CREATE TABLE llm_bucket (
	id          integer PRIMARY KEY CHECK (id = 1),
	tokens      double precision NOT NULL,
	refilled_at timestamptz NOT NULL,
	stalls      bigint NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE llm_bucket;
