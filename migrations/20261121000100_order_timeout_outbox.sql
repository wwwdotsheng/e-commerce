CREATE TABLE order_timeout_outbox (
    id uuid PRIMARY KEY,
    order_id uuid NOT NULL,
    due_at timestamptz NOT NULL,
    next_attempt_at timestamptz NOT NULL,
    lease_token uuid,
    lease_until timestamptz,
    attempts bigint NOT NULL DEFAULT 0,
    last_published_at timestamptz,
    last_error varchar(500) NOT NULL DEFAULT '',
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uni_order_timeout_outbox_order ON order_timeout_outbox (order_id);
CREATE INDEX idx_order_timeout_outbox_pending ON order_timeout_outbox (next_attempt_at)
    WHERE completed_at IS NULL;
