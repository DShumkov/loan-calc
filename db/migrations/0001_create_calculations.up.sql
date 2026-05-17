CREATE TABLE IF NOT EXISTS calculations (
    id                    UUID         PRIMARY KEY,
    loan_amount           NUMERIC(20,2) NOT NULL CHECK (loan_amount > 0),
    annual_interest_bps   INTEGER      NOT NULL CHECK (annual_interest_bps >= 0),
    number_of_payments    INTEGER      NOT NULL CHECK (number_of_payments > 0),
    monthly_repayment     NUMERIC(20,2) NOT NULL CHECK (monthly_repayment >= 0),
    currency              CHAR(3)      NOT NULL,
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS calculations_created_at_idx
    ON calculations (created_at DESC);
