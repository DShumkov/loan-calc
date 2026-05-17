package calc

import (
	"errors"
	"testing"
)

// Fixtures sourced from Excel's PMT function with
// =ROUND(-PMT(rate/12, n, principal)*100, 0) to obtain cents.
// Each comment shows the cross-check.
func TestPMT_GoldenFixtures(t *testing.T) {
	cases := []struct {
		name           string
		principalCents int64
		annualBps      int32
		nPayments      int32
		wantCents      int64
	}{
		{
			// Excel: =PMT(0.06/12, 300, -150000) = 966.4505...
			name:           "AU_NCC_reference_home_loan_150k_6pct_25yr",
			principalCents: 150_000_00,
			annualBps:      600,
			nPayments:      300,
			wantCents:      96_645,
		},
		{
			// Excel: =PMT(0.09/12, 60, -30000) = 622.7506...
			name:           "AU_NCC_reference_personal_loan_30k_9pct_5yr",
			principalCents: 30_000_00,
			annualBps:      900,
			nPayments:      60,
			wantCents:      62_275,
		},
		{
			// Zero-rate: 10000/12 = 833.333... -> banker's round -> 833
			name:           "zero_rate_even_split",
			principalCents: 10_000_00,
			annualBps:      0,
			nPayments:      12,
			wantCents:      83_333,
		},
		{
			// Excel: =PMT(0.0525/12, 360, -500000) = 2761.0227...
			name:           "NZD_500k_5_25pct_30yr",
			principalCents: 500_000_00,
			annualBps:      525,
			nPayments:      360,
			wantCents:      276_102,
		},
		{
			// Single payment must equal principal + one period of interest.
			// principal=1000, r=12%/12=1% -> PMT = 1000*1.01 = 1010.00
			name:           "single_payment_one_month",
			principalCents: 1_000_00,
			annualBps:      1200,
			nPayments:      1,
			wantCents:      1_010_00,
		},
		{
			// Minimum non-trivial input.
			name:           "one_cent_one_bp_one_payment",
			principalCents: 1,
			annualBps:      1,
			nPayments:      1,
			wantCents:      1, // 1 cent * (1 + 1bps/12) rounds to 1
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PMT(tc.principalCents, tc.annualBps, tc.nPayments)
			if err != nil {
				t.Fatalf("PMT returned error: %v", err)
			}
			if got != tc.wantCents {
				t.Errorf("PMT(%d, %d, %d) = %d cents, want %d cents",
					tc.principalCents, tc.annualBps, tc.nPayments, got, tc.wantCents)
			}
		})
	}
}

func TestPMT_ValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		principal int64
		bps       int32
		n         int32
		wantErr   error
	}{
		{"zero principal", 0, 525, 12, ErrPrincipalNotPositive},
		{"negative principal", -1, 525, 12, ErrPrincipalNotPositive},
		{"negative rate", 1000, -1, 12, ErrRateNegative},
		{"zero payments", 1000, 525, 0, ErrPaymentsNotPositive},
		{"negative payments", 1000, 525, -1, ErrPaymentsNotPositive},
		{"payment rounds to zero (1c @ 6% / 360mo)", 1, 600, 360, ErrPaymentTooSmall},
		{"payment rounds to zero (zero-rate 5c / 12mo)", 5, 0, 12, ErrPaymentTooSmall},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PMT(tc.principal, tc.bps, tc.n)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("got err=%v want %v", err, tc.wantErr)
			}
		})
	}
}

// Large-principal sanity: 100M @ 5% over 30y should not overflow or lose precision.
func TestPMT_LargePrincipal(t *testing.T) {
	// Excel: =PMT(0.05/12, 360, -100000000) = 536821.62...
	got, err := PMT(100_000_000_00, 500, 360)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	// Cross-checked via Python Decimal (prec=50): 536821.62301...
	want := int64(53_682_162)
	if got != want {
		t.Errorf("got %d cents, want %d cents", got, want)
	}
}

func FuzzPMT(f *testing.F) {
	f.Add(int64(150_000_00), int32(600), int32(300))
	f.Add(int64(10_000_00), int32(0), int32(12))
	f.Fuzz(func(t *testing.T, principal int64, bps int32, n int32) {
		// Constrain to realistic ranges; outside these we only require no panic.
		if principal <= 0 || principal > 1_000_000_000_00 {
			return
		}
		if bps < 0 || bps > 10_000 {
			return
		}
		if n <= 0 || n > 600 {
			return
		}
		got, err := PMT(principal, bps, n)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got <= 0 {
			t.Errorf("PMT(%d, %d, %d) = %d, want > 0", principal, bps, n, got)
		}
	})
}
