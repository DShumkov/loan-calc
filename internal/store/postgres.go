// Package store persists calculation audit records to Postgres.
//
// Monetary values are stored in NUMERIC(20,2) — never FLOAT — to preserve
// exact cents. The annual interest rate is stored as integer basis points
// so that the persisted row exactly mirrors the request that produced it,
// which is the audit-trail requirement called out in the brief.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cockroachdb/apd/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Record is one persisted calculation request/response.
type Record struct {
	ID                  uuid.UUID
	LoanAmountCents     int64
	AnnualInterestBps   int32
	NumberOfPayments    int32
	MonthlyRepaymentCnt int64
	Currency            string
	CreatedAt           time.Time
}

// Store wraps a pgx connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New constructs a Store backed by the given pool. Pool ownership stays
// with the caller (close it on shutdown).
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Connect dials Postgres with sensible pool defaults for this small service.
func Connect(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if dsn == "" {
		return nil, errors.New("store: empty DSN")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse DSN: %w", err)
	}
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = time.Hour
	cfg.HealthCheckPeriod = 30 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return pool, nil
}

// Insert persists r and returns the assigned ID and timestamp.
// If r.ID is the zero UUID, a v4 UUID is generated. If r.CreatedAt is
// zero, Postgres' now() is used and read back.
func (s *Store) Insert(ctx context.Context, r Record) (Record, error) {
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}

	loan := centsToNumeric(r.LoanAmountCents)
	pmt := centsToNumeric(r.MonthlyRepaymentCnt)

	const q = `
INSERT INTO calculations
    (id, loan_amount, annual_interest_bps, number_of_payments, monthly_repayment, currency)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING created_at`

	if err := s.pool.QueryRow(ctx, q,
		r.ID, loan, r.AnnualInterestBps, r.NumberOfPayments, pmt, r.Currency,
	).Scan(&r.CreatedAt); err != nil {
		return Record{}, fmt.Errorf("store: insert: %w", err)
	}
	return r, nil
}

// centsToNumeric converts an int64 cents value into a pgtype.Numeric with
// scale 2, so it round-trips exactly through NUMERIC(20,2).
func centsToNumeric(cents int64) pgtype.Numeric {
	d := apd.New(cents, -2) // value = cents * 10^-2
	return pgtype.Numeric{
		Int:   d.Coeff.MathBigInt(),
		Exp:   d.Exponent,
		Valid: true,
	}
}
