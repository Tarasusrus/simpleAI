-- +goose Up
SET LOCAL lock_timeout = '5s';

-- The schedule remains the sole source of planned payments while linked.
-- Pausing keeps the link. Deleting either side does not delete the other.
ALTER TABLE budget_debt
    ADD COLUMN repayment_rule_id UUID,
    ADD CONSTRAINT budget_debt_repayment_rule_fk FOREIGN KEY (repayment_rule_id)
        REFERENCES budget_recurring(id) ON DELETE SET NULL,
    ADD CONSTRAINT budget_debt_repayment_rule_unique UNIQUE (repayment_rule_id),
    ADD CONSTRAINT budget_debt_repayment_rule_direction CHECK (repayment_rule_id IS NULL OR direction = 'owe');

-- +goose Down
ALTER TABLE budget_debt DROP COLUMN repayment_rule_id;
