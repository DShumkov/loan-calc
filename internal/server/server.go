// Package server implements the LoanCalculator gRPC service.
package server

import (
	"context"
	"errors"
	"strings"

	"github.com/dshumkov/calc/internal/calc"
	loanv1 "github.com/dshumkov/calc/internal/genproto/loan/v1"
	"github.com/dshumkov/calc/internal/store"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const defaultCurrency = "NZD"

// Persister is the subset of *store.Store the server depends on.
// Defined as an interface so the server can be unit-tested without Postgres.
type Persister interface {
	Insert(ctx context.Context, r store.Record) (store.Record, error)
}

// Server implements loanv1.LoanCalculatorServer.
type Server struct {
	loanv1.UnimplementedLoanCalculatorServer
	store Persister
}

func New(s Persister) *Server { return &Server{store: s} }

// CalculateMonthlyRepayment validates -> calculates -> persists -> returns.
//
// Persistence happens BEFORE returning a result. If persistence fails the
// RPC returns INTERNAL and no result is given to the caller. This is the
// audit-trail-first design noted in the README: every value the service
// returns is also durably recorded for later regulator/operator review.
func (s *Server) CalculateMonthlyRepayment(
	ctx context.Context,
	req *loanv1.CalculateMonthlyRepaymentRequest,
) (*loanv1.CalculateMonthlyRepaymentResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	currency := strings.ToUpper(strings.TrimSpace(req.GetCurrency()))
	if currency == "" {
		currency = defaultCurrency
	}
	if len(currency) != 3 {
		return nil, status.Errorf(codes.InvalidArgument,
			"currency must be a 3-letter ISO 4217 code, got %q", req.GetCurrency())
	}

	pmt, err := calc.PMT(req.GetLoanAmountCents(), req.GetAnnualInterestBps(), req.GetNumberOfPayments())
	if err != nil {
		return nil, mapCalcError(err)
	}

	rec, err := s.store.Insert(ctx, store.Record{
		ID:                  uuid.New(),
		LoanAmountCents:     req.GetLoanAmountCents(),
		AnnualInterestBps:   req.GetAnnualInterestBps(),
		NumberOfPayments:    req.GetNumberOfPayments(),
		MonthlyRepaymentCnt: pmt,
		Currency:            currency,
	})
	if err != nil {
		return nil, status.Errorf(codes.Internal, "persist: %v", err)
	}

	return &loanv1.CalculateMonthlyRepaymentResponse{
		MonthlyRepaymentCents: pmt,
		RequestId:             rec.ID.String(),
		CalculatedAt:          timestamppb.New(rec.CreatedAt),
	}, nil
}

func mapCalcError(err error) error {
	switch {
	case errors.Is(err, calc.ErrPrincipalNotPositive),
		errors.Is(err, calc.ErrRateNegative),
		errors.Is(err, calc.ErrPaymentsNotPositive),
		errors.Is(err, calc.ErrPaymentTooSmall):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Errorf(codes.Internal, "calc: %v", err)
	}
}
