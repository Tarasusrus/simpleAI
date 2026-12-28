-- +goose Up
-- +goose StatementBegin
-- simpleAI-170 / debt-payoff-planner: добавляет поля для расчёта плана закрытия долга.
-- interest_rate — месячная ставка (0..1, NULL = неизвестна, в расчёте трактуется как 0).
-- planned_monthly / target_payoff_date — зафиксированный пользователем план (debt_fix_plan).
-- currency — валюта долга; существующие строки получают валюту основного cashflow (RUB) по умолчанию.
SET LOCAL lock_timeout = '5s';

ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS interest_rate NUMERIC(6, 4) CHECK (interest_rate IS NULL OR (interest_rate >= 0 AND interest_rate <= 1));
ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS planned_monthly NUMERIC(12, 2) CHECK (planned_monthly IS NULL OR planned_monthly > 0);
ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS target_payoff_date DATE;
ALTER TABLE budget_debt ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT 'RUB';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE budget_debt DROP COLUMN IF EXISTS currency;
ALTER TABLE budget_debt DROP COLUMN IF EXISTS target_payoff_date;
ALTER TABLE budget_debt DROP COLUMN IF EXISTS planned_monthly;
ALTER TABLE budget_debt DROP COLUMN IF EXISTS interest_rate;
-- +goose StatementEnd
