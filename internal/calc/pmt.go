// Package calc implements loan repayment calculations.
//
// PMT (monthly repayment) uses cockroachdb/apd/v3 for decimal arithmetic
// so that intermediate values match Postgres NUMERIC semantics and avoid
// the rounding drift inherent to float64. The package boundary is integer
// only — int64 cents and int32 basis points in, int64 cents out — to
// guarantee no float64 leaks into callers.
package calc

import (
	"errors"
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// Errors returned by PMT.
var (
	ErrPrincipalNotPositive = errors.New("loan amount must be > 0")
	ErrRateNegative         = errors.New("annual interest rate must be >= 0")
	ErrPaymentsNotPositive  = errors.New("number of payments must be > 0")
	ErrPaymentTooSmall      = errors.New("computed monthly repayment rounds to less than one cent; loan amount is too small for this term")
)

// workingCtx is the decimal context for intermediate arithmetic.
// 60 digits gives generous headroom over apd.Pow's accuracy loss at
// long terms (e.g. n=360), so the result is exact at the cent rounding
// step. HalfEven (banker's rounding) is the convention for large
// monetary books and matches Postgres NUMERIC default behaviour.
var workingCtx = apd.BaseContext.WithPrecision(60)

func init() {
	workingCtx.Rounding = apd.RoundHalfEven
}

// PMT returns the monthly repayment, in minor currency units (cents),
// rounded half-even to whole cents.
//
//	principalCents: loan principal, must be > 0
//	annualBps:      annual nominal rate in basis points (525 = 5.25%), must be >= 0
//	nPayments:      total number of monthly payments, must be > 0
//
// Formula (Excel PMT, payments at end of period, future value 0):
//
//	r = annualBps / 10000 / 12
//	if r == 0: PMT = principal / n
//	else:      PMT = principal * r / (1 - (1+r)^-n)
func PMT(principalCents int64, annualBps int32, nPayments int32) (int64, error) {
	if principalCents <= 0 {
		return 0, ErrPrincipalNotPositive
	}
	if annualBps < 0 {
		return 0, ErrRateNegative
	}
	if nPayments <= 0 {
		return 0, ErrPaymentsNotPositive
	}

	principal := apd.New(principalCents, 0)
	n := apd.New(int64(nPayments), 0)

	// r = annualBps / 10000 / 12  (monthly periodic rate)
	r := new(apd.Decimal)
	if annualBps == 0 {
		// PMT = principal / n
		pmt := new(apd.Decimal)
		if _, err := workingCtx.Quo(pmt, principal, n); err != nil {
			return 0, fmt.Errorf("calc: zero-rate division: %w", err)
		}
		return roundHalfEvenToInt64(pmt)
	}

	bps := apd.New(int64(annualBps), 0)
	annualRate := new(apd.Decimal)
	if _, err := workingCtx.Quo(annualRate, bps, apd.New(10000, 0)); err != nil {
		return 0, fmt.Errorf("calc: bps conversion: %w", err)
	}
	if _, err := workingCtx.Quo(r, annualRate, apd.New(12, 0)); err != nil {
		return 0, fmt.Errorf("calc: monthly rate: %w", err)
	}

	// onePlusR = 1 + r
	onePlusR := new(apd.Decimal)
	if _, err := workingCtx.Add(onePlusR, apd.New(1, 0), r); err != nil {
		return 0, fmt.Errorf("calc: 1+r: %w", err)
	}

	// pow = (1+r)^n
	pow := new(apd.Decimal)
	if _, err := workingCtx.Pow(pow, onePlusR, n); err != nil {
		return 0, fmt.Errorf("calc: pow: %w", err)
	}

	// denom = 1 - (1+r)^-n = 1 - 1/pow = (pow - 1) / pow
	powMinusOne := new(apd.Decimal)
	if _, err := workingCtx.Sub(powMinusOne, pow, apd.New(1, 0)); err != nil {
		return 0, fmt.Errorf("calc: pow-1: %w", err)
	}
	denom := new(apd.Decimal)
	if _, err := workingCtx.Quo(denom, powMinusOne, pow); err != nil {
		return 0, fmt.Errorf("calc: denom: %w", err)
	}

	// numer = principal * r
	numer := new(apd.Decimal)
	if _, err := workingCtx.Mul(numer, principal, r); err != nil {
		return 0, fmt.Errorf("calc: numerator: %w", err)
	}

	// pmt = numer / denom
	pmt := new(apd.Decimal)
	if _, err := workingCtx.Quo(pmt, numer, denom); err != nil {
		return 0, fmt.Errorf("calc: pmt: %w", err)
	}

	return roundHalfEvenToInt64(pmt)
}

// roundHalfEvenToInt64 rounds a decimal to the nearest integer using
// banker's rounding and returns it as int64. Input is already in cents.
func roundHalfEvenToInt64(d *apd.Decimal) (int64, error) {
	rounded := new(apd.Decimal)
	if _, err := workingCtx.Quantize(rounded, d, 0); err != nil {
		return 0, fmt.Errorf("calc: round: %w", err)
	}
	i, err := rounded.Int64()
	if err != nil {
		return 0, fmt.Errorf("calc: int64 conversion: %w", err)
	}
	if i == 0 {
		return 0, ErrPaymentTooSmall
	}
	return i, nil
}
