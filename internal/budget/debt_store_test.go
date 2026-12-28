package budget

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func ptrFloat(v float64) *float64 { return &v }

// PatchDebt валидирует входные данные раньше обращения к БД (s.pool остаётся nil
// в этих случаях — SQL ни разу не строится и не выполняется).
func TestPatchDebt_ValidatesBeforeQuery(t *testing.T) {
	s := &Store{}
	ctx := context.Background()

	cases := []struct {
		name string
		p    DebtPatch
	}{
		{"negative paid amount", DebtPatch{PaidAmount: ptrFloat(-1)}},
		{"bad direction", DebtPatch{Direction: "nope"}},
		{"rate below 0", DebtPatch{InterestRate: ptrFloat(-0.1)}},
		{"rate above 1", DebtPatch{InterestRate: ptrFloat(1.5)}},
		{"no fields to update", DebtPatch{}},
		{"zero total amount", DebtPatch{TotalAmount: ptrFloat(0)}},
		{"negative total amount", DebtPatch{TotalAmount: ptrFloat(-500)}},
		{"negative monthly payment", DebtPatch{MonthlyPayment: ptrFloat(-1)}},
		// Долг (TotalAmount в этом же патче) становится 1000, а выплачено шлют 2000 —
		// это и есть «найдено слепым ревью»: paid > total молча принималось. Оба поля
		// в одном патче — проверка идёт без обращения к БД (см. PatchDebt).
		{"paid amount exceeds total amount in same patch", DebtPatch{TotalAmount: ptrFloat(1000), PaidAmount: ptrFloat(2000)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.PatchDebt(ctx, uuid.New(), c.p); err == nil {
				t.Fatal("want error, got nil")
			}
		})
	}
}

func TestPatchDebt_InvalidRate_IsErrInvalidInterestRate(t *testing.T) {
	s := &Store{}
	_, err := s.PatchDebt(context.Background(), uuid.New(), DebtPatch{InterestRate: ptrFloat(2)})
	if !errors.Is(err, ErrInvalidInterestRate) {
		t.Fatalf("err = %v, want ErrInvalidInterestRate", err)
	}
}

func TestPatchDebt_InvalidDirection_IsErrInvalidDirection(t *testing.T) {
	s := &Store{}
	_, err := s.PatchDebt(context.Background(), uuid.New(), DebtPatch{Direction: "nope"})
	if !errors.Is(err, ErrInvalidDirection) {
		t.Fatalf("err = %v, want ErrInvalidDirection", err)
	}
}

func TestPatchDebt_EmptyPatch_IsErrDebtPatchEmpty(t *testing.T) {
	s := &Store{}
	_, err := s.PatchDebt(context.Background(), uuid.New(), DebtPatch{})
	if !errors.Is(err, ErrDebtPatchEmpty) {
		t.Fatalf("err = %v, want ErrDebtPatchEmpty", err)
	}
}

func TestPatchDebt_BadAmounts_AreErrDebtAmountInvalid(t *testing.T) {
	s := &Store{}
	cases := []DebtPatch{
		{PaidAmount: ptrFloat(-1)},
		{TotalAmount: ptrFloat(0)},
		{MonthlyPayment: ptrFloat(-1)},
		{TotalAmount: ptrFloat(1000), PaidAmount: ptrFloat(2000)},
	}
	for _, p := range cases {
		if _, err := s.PatchDebt(context.Background(), uuid.New(), p); !errors.Is(err, ErrDebtAmountInvalid) {
			t.Errorf("patch %+v: err = %v, want ErrDebtAmountInvalid", p, err)
		}
	}
}

// AddDebt тоже валидирует до SQL: сумма <= 0, плохое направление, отрицательный
// плановый платёж — все три пути ранее проверялись только в вызывающем коде
// (боте/вебе), теперь защищены и на уровне стора.
func TestAddDebt_ValidatesBeforeQuery(t *testing.T) {
	s := &Store{}
	ctx := context.Background()

	cases := []struct {
		name string
		d    Debt
	}{
		{"zero total amount", Debt{Name: "x", TotalAmount: 0}},
		{"negative total amount", Debt{Name: "x", TotalAmount: -100}},
		{"bad direction", Debt{Name: "x", TotalAmount: 100, Direction: "nope"}},
		{"negative monthly payment", Debt{Name: "x", TotalAmount: 100, MonthlyPayment: ptrFloat(-1)}},
		{"bad interest rate", Debt{Name: "x", TotalAmount: 100, InterestRate: ptrFloat(2)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := s.AddDebt(ctx, c.d); err == nil {
				t.Fatal("want error, got nil")
			}
		})
	}
}
