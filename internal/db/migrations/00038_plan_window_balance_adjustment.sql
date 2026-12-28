-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE plan_window_balance_adjustment (
    window_id UUID PRIMARY KEY REFERENCES plan_window(id) ON DELETE CASCADE,
    rub_minor BIGINT NOT NULL CHECK (rub_minor BETWEEN -100000000000 AND 100000000000)
);

-- +goose Down
DROP TABLE plan_window_balance_adjustment;
