package server

import (
	"context"
	"errors"
	"testing"
	"time"

	loanv1 "github.com/dshumkov/calc/internal/genproto/loan/v1"
	"github.com/dshumkov/calc/internal/store"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeStore struct {
	got     store.Record
	id      uuid.UUID
	at      time.Time
	err     error
	called  int
}

func (f *fakeStore) Insert(_ context.Context, r store.Record) (store.Record, error) {
	f.called++
	f.got = r
	if f.err != nil {
		return store.Record{}, f.err
	}
	r.ID = f.id
	r.CreatedAt = f.at
	return r, nil
}

func TestServer_CalculateMonthlyRepayment_OK(t *testing.T) {
	id := uuid.New()
	at := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	fs := &fakeStore{id: id, at: at}
	s := New(fs)

	resp, err := s.CalculateMonthlyRepayment(context.Background(), &loanv1.CalculateMonthlyRepaymentRequest{
		LoanAmountCents:    150_000_00,
		AnnualInterestBps:  600,
		NumberOfPayments:   300,
		Currency:           "aud",
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if resp.GetMonthlyRepaymentCents() != 96_645 {
		t.Errorf("monthly_repayment_cents: got %d want 96645", resp.GetMonthlyRepaymentCents())
	}
	if resp.GetRequestId() != id.String() {
		t.Errorf("request_id: got %s want %s", resp.GetRequestId(), id)
	}
	if !resp.GetCalculatedAt().AsTime().Equal(at) {
		t.Errorf("calculated_at: got %v want %v", resp.GetCalculatedAt().AsTime(), at)
	}
	if fs.got.Currency != "AUD" {
		t.Errorf("currency was not upper-cased: %q", fs.got.Currency)
	}
}

func TestServer_CalculateMonthlyRepayment_CurrencyDefault(t *testing.T) {
	fs := &fakeStore{id: uuid.New(), at: time.Now()}
	s := New(fs)
	_, err := s.CalculateMonthlyRepayment(context.Background(), &loanv1.CalculateMonthlyRepaymentRequest{
		LoanAmountCents:   1_000_00,
		AnnualInterestBps: 500,
		NumberOfPayments:  12,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fs.got.Currency != "NZD" {
		t.Errorf("default currency: got %q want NZD", fs.got.Currency)
	}
}

func TestServer_CalculateMonthlyRepayment_ValidationErrors(t *testing.T) {
	fs := &fakeStore{id: uuid.New(), at: time.Now()}
	s := New(fs)
	cases := []struct {
		name string
		req  *loanv1.CalculateMonthlyRepaymentRequest
		code codes.Code
	}{
		{"nil request", nil, codes.InvalidArgument},
		{"zero principal", &loanv1.CalculateMonthlyRepaymentRequest{LoanAmountCents: 0, AnnualInterestBps: 500, NumberOfPayments: 12}, codes.InvalidArgument},
		{"negative rate", &loanv1.CalculateMonthlyRepaymentRequest{LoanAmountCents: 1000, AnnualInterestBps: -1, NumberOfPayments: 12}, codes.InvalidArgument},
		{"zero payments", &loanv1.CalculateMonthlyRepaymentRequest{LoanAmountCents: 1000, AnnualInterestBps: 500, NumberOfPayments: 0}, codes.InvalidArgument},
		{"bad currency", &loanv1.CalculateMonthlyRepaymentRequest{LoanAmountCents: 1000, AnnualInterestBps: 500, NumberOfPayments: 12, Currency: "AUDX"}, codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.CalculateMonthlyRepayment(context.Background(), tc.req)
			if status.Code(err) != tc.code {
				t.Errorf("got code %v want %v (err=%v)", status.Code(err), tc.code, err)
			}
		})
	}
	if fs.called != 0 {
		t.Errorf("validation failures must not call persistence; called=%d", fs.called)
	}
}

func TestServer_CalculateMonthlyRepayment_PersistFailFailsClosed(t *testing.T) {
	fs := &fakeStore{err: errors.New("boom")}
	s := New(fs)
	_, err := s.CalculateMonthlyRepayment(context.Background(), &loanv1.CalculateMonthlyRepaymentRequest{
		LoanAmountCents:   1_000_00,
		AnnualInterestBps: 500,
		NumberOfPayments:  12,
	})
	if status.Code(err) != codes.Internal {
		t.Errorf("got code %v want Internal", status.Code(err))
	}
}
