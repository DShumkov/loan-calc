//go:build integration

package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Integration tests run against a real Postgres 18 instance.
// Required env: POSTGRES_TEST_DSN (e.g. postgres://calc:calc@localhost:5432/calc?sslmode=disable)
// The schema in db/migrations must already be applied.
func TestStore_InsertAndRoundTrip(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	s := New(pool)
	id := uuid.New()
	rec := Record{
		ID:                  id,
		LoanAmountCents:     150_000_00,
		AnnualInterestBps:   600,
		NumberOfPayments:    300,
		MonthlyRepaymentCnt: 96_645,
		Currency:            "AUD",
	}

	got, err := s.Insert(ctx, rec)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if got.ID != id {
		t.Errorf("id mismatch: got %s want %s", got.ID, id)
	}
	if got.CreatedAt.IsZero() {
		t.Errorf("CreatedAt was not populated")
	}

	// Read back to verify NUMERIC round-trip.
	var loan, pmt string
	if err := pool.QueryRow(ctx,
		`SELECT loan_amount::text, monthly_repayment::text FROM calculations WHERE id=$1`,
		id,
	).Scan(&loan, &pmt); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if loan != "150000.00" {
		t.Errorf("loan_amount round-trip: got %q want %q", loan, "150000.00")
	}
	if pmt != "966.45" {
		t.Errorf("monthly_repayment round-trip: got %q want %q", pmt, "966.45")
	}

	// Cleanup
	if _, err := pool.Exec(ctx, `DELETE FROM calculations WHERE id=$1`, id); err != nil {
		t.Logf("cleanup: %v", err)
	}
}
