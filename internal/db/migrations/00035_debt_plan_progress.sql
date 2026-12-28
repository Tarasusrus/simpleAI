-- +goose Up
-- +goose StatementBegin
-- simpleAI-170 / debt-payoff-planner Phase 4: поля для debt_progress (AC-F1..F5).
-- plan_fixed_at — когда debt_fix_plan последний раз зафиксировал план (НЕ updated_at:
-- тот трогается и pay_debt, что исказило бы "месяцев с момента плана").
-- plan_start_balance — остаток долга на момент фиксации плана; без него expected-balance
-- нельзя посчитать "чисто от плана" без истории платежей (см. plan.yaml open_followups).
SET LOCAL lock_timeout = '5s';

ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS plan_fixed_at TIMESTAMPTZ;
ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS plan_start_balance NUMERIC(14, 2) CHECK (plan_start_balance IS NULL OR plan_start_balance >= 0);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE budget_debt DROP COLUMN IF EXISTS plan_start_balance;
ALTER TABLE budget_debt DROP COLUMN IF EXISTS plan_fixed_at;
-- +goose StatementEnd
