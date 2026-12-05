package compliance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"pulse/src/pkg/domain"
	"pulse/src/pkg/market"
	"pulse/src/pkg/risk"
)

const minSigningKeyBytes = 16

// Engine implements the independent, non-bypassable, fail-closed Compliance Engine.
// It holds only an immutable HMAC signing key and is safe for concurrent calls across
// disjoint client accounts.
type Engine struct {
	signingKey []byte
}

// NewEngine constructs a Compliance Engine using a dedicated HMAC signing key
// (requiring at least 16 bytes; defensive-copied on construction).
func NewEngine(signingKey []byte) (*Engine, error) {
	if len(signingKey) < minSigningKeyBytes {
		return nil, fmt.Errorf("%w: signing key must be at least %d bytes", ErrEngineUninitialized, minSigningKeyBytes)
	}
	cp := make([]byte, len(signingKey))
	copy(cp, signingKey)
	return &Engine{signingKey: cp}, nil
}

// NewDeterministicEngine derives an isolated Compliance Engine signing key
// deterministically from a non-empty seed string (useful for reproducible test
// and simulation replay runs without hardcoding key bytes inline).
func NewDeterministicEngine(seedLabel string) (*Engine, error) {
	if strings.TrimSpace(seedLabel) == "" {
		return nil, fmt.Errorf("%w: deterministic seed label must not be blank", ErrEngineUninitialized)
	}
	sum := sha256.Sum256([]byte("pulse-compliance-key-v1|" + seedLabel))
	return NewEngine(sum[:])
}

func deterministicDecisionID(
	proposalID, clientID string,
	tick int,
	policyID string,
	policyVersion, accountVersion int64,
	stateHash string,
	verdict Verdict,
) string {
	payload := fmt.Sprintf("dec_v1|%s|%s|%d|%s|%d|%d|%s|%s",
		proposalID, clientID, tick, policyID, policyVersion, accountVersion, stateHash, verdict)
	sum := sha256.Sum256([]byte(payload))
	return "DEC-" + hex.EncodeToString(sum[:12])
}

func (e *Engine) signApprovalToken(tok ApprovalToken) (string, error) {
	if e == nil || len(e.signingKey) < minSigningKeyBytes {
		return "", ErrEngineUninitialized
	}
	payload := fmt.Sprintf("tok_v1|%s|%s|%s|%s|%s|%d|%s|%d|%s|%d|%s|%s|%s|%s|%s",
		tok.DecisionID,
		tok.ProposalID,
		tok.IdempotencyKey,
		tok.ClientID,
		tok.PolicyID,
		tok.PolicyVersion,
		tok.PolicyHash,
		tok.AccountVersion,
		tok.ClientStateHash,
		tok.Tick,
		tok.Side,
		tok.AssetID,
		tok.Quantity.StringFixed(domain.ScaleQuantity),
		tok.ReferencePrice.Amount.StringFixed(domain.ScalePrice),
		tok.EstimatedFee.Amount.StringFixed(domain.ScaleMoney),
	)
	mac := hmac.New(sha256.New, e.signingKey)
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func rejectFailClosed(
	req CheckRequest,
	code RuleCode,
	msg string,
	err error,
) (ComplianceDecision, error) {
	decID := deterministicDecisionID(
		req.Proposal.ProposalID,
		req.Proposal.ClientID,
		req.Proposal.Tick,
		req.Policy.PolicyID,
		req.Policy.Version,
		req.Portfolio.AccountVersion,
		"",
		VerdictRejected,
	)
	return ComplianceDecision{
		DecisionID:     decID,
		Verdict:        VerdictRejected,
		ProposalID:     req.Proposal.ProposalID,
		IdempotencyKey: req.Proposal.IdempotencyKey,
		ClientID:       req.Proposal.ClientID,
		PolicyID:       req.Policy.PolicyID,
		PolicyVersion:  req.Policy.Version,
		AccountVersion: req.Portfolio.AccountVersion,
		CheckedAtTick:  req.Proposal.Tick,
		ViolatedRules: []RuleViolation{{
			RuleCode: code,
			AssetID:  req.Proposal.AssetID,
			Message:  msg,
		}},
	}, err
}

// Evaluate independently validates req against all client constraints, suitability rules,
// market snapshot integrity, and RiskAssessment parity. It always fails closed on any
// error, missing/stale input, or constraint violation without mutating inputs.
func (e *Engine) Evaluate(ctx context.Context, req CheckRequest) (ComplianceDecision, error) {
	if ctx == nil {
		return rejectFailClosed(req, RuleContextInvalid, "context must not be nil", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return rejectFailClosed(req, RuleContextInvalid, err.Error(), err)
	}
	if e == nil || len(e.signingKey) < minSigningKeyBytes {
		return rejectFailClosed(req, RuleEngineUninitialized, "compliance engine uninitialized", ErrEngineUninitialized)
	}

	if err := req.Proposal.Validate(); err != nil {
		return rejectFailClosed(req, RuleInvalidProposal, err.Error(), fmt.Errorf("%w: proposal: %v", ErrInvalidRequest, err))
	}
	if !hasMaxScale(req.Proposal.Quantity, domain.ScaleQuantity) {
		return rejectFailClosed(req, RuleInvalidProposal, "proposal quantity exceeds 6 decimal places",
			fmt.Errorf("%w: quantity exceeds ScaleQuantity", ErrInvalidRequest))
	}
	if err := req.Portfolio.Validate(); err != nil {
		return rejectFailClosed(req, RuleInvalidPortfolio, err.Error(), fmt.Errorf("%w: portfolio: %v", ErrInvalidRequest, err))
	}
	if !hasMaxScale(req.Portfolio.Cash.Amount, domain.ScaleMoney) {
		return rejectFailClosed(req, RuleInvalidPortfolio, "portfolio cash exceeds 2 decimal places",
			fmt.Errorf("%w: cash exceeds ScaleMoney", ErrInvalidRequest))
	}
	if err := req.Policy.Validate(); err != nil {
		return rejectFailClosed(req, RuleInvalidOrStalePolicy, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}

	if req.Proposal.ClientID != req.Portfolio.ClientID || req.Proposal.ClientID != req.Policy.ClientID {
		return rejectFailClosed(req, RuleIdentityMismatch, "client identity mismatch across proposal, portfolio, and policy",
			fmt.Errorf("%w: client ID mismatch", ErrInvalidRequest))
	}
	if err := req.Portfolio.BaseCurrency.EnsureSameCurrency(req.Policy.BaseCurrency); err != nil {
		return rejectFailClosed(req, RuleIdentityMismatch, err.Error(), fmt.Errorf("%w: currency mismatch", ErrInvalidRequest))
	}

	priorGross := req.PriorTickGrossNotional
	if priorGross.Currency == "" && priorGross.Amount.IsZero() {
		priorGross = domain.Money{Amount: zeroDecimal, Currency: req.Policy.BaseCurrency}
	}
	if err := req.Policy.BaseCurrency.EnsureSameCurrency(priorGross.Currency); err != nil {
		return rejectFailClosed(req, RuleInvalidPortfolio, err.Error(), fmt.Errorf("%w: prior tick gross currency: %v", ErrInvalidRequest, err))
	}
	if priorGross.IsNegative() {
		return rejectFailClosed(req, RuleInvalidPortfolio, "prior tick gross notional must be non-negative",
			fmt.Errorf("%w: negative prior tick gross notional", ErrInvalidRequest))
	}

	if err := req.Snapshot.Validate(); err != nil {
		return rejectFailClosed(req, RuleStaleOrInvalidMarket, err.Error(), fmt.Errorf("%w: market snapshot: %v", ErrInvalidRequest, err))
	}
	if err := req.Policy.IsEffectiveAt(req.Snapshot.Tick()); err != nil {
		return rejectFailClosed(req, RuleInvalidOrStalePolicy, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}
	if req.Proposal.Tick != req.Snapshot.Tick() {
		return rejectFailClosed(req, RuleStaleOrInvalidMarket,
			fmt.Sprintf("proposal tick %d != snapshot tick %d", req.Proposal.Tick, req.Snapshot.Tick()),
			fmt.Errorf("%w: proposal tick mismatch", ErrInvalidRequest))
	}

	snapPrice, err := req.Snapshot.Price(req.Proposal.AssetID)
	if err != nil {
		return rejectFailClosed(req, RuleStaleOrInvalidMarket, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}
	if err := req.Policy.BaseCurrency.EnsureSameCurrency(req.Proposal.ReferencePrice.Currency); err != nil {
		return rejectFailClosed(req, RuleInvalidProposal, err.Error(), fmt.Errorf("%w: reference price currency: %v", ErrInvalidRequest, err))
	}
	if !req.Proposal.ReferencePrice.Amount.Equal(snapPrice.Price.Amount) {
		return rejectFailClosed(req, RuleStaleOrInvalidMarket,
			fmt.Sprintf("proposal reference price %s != snapshot price %s", req.Proposal.ReferencePrice.Amount.String(), snapPrice.Price.Amount.String()),
			fmt.Errorf("%w: reference price mismatch", ErrInvalidRequest))
	}

	stateHash, err := ComputeClientStateHash(req.Portfolio)
	if err != nil {
		return rejectFailClosed(req, RuleInvalidPortfolio, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}
	policyHash, err := ComputePolicyHash(req.Policy)
	if err != nil {
		return rejectFailClosed(req, RuleInvalidOrStalePolicy, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}

	cost, err := domain.CalculateTransactionCost(req.Proposal.Quantity, snapPrice.Price, req.Policy.FeeSchedule)
	if errors.Is(err, domain.ErrZeroSettlementNotional) {
		return rejectFailClosed(req, RuleZeroSettlementNotional, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}
	if err != nil {
		return rejectFailClosed(req, RuleInvalidProposal, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}

	// Independently compute pre-trade and post-trade portfolio & exposures, then cross-check RiskAssessment.
	prices := req.Snapshot.PricesMap()
	preAssetW, preCashW, preCatW, preExactNAV, err := computeIndependentWeights(req.Portfolio, prices)
	if err != nil {
		return rejectFailClosed(req, RuleInvalidPortfolio, err.Error(), fmt.Errorf("%w: pre-trade valuation: %v", ErrInvalidRequest, err))
	}

	postPortfolio, err := applyProposedOrderCopy(req.Portfolio, req.Proposal, cost)
	if err != nil {
		code := RuleInsufficientCash
		if errors.Is(err, errInsufficientHolding) {
			code = RuleInsufficientHolding
		}
		return rejectFailClosed(req, code, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}
	postAssetW, postCashW, postCatW, postExactNAV, err := computeIndependentWeights(postPortfolio, prices)
	if err != nil {
		return rejectFailClosed(req, RuleInvalidPortfolio, err.Error(), fmt.Errorf("%w: post-trade valuation: %v", ErrInvalidRequest, err))
	}

	if err := verifyRiskAssessmentConsistency(req, cost, preExactNAV, postExactNAV, postAssetW, postCashW); err != nil {
		return rejectFailClosed(req, RuleRiskAssessmentMismatch, err.Error(), fmt.Errorf("%w: %v", ErrInvalidRequest, err))
	}

	violations := evaluatePolicyRules(
		req.Proposal,
		req.Policy,
		req.RiskAssessment,
		cost,
		priorGross.Amount,
		preExactNAV,
		preAssetW,
		preCashW,
		preCatW,
		postAssetW,
		postCashW,
		postCatW,
	)

	if len(violations) > 0 {
		decID := deterministicDecisionID(
			req.Proposal.ProposalID,
			req.Proposal.ClientID,
			req.Snapshot.Tick(),
			req.Policy.PolicyID,
			req.Policy.Version,
			req.Portfolio.AccountVersion,
			stateHash,
			VerdictRejected,
		)
		return ComplianceDecision{
			DecisionID:      decID,
			Verdict:         VerdictRejected,
			ProposalID:      req.Proposal.ProposalID,
			IdempotencyKey:  req.Proposal.IdempotencyKey,
			ClientID:        req.Proposal.ClientID,
			PolicyID:        req.Policy.PolicyID,
			PolicyVersion:   req.Policy.Version,
			AccountVersion:  req.Portfolio.AccountVersion,
			CheckedAtTick:   req.Snapshot.Tick(),
			ClientStateHash: stateHash,
			PolicyHash:      policyHash,
			ViolatedRules:   violations,
		}, nil
	}

	decID := deterministicDecisionID(
		req.Proposal.ProposalID,
		req.Proposal.ClientID,
		req.Snapshot.Tick(),
		req.Policy.PolicyID,
		req.Policy.Version,
		req.Portfolio.AccountVersion,
		stateHash,
		VerdictApproved,
	)
	tok := ApprovalToken{
		DecisionID:      decID,
		ProposalID:      req.Proposal.ProposalID,
		IdempotencyKey:  req.Proposal.IdempotencyKey,
		ClientID:        req.Proposal.ClientID,
		PolicyID:        req.Policy.PolicyID,
		PolicyVersion:   req.Policy.Version,
		PolicyHash:      policyHash,
		AccountVersion:  req.Portfolio.AccountVersion,
		ClientStateHash: stateHash,
		Tick:            req.Snapshot.Tick(),
		Side:            req.Proposal.Side,
		AssetID:         req.Proposal.AssetID,
		Quantity:        req.Proposal.Quantity,
		ReferencePrice:  snapPrice.Price,
		EstimatedFee:    cost.Fee,
	}
	sig, err := e.signApprovalToken(tok)
	if err != nil {
		return rejectFailClosed(req, RuleEngineUninitialized, err.Error(), err)
	}
	tok.Signature = sig

	return ComplianceDecision{
		DecisionID:      decID,
		Verdict:         VerdictApproved,
		ProposalID:      req.Proposal.ProposalID,
		IdempotencyKey:  req.Proposal.IdempotencyKey,
		ClientID:        req.Proposal.ClientID,
		PolicyID:        req.Policy.PolicyID,
		PolicyVersion:   req.Policy.Version,
		AccountVersion:  req.Portfolio.AccountVersion,
		CheckedAtTick:   req.Snapshot.Tick(),
		ClientStateHash: stateHash,
		PolicyHash:      policyHash,
		ViolatedRules:   nil,
		ApprovalToken:   &tok,
	}, nil
}

// EvaluateBatch validates a sequence of proposals within the same tick without mutating
// the caller's Portfolio, advancing simulated cash, holdings, and cumulative tick turnover
// only for APPROVED proposals without incrementing AccountVersion within the batch.
// Mixed-batch sequences whose later RiskAssessments do not match the resulting
// running state projection fail closed with RuleRiskAssessmentMismatch.
func (e *Engine) EvaluateBatch(ctx context.Context, req BatchCheckRequest) ([]ComplianceDecision, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || len(e.signingKey) < minSigningKeyBytes {
		return nil, ErrEngineUninitialized
	}
	if len(req.Proposals) != len(req.RiskAssessments) {
		return nil, fmt.Errorf("%w: proposals length %d != risk assessments length %d",
			ErrInvalidRequest, len(req.Proposals), len(req.RiskAssessments))
	}

	runningPortfolio, err := clonePortfolioValidated(req.Portfolio)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	cumGross := req.PriorTickGrossNotional
	if cumGross.Currency == "" && cumGross.Amount.IsZero() {
		cumGross = domain.Money{Amount: zeroDecimal, Currency: req.Policy.BaseCurrency}
	}

	decisions := make([]ComplianceDecision, 0, len(req.Proposals))
	for i := range req.Proposals {
		// Compare each RiskAssessment against runningPortfolio (same AccountVersion,
		// updated cash/holdings from prior approved legs within this tick batch).
		dec, err := e.Evaluate(ctx, CheckRequest{
			Portfolio:              runningPortfolio,
			Policy:                 req.Policy,
			Proposal:               req.Proposals[i],
			RiskAssessment:         req.RiskAssessments[i],
			Snapshot:               req.Snapshot,
			PriorTickGrossNotional: cumGross,
		})
		decisions = append(decisions, dec)
		if err != nil {
			// Still fail closed cleanly on leg i; preserve decision record without advancing state.
			continue
		}
		if dec.IsApproved() {
			snapPrice, pErr := req.Snapshot.Price(req.Proposals[i].AssetID)
			if pErr != nil {
				return decisions, pErr
			}
			cost, cErr := domain.CalculateTransactionCost(req.Proposals[i].Quantity, snapPrice.Price, req.Policy.FeeSchedule)
			if cErr != nil {
				return decisions, cErr
			}
			nextP, aErr := applyProposedOrderCopy(runningPortfolio, req.Proposals[i], cost)
			if aErr != nil {
				return decisions, aErr
			}
			runningPortfolio = nextP
			cumGross = domain.Money{
				Amount:   domain.RoundMoney(cumGross.Amount.Add(cost.GrossNotional.Amount)),
				Currency: cumGross.Currency,
			}
		}
	}
	return decisions, nil
}

// VerifyApproval performs cryptographic and state-binding verification of a ComplianceDecision
// before execution (intended for Execution Engine in TASK-009 and adversarial tests).
func (e *Engine) VerifyApproval(
	decision ComplianceDecision,
	proposal domain.TradeProposal,
	portfolio domain.Portfolio,
	policy Policy,
	snap market.MarketSnapshot,
) error {
	if e == nil || len(e.signingKey) < minSigningKeyBytes {
		return ErrEngineUninitialized
	}
	if !decision.IsApproved() {
		return ErrApprovalRejected
	}
	if err := proposal.Validate(); err != nil {
		return fmt.Errorf("%w: invalid proposal: %v", ErrInvalidRequest, err)
	}
	if err := policy.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if err := policy.IsEffectiveAt(snap.Tick()); err != nil {
		return fmt.Errorf("%w: %v", ErrStaleApproval, err)
	}
	if err := snap.Validate(); err != nil {
		return fmt.Errorf("%w: invalid snapshot: %v", ErrInvalidRequest, err)
	}
	if proposal.Tick != snap.Tick() {
		return fmt.Errorf("%w: proposal tick %d != snapshot tick %d", ErrStaleApproval, proposal.Tick, snap.Tick())
	}

	tok := decision.ApprovalToken
	if decision.DecisionID != tok.DecisionID ||
		decision.ProposalID != proposal.ProposalID ||
		tok.ProposalID != proposal.ProposalID ||
		decision.IdempotencyKey != proposal.IdempotencyKey ||
		tok.IdempotencyKey != proposal.IdempotencyKey ||
		decision.ClientID != proposal.ClientID ||
		tok.ClientID != proposal.ClientID {
		return fmt.Errorf("%w: proposal identity mismatch", ErrInvalidApprovalToken)
	}
	if tok.ClientID != portfolio.ClientID || tok.ClientID != policy.ClientID {
		return fmt.Errorf("%w: client mismatch against portfolio or policy", ErrStaleApproval)
	}
	if tok.PolicyID != policy.PolicyID || tok.PolicyVersion != policy.Version {
		return fmt.Errorf("%w: policy binding (%s v%d) != current (%s v%d)",
			ErrStaleApproval, tok.PolicyID, tok.PolicyVersion, policy.PolicyID, policy.Version)
	}
	if tok.AccountVersion != portfolio.AccountVersion || tok.Tick != snap.Tick() {
		return fmt.Errorf("%w: state/tick binding (v%d,t%d) != current (v%d,t%d)",
			ErrStaleApproval, tok.AccountVersion, tok.Tick, portfolio.AccountVersion, snap.Tick())
	}
	if tok.Side != proposal.Side ||
		tok.AssetID != proposal.AssetID ||
		!tok.Quantity.Equal(proposal.Quantity) ||
		!tok.ReferencePrice.Amount.Equal(proposal.ReferencePrice.Amount) ||
		tok.ReferencePrice.Currency != proposal.ReferencePrice.Currency {
		return fmt.Errorf("%w: order payload mismatch", ErrInvalidApprovalToken)
	}

	snapPrice, err := snap.Price(proposal.AssetID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStaleApproval, err)
	}
	if !snapPrice.Price.Amount.Equal(proposal.ReferencePrice.Amount) {
		return fmt.Errorf("%w: snapshot price changed from %s to %s",
			ErrStaleApproval, proposal.ReferencePrice.Amount.String(), snapPrice.Price.Amount.String())
	}
	expectedCost, err := domain.CalculateTransactionCost(proposal.Quantity, snapPrice.Price, policy.FeeSchedule)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidApprovalToken, err)
	}
	if !tok.EstimatedFee.Amount.Equal(expectedCost.Fee.Amount) {
		return fmt.Errorf("%w: fee mismatch", ErrInvalidApprovalToken)
	}

	stateHash, err := ComputeClientStateHash(portfolio)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if tok.ClientStateHash != stateHash || decision.ClientStateHash != stateHash {
		return fmt.Errorf("%w: client state hash changed", ErrStaleApproval)
	}
	policyHash, err := ComputePolicyHash(policy)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if tok.PolicyHash != policyHash || decision.PolicyHash != policyHash {
		return fmt.Errorf("%w: policy hash changed", ErrStaleApproval)
	}

	expectedSig, err := e.signApprovalToken(*tok)
	if err != nil {
		return err
	}
	gotSigBytes, err := hex.DecodeString(tok.Signature)
	if err != nil {
		return fmt.Errorf("%w: malformed hex signature", ErrInvalidApprovalToken)
	}
	wantSigBytes, _ := hex.DecodeString(expectedSig)
	if !hmac.Equal(gotSigBytes, wantSigBytes) {
		return fmt.Errorf("%w: HMAC signature verification failed", ErrInvalidApprovalToken)
	}
	return nil
}

var (
	errInsufficientCash    = errors.New("insufficient cash")
	errInsufficientHolding = errors.New("insufficient holding")
)

func clonePortfolioValidated(p domain.Portfolio) (domain.Portfolio, error) {
	if err := p.Validate(); err != nil {
		return domain.Portfolio{}, err
	}
	if !hasMaxScale(p.Cash.Amount, domain.ScaleMoney) {
		return domain.Portfolio{}, fmt.Errorf("portfolio cash %s exceeds %d decimal places", p.Cash.Amount.String(), domain.ScaleMoney)
	}
	posCopy := make(map[domain.AssetID]domain.Position, len(p.Positions))
	for id, pos := range p.Positions {
		if !hasMaxScale(pos.Quantity, domain.ScaleQuantity) {
			return domain.Portfolio{}, fmt.Errorf("position %s quantity %s exceeds %d decimal places", id, pos.Quantity.String(), domain.ScaleQuantity)
		}
		if pos.Quantity.IsZero() {
			continue
		}
		posCopy[id] = pos
	}
	return domain.Portfolio{
		ClientID:       p.ClientID,
		BaseCurrency:   p.BaseCurrency,
		Cash:           p.Cash,
		Positions:      posCopy,
		AccountVersion: p.AccountVersion,
	}, nil
}

func applyProposedOrderCopy(p domain.Portfolio, tp domain.TradeProposal, cost domain.TransactionCostResult) (domain.Portfolio, error) {
	next, err := clonePortfolioValidated(p)
	if err != nil {
		return domain.Portfolio{}, err
	}
	switch tp.Side {
	case domain.SideSell:
		held, ok := next.Positions[tp.AssetID]
		if !ok || held.Quantity.LessThan(tp.Quantity) {
			return domain.Portfolio{}, fmt.Errorf("%w: sell %s %s exceeds held %s", errInsufficientHolding, tp.Quantity, tp.AssetID, held.Quantity)
		}
		rem := held.Quantity.Sub(tp.Quantity)
		if rem.IsZero() {
			delete(next.Positions, tp.AssetID)
		} else {
			next.Positions[tp.AssetID] = domain.Position{AssetID: tp.AssetID, Quantity: domain.RoundQuantity(rem)}
		}
		updatedCash := domain.RoundMoney(next.Cash.Amount.Add(cost.GrossNotional.Amount).Sub(cost.Fee.Amount))
		if updatedCash.IsNegative() {
			return domain.Portfolio{}, fmt.Errorf("%w: sell proceeds after fee yield negative cash %s", errInsufficientCash, updatedCash)
		}
		next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}
		return next, nil

	case domain.SideBuy:
		outflow := cost.GrossNotional.Amount.Add(cost.Fee.Amount)
		updatedCash := domain.RoundMoney(next.Cash.Amount.Sub(outflow))
		if updatedCash.IsNegative() {
			return domain.Portfolio{}, fmt.Errorf("%w: buy requires %s exceeding cash %s", errInsufficientCash, outflow, next.Cash.Amount)
		}
		next.Cash = domain.Money{Amount: updatedCash, Currency: next.BaseCurrency}
		cur := next.Positions[tp.AssetID].Quantity
		next.Positions[tp.AssetID] = domain.Position{AssetID: tp.AssetID, Quantity: domain.RoundQuantity(cur.Add(tp.Quantity))}
		return next, nil

	default:
		return domain.Portfolio{}, fmt.Errorf("invalid trade side %q", tp.Side)
	}
}

func computeIndependentWeights(
	p domain.Portfolio,
	prices map[domain.AssetID]domain.MarketPrice,
) (map[domain.AssetID]decimal.Decimal, decimal.Decimal, map[domain.AssetCategory]decimal.Decimal, decimal.Decimal, error) {
	exactTotal := p.Cash.Amount
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		pos, ok := p.Positions[asset.ID]
		if !ok || pos.Quantity.IsZero() {
			continue
		}
		mp, ok := prices[asset.ID]
		if !ok {
			return nil, zeroDecimal, nil, zeroDecimal, fmt.Errorf("missing market price for %s", asset.ID)
		}
		exactVal, err := domain.CalculatePositionValueExact(pos, mp)
		if err != nil {
			return nil, zeroDecimal, nil, zeroDecimal, err
		}
		exactTotal = exactTotal.Add(exactVal.Amount)
	}
	assetW, cashW, err := domain.CalculateAllocationWeights(p, prices)
	if err != nil {
		return nil, zeroDecimal, nil, zeroDecimal, err
	}
	catW, err := domain.CalculateCategoryWeights(assetW, cashW, domain.DefaultUniverseMap())
	if err != nil {
		return nil, zeroDecimal, nil, zeroDecimal, err
	}
	return assetW, cashW, catW, exactTotal, nil
}

func verifyRiskAssessmentConsistency(
	req CheckRequest,
	expectedCost domain.TransactionCostResult,
	preExactNAV decimal.Decimal,
	postExactNAV decimal.Decimal,
	postAssetW map[domain.AssetID]decimal.Decimal,
	postCashW decimal.Decimal,
) error {
	ra := req.RiskAssessment
	if ra.ProposalID != req.Proposal.ProposalID || ra.ClientID != req.Proposal.ClientID {
		return fmt.Errorf("risk assessment (%s,%s) mismatches proposal (%s,%s)",
			ra.ProposalID, ra.ClientID, req.Proposal.ProposalID, req.Proposal.ClientID)
	}
	if ra.Tick != req.Snapshot.Tick() || ra.AccountVersion != req.Portfolio.AccountVersion {
		return fmt.Errorf("risk assessment state/tick (v%d,t%d) mismatches request (v%d,t%d)",
			ra.AccountVersion, ra.Tick, req.Portfolio.AccountVersion, req.Snapshot.Tick())
	}
	if !ra.FeeCost.GrossNotional.Amount.Equal(expectedCost.GrossNotional.Amount) ||
		!ra.FeeCost.Fee.Amount.Equal(expectedCost.Fee.Amount) {
		return fmt.Errorf("risk assessment fee/notional (%s,%s) disagrees with policy schedule (%s,%s)",
			ra.FeeCost.GrossNotional.Amount, ra.FeeCost.Fee.Amount,
			expectedCost.GrossNotional.Amount, expectedCost.Fee.Amount)
	}
	expectedPreNAV := domain.RoundMoney(preExactNAV)
	expectedPostNAV := domain.RoundMoney(postExactNAV)
	if !ra.PreTrade.Exposure.NAV.Amount.Equal(expectedPreNAV) ||
		!ra.PostTrade.Exposure.NAV.Amount.Equal(expectedPostNAV) {
		return fmt.Errorf("risk assessment NAVs (%s -> %s) disagree with independent valuation (%s -> %s)",
			ra.PreTrade.Exposure.NAV.Amount, ra.PostTrade.Exposure.NAV.Amount, expectedPreNAV, expectedPostNAV)
	}
	if !ra.PostTrade.Exposure.CashWeight.Equal(postCashW) {
		return fmt.Errorf("risk assessment post cash weight %s != independent %s",
			ra.PostTrade.Exposure.CashWeight, postCashW)
	}
	for _, asset := range domain.DefaultUniverse() {
		if asset.ID == domain.AssetCashINR {
			continue
		}
		if !ra.PostTrade.Exposure.AssetWeights[asset.ID].Equal(postAssetW[asset.ID]) {
			return fmt.Errorf("risk assessment post weight for %s (%s) != independent %s",
				asset.ID, ra.PostTrade.Exposure.AssetWeights[asset.ID], postAssetW[asset.ID])
		}
	}
	return nil
}

func evaluatePolicyRules(
	tp domain.TradeProposal,
	policy Policy,
	ra risk.RiskAssessment,
	cost domain.TransactionCostResult,
	priorTickGross decimal.Decimal,
	preExactNAV decimal.Decimal,
	preAssetW map[domain.AssetID]decimal.Decimal,
	preCashW decimal.Decimal,
	preCatW map[domain.AssetCategory]decimal.Decimal,
	postAssetW map[domain.AssetID]decimal.Decimal,
	postCashW decimal.Decimal,
	postCatW map[domain.AssetCategory]decimal.Decimal,
) []RuleViolation {
	violations := make([]RuleViolation, 0)

	// 1. Restricted / Prohibited Assets and Risk-Tolerance Suitability.
	// Note: BUYING restricted/over-tier instruments is always rejected; SELLING a
	// passively held / newly restricted holding to exit/reduce it is allowed.
	asset, _ := domain.LookupAsset(tp.AssetID)
	if tp.Side == domain.SideBuy {
		if _, restricted := policy.RestrictedAssets[tp.AssetID]; restricted {
			violations = append(violations, RuleViolation{
				RuleCode: RuleRestrictedAsset,
				AssetID:  tp.AssetID,
				Message:  fmt.Sprintf("cannot BUY restricted asset %s", tp.AssetID),
			})
		} else if maxTier, err := policy.RiskProfile.MaxAllowedRiskTier(); err == nil && asset.RiskTier > maxTier {
			violations = append(violations, RuleViolation{
				RuleCode: RuleRiskTierUnsuitable,
				AssetID:  tp.AssetID,
				Limit:    fmt.Sprintf("tier <= %d", maxTier),
				Actual:   fmt.Sprintf("tier %d", asset.RiskTier),
				Message:  fmt.Sprintf("cannot BUY %s (risk tier %d exceeds %s ceiling %d)", tp.AssetID, asset.RiskTier, policy.RiskProfile, maxTier),
			})
		}
	}

	// 2. Minimum Cash Reserve (passive-drift safe: if already below floor, block trades that lower cash).
	if postCashW.LessThan(policy.MinCashWeight) {
		if !(preCashW.LessThan(policy.MinCashWeight) && postCashW.GreaterThan(preCashW)) {
			violations = append(violations, RuleViolation{
				RuleCode: RuleMinCashReserve,
				AssetID:  domain.AssetCashINR,
				Limit:    policy.MinCashWeight.StringFixed(domain.ScaleWeight),
				Actual:   postCashW.StringFixed(domain.ScaleWeight),
				Message:  fmt.Sprintf("post-trade cash weight %s below min_cash_weight %s", postCashW.StringFixed(domain.ScaleWeight), policy.MinCashWeight.StringFixed(domain.ScaleWeight)),
			})
		}
	}

	// 3. Single-Asset Concentration Limit (canonical universe order, passive-drift aware).
	for _, a := range domain.DefaultUniverse() {
		if a.ID == domain.AssetCashINR {
			continue
		}
		postW := postAssetW[a.ID]
		preW := preAssetW[a.ID]
		if postW.GreaterThan(policy.MaxSingleAssetWeight) {
			if !(preW.GreaterThan(policy.MaxSingleAssetWeight) && postW.LessThan(preW) && tp.AssetID == a.ID && tp.Side == domain.SideSell) {
				violations = append(violations, RuleViolation{
					RuleCode: RuleMaxSingleAsset,
					AssetID:  a.ID,
					Limit:    policy.MaxSingleAssetWeight.StringFixed(domain.ScaleWeight),
					Actual:   postW.StringFixed(domain.ScaleWeight),
					Message:  fmt.Sprintf("post-trade %s weight %s exceeds max_single_asset_weight %s", a.ID, postW.StringFixed(domain.ScaleWeight), policy.MaxSingleAssetWeight.StringFixed(domain.ScaleWeight)),
				})
			}
		}
	}

	// 4. Asset-Class Min/Max Bounds (accounting for ADR-014 R-02 1-bps tolerance strictly at 1.000000 ceiling).
	catChecks := []struct {
		cat  domain.AssetCategory
		minW decimal.Decimal
		maxW decimal.Decimal
	}{
		{domain.CategoryEquity, policy.MinEquityWeight, policy.MaxEquityWeight},
		{domain.CategoryBond, policy.MinBondWeight, policy.MaxBondWeight},
		{domain.CategoryGold, policy.MinGoldWeight, policy.MaxGoldWeight},
	}
	for _, chk := range catChecks {
		preW := preCatW[chk.cat]
		postW := postCatW[chk.cat]
		effMax := chk.maxW
		if effMax.Equal(oneDecimal) {
			effMax = oneDecimal.Add(weightSumTol)
		}
		if postW.GreaterThan(effMax) {
			if !(preW.GreaterThan(effMax) && postW.LessThan(preW)) {
				violations = append(violations, RuleViolation{
					RuleCode: RuleAssetClassBounds,
					Limit:    chk.maxW.StringFixed(domain.ScaleWeight),
					Actual:   postW.StringFixed(domain.ScaleWeight),
					Message:  fmt.Sprintf("post-trade %s weight %s exceeds max %s", chk.cat, postW.StringFixed(domain.ScaleWeight), chk.maxW.StringFixed(domain.ScaleWeight)),
				})
			}
		}
		if postW.LessThan(chk.minW) {
			if !(preW.LessThan(chk.minW) && postW.GreaterThan(preW)) {
				violations = append(violations, RuleViolation{
					RuleCode: RuleAssetClassBounds,
					Limit:    chk.minW.StringFixed(domain.ScaleWeight),
					Actual:   postW.StringFixed(domain.ScaleWeight),
					Message:  fmt.Sprintf("post-trade %s weight %s below min %s", chk.cat, postW.StringFixed(domain.ScaleWeight), chk.minW.StringFixed(domain.ScaleWeight)),
				})
			}
		}
	}

	// 5. Max Drawdown Guardrail (DOMAIN_MODEL §5 #1 & TESTING_STRATEGY §3):
	// When current drawdown exceeds MaxDrawdownLimit, block risk-increasing buys
	// (Equity/Gold/RiskTier>=3 or vol-increasing buys) while permitting risk-reducing shifts.
	if ra.PostTrade.CurrentDrawdown.GreaterThan(policy.MaxDrawdownLimit) {
		isSafeReduction := tp.Side == domain.SideSell ||
			(ra.IsRiskReducing && asset.Category != domain.CategoryEquity && asset.Category != domain.CategoryGold && asset.RiskTier <= 2)
		if !isSafeReduction {
			violations = append(violations, RuleViolation{
				RuleCode: RuleMaxDrawdownGuardrail,
				AssetID:  tp.AssetID,
				Limit:    policy.MaxDrawdownLimit.StringFixed(domain.ScaleMetric),
				Actual:   ra.PostTrade.CurrentDrawdown.StringFixed(domain.ScaleMetric),
				Message:  fmt.Sprintf("active drawdown %s exceeds guardrail %s; risk-increasing %s %s blocked", ra.PostTrade.CurrentDrawdown.StringFixed(domain.ScaleMetric), policy.MaxDrawdownLimit.StringFixed(domain.ScaleMetric), tp.Side, tp.AssetID),
			})
		}
	}

	// 6. Max Annual Volatility Ceiling (when >= 2 return observations are available).
	if ra.PostTrade.VolatilityAvailable && ra.PostTrade.Volatility.AnnualizedVolatility.GreaterThan(policy.MaxAnnualVolatility) {
		preAbove := ra.PreTrade.VolatilityAvailable && ra.PreTrade.Volatility.AnnualizedVolatility.GreaterThan(policy.MaxAnnualVolatility)
		strictlyLower := ra.PreTrade.VolatilityAvailable && ra.PostTrade.Volatility.AnnualizedVolatility.LessThan(ra.PreTrade.Volatility.AnnualizedVolatility)
		if !(preAbove && strictlyLower) {
			violations = append(violations, RuleViolation{
				RuleCode: RuleMaxAnnualVolatility,
				AssetID:  tp.AssetID,
				Limit:    policy.MaxAnnualVolatility.StringFixed(domain.ScaleMetric),
				Actual:   ra.PostTrade.Volatility.AnnualizedVolatility.StringFixed(domain.ScaleMetric),
				Message:  fmt.Sprintf("post-trade annualized volatility %s exceeds limit %s", ra.PostTrade.Volatility.AnnualizedVolatility.StringFixed(domain.ScaleMetric), policy.MaxAnnualVolatility.StringFixed(domain.ScaleMetric)),
			})
		}
	}

	// 7. Max Order Size and Tick Turnover Ratio.
	if preExactNAV.IsPositive() {
		orderRatio := domain.RoundWeight(cost.GrossNotional.Amount.DivRound(preExactNAV, domain.IntermediateDivisionPrecision))
		if orderRatio.GreaterThan(policy.MaxOrderNotionalRatio) {
			violations = append(violations, RuleViolation{
				RuleCode: RuleMaxOrderSize,
				AssetID:  tp.AssetID,
				Limit:    policy.MaxOrderNotionalRatio.StringFixed(domain.ScaleWeight),
				Actual:   orderRatio.StringFixed(domain.ScaleWeight),
				Message:  fmt.Sprintf("order notional ratio %s exceeds MaxOrderNotionalRatio %s", orderRatio.StringFixed(domain.ScaleWeight), policy.MaxOrderNotionalRatio.StringFixed(domain.ScaleWeight)),
			})
		}
		cumRatio := domain.RoundWeight(priorTickGross.Add(cost.GrossNotional.Amount).DivRound(preExactNAV, domain.IntermediateDivisionPrecision))
		if cumRatio.GreaterThan(policy.MaxTickTurnoverRatio) {
			violations = append(violations, RuleViolation{
				RuleCode: RuleMaxTurnover,
				AssetID:  tp.AssetID,
				Limit:    policy.MaxTickTurnoverRatio.StringFixed(domain.ScaleWeight),
				Actual:   cumRatio.StringFixed(domain.ScaleWeight),
				Message:  fmt.Sprintf("cumulative tick turnover ratio %s exceeds MaxTickTurnoverRatio %s", cumRatio.StringFixed(domain.ScaleWeight), policy.MaxTickTurnoverRatio.StringFixed(domain.ScaleWeight)),
			})
		}
	}

	return violations
}
