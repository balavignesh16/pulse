package seed

import (
	"fmt"
	"math/rand/v2"
	"sort"

	"github.com/shopspring/decimal"
	"pulse/src/pkg/domain"
)

const (
	// DefaultSeed fixes the deterministic generator seed for reproducible 50-client creation.
	DefaultSeed uint64 = 20261204
	// ExpectedClientCount is the required number of distinct managed client accounts.
	ExpectedClientCount = 50
)

// ClientRestriction captures validated investment limits and excluded assets for a client.
type ClientRestriction struct {
	MaxEquityWeight      decimal.Decimal
	MinCashWeight        decimal.Decimal
	MaxSingleAssetWeight decimal.Decimal
	MaxDrawdownLimit     decimal.Decimal
	MaxAnnualVolatility  decimal.Decimal
	RestrictedAssets     []RestrictedAsset
}

// RestrictedAsset pairs a prohibited asset ID with a deterministic policy reason.
type RestrictedAsset struct {
	AssetID domain.AssetID
	Reason  string
}

// ClientSeed bundles a synthetic client's profile, restrictions, initial portfolio,
// and target allocations.
type ClientSeed struct {
	Client            domain.Client
	Restrictions      ClientRestriction
	PortfolioID       string
	InitialPortfolio  domain.Portfolio
	TargetAllocations domain.AllocationWeights
}

// Dataset represents the full deterministic baseline seed dataset for PULSE.
type Dataset struct {
	Seed    uint64
	Assets  []domain.Asset
	Clients []ClientSeed
}

// GenerateDefaultDataset builds the deterministic 8-asset, 50-client baseline dataset
// using DefaultSeed.
func GenerateDefaultDataset() (Dataset, error) {
	return GenerateDataset(DefaultSeed)
}

// GenerateDataset deterministically produces 8 registered assets and 50 distinct synthetic
// client accounts with varied objectives, risk profiles, restrictions, initial INR cash
// portfolios, and target allocations. Zero personal data is used.
func GenerateDataset(seed uint64) (Dataset, error) {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	assets := domain.DefaultUniverse()
	catalog := domain.DefaultUniverseMap()

	clients := make([]ClientSeed, 0, ExpectedClientCount)
	for idx := 1; idx <= ExpectedClientCount; idx++ {
		cs, err := buildClientSeed(idx, rng, catalog)
		if err != nil {
			return Dataset{}, fmt.Errorf("generate client %03d: %w", idx, err)
		}
		clients = append(clients, cs)
	}

	return Dataset{
		Seed:    seed,
		Assets:  assets,
		Clients: clients,
	}, nil
}

func bpsToWeight(bps int64) decimal.Decimal {
	return decimal.New(bps, -4).RoundBank(domain.ScaleWeight)
}

func buildClientSeed(idx int, rng *rand.Rand, catalog map[domain.AssetID]domain.Asset) (ClientSeed, error) {
	clientID := fmt.Sprintf("CLIENT-%03d", idx)
	portfolioID := fmt.Sprintf("PORT-%s", clientID)

	// Deterministic initial cash between 5,00,000.00 INR and 1,00,00,000.00 INR in 50,000 INR steps.
	cashSteps := int64(10 + rng.IntN(191)) // [10, 200] * 50,000 = [500k, 10M]
	initialCash := domain.NewINR(decimal.NewFromInt(cashSteps * 50000).RoundBank(domain.ScaleMoney))

	archetype := (idx - 1) % 5
	var (
		label            string
		objective        domain.InvestmentObjective
		riskProfile      domain.RiskProfile
		maxEquityBps     int64
		minCashBps       int64
		maxSingleBps     int64
		maxDrawdownBps   int64
		maxVolBps        int64
		baseAllocBps     map[domain.AssetID]int64
		extraExclusionID domain.AssetID
		extraReason      string
	)

	switch archetype {
	case 0: // Conservative Preservation (RiskTier <= 2 only)
		label = "Conservative Preservation"
		objective = domain.ObjectivePreservation
		riskProfile = domain.RiskConservative
		maxEquityBps = 0
		minCashBps = 1500
		maxSingleBps = 6000
		maxDrawdownBps = 800 + int64(rng.IntN(5))*100 // 8%..12%
		maxVolBps = 800 + int64(rng.IntN(3))*100      // 8%..10%
		cashBps := int64(2000 + rng.IntN(3)*500)      // 20%..30%
		corpBps := int64(1000)
		if idx%2 == 0 {
			corpBps = 0
			extraExclusionID = domain.AssetHighGradeCorpBond
			extraReason = "client mandate restricts corporate credit exposure"
		}
		medGovBps := int64(2000)
		shortGovBps := 10000 - cashBps - corpBps - medGovBps
		baseAllocBps = map[domain.AssetID]int64{
			domain.AssetShortGovBond:      shortGovBps,
			domain.AssetMediumGovBond:     medGovBps,
			domain.AssetHighGradeCorpBond: corpBps,
			domain.AssetCashINR:           cashBps,
		}
	case 1: // Moderate Income (RiskTier <= 3)
		label = "Moderate Income"
		objective = domain.ObjectiveIncome
		riskProfile = domain.RiskModerate
		maxEquityBps = 3500
		minCashBps = 1000
		maxSingleBps = 3500
		maxDrawdownBps = 1400 + int64(rng.IntN(5))*100
		maxVolBps = 1200 + int64(rng.IntN(4))*100
		eqBroad := int64(1000 + rng.IntN(2)*500)
		eqLarge := int64(1500)
		goldBps := int64(500)
		if idx%10 == 7 {
			goldBps = 0
			extraExclusionID = domain.AssetGold
			extraReason = "client excludes commodity exposure"
		}
		cashBps := int64(1500)
		shortGov := int64(2500)
		corpBps := int64(1500)
		medGov := 10000 - eqBroad - eqLarge - goldBps - cashBps - shortGov - corpBps
		baseAllocBps = map[domain.AssetID]int64{
			domain.AssetBroadMarketEquity: eqBroad,
			domain.AssetLargeCapEquity:    eqLarge,
			domain.AssetShortGovBond:      shortGov,
			domain.AssetMediumGovBond:     medGov,
			domain.AssetHighGradeCorpBond: corpBps,
			domain.AssetGold:              goldBps,
			domain.AssetCashINR:           cashBps,
		}
	case 2: // Balanced Core (RiskTier <= 3)
		label = "Balanced Core"
		objective = domain.ObjectiveBalanced
		riskProfile = domain.RiskBalanced
		maxEquityBps = 5500
		minCashBps = 800
		maxSingleBps = 3500
		maxDrawdownBps = 1800 + int64(rng.IntN(5))*100
		maxVolBps = 1600 + int64(rng.IntN(4))*100
		eqBroad := int64(2500)
		eqLarge := int64(2000 + rng.IntN(2)*500)
		goldBps := int64(1000)
		if idx%2 == 0 {
			goldBps = 500
		}
		cashBps := int64(1000)
		shortGov := int64(1500)
		corpBps := int64(1000)
		medGov := 10000 - eqBroad - eqLarge - goldBps - cashBps - shortGov - corpBps
		baseAllocBps = map[domain.AssetID]int64{
			domain.AssetBroadMarketEquity: eqBroad,
			domain.AssetLargeCapEquity:    eqLarge,
			domain.AssetShortGovBond:      shortGov,
			domain.AssetMediumGovBond:     medGov,
			domain.AssetHighGradeCorpBond: corpBps,
			domain.AssetGold:              goldBps,
			domain.AssetCashINR:           cashBps,
		}
	case 3: // Growth Multi-Asset (RiskTier <= 4)
		label = "Growth Multi-Asset"
		objective = domain.ObjectiveGrowth
		riskProfile = domain.RiskGrowth
		maxEquityBps = 7500
		minCashBps = 500
		maxSingleBps = 4000
		maxDrawdownBps = 2500 + int64(rng.IntN(6))*100
		maxVolBps = 2200 + int64(rng.IntN(5))*100
		eqBroad := int64(2500 + rng.IntN(2)*500)
		eqLarge := int64(2500)
		eqMid := int64(1500)
		goldBps := int64(500)
		if idx%2 == 0 {
			goldBps = 0
			extraExclusionID = domain.AssetGold
			extraReason = "growth mandate focuses on financial assets only"
		}
		cashBps := int64(800)
		medGov := int64(1200)
		corpBps := 10000 - eqBroad - eqLarge - eqMid - goldBps - cashBps - medGov
		baseAllocBps = map[domain.AssetID]int64{
			domain.AssetBroadMarketEquity: eqBroad,
			domain.AssetLargeCapEquity:    eqLarge,
			domain.AssetMidCapEquity:      eqMid,
			domain.AssetMediumGovBond:     medGov,
			domain.AssetHighGradeCorpBond: corpBps,
			domain.AssetGold:              goldBps,
			domain.AssetCashINR:           cashBps,
		}
	default: // Aggressive Growth (RiskTier <= 5)
		label = "Aggressive Equity Growth"
		objective = domain.ObjectiveGrowth
		riskProfile = domain.RiskAggressive
		maxEquityBps = 9000
		minCashBps = 300
		maxSingleBps = 4500
		maxDrawdownBps = 3200 + int64(rng.IntN(7))*100
		maxVolBps = 2800 + int64(rng.IntN(7))*100
		eqBroad := int64(3000 + rng.IntN(2)*500)
		eqLarge := int64(2500)
		eqMid := int64(2500)
		goldBps := int64(500)
		if idx%10 == 5 {
			goldBps = 0
			extraExclusionID = domain.AssetGold
			extraReason = "aggressive equity mandate excludes gold"
		}
		cashBps := int64(500)
		corpBps := 10000 - eqBroad - eqLarge - eqMid - goldBps - cashBps
		baseAllocBps = map[domain.AssetID]int64{
			domain.AssetBroadMarketEquity: eqBroad,
			domain.AssetLargeCapEquity:    eqLarge,
			domain.AssetMidCapEquity:      eqMid,
			domain.AssetHighGradeCorpBond: corpBps,
			domain.AssetGold:              goldBps,
			domain.AssetCashINR:           cashBps,
		}
	}

	client := domain.Client{
		ID:           clientID,
		Name:         fmt.Sprintf("Synthetic Account %03d (%s)", idx, label),
		Objective:    objective,
		RiskProfile:  riskProfile,
		BaseCurrency: domain.CurrencyINR,
		HorizonTicks: domain.SimulationTotalTicks,
	}
	if err := client.Validate(); err != nil {
		return ClientSeed{}, err
	}

	maxTier, err := riskProfile.MaxAllowedRiskTier()
	if err != nil {
		return ClientSeed{}, err
	}

	restrictedMap := make(map[domain.AssetID]string)
	for assetID, asset := range catalog {
		if assetID == domain.AssetCashINR {
			continue
		}
		if asset.RiskTier > maxTier {
			restrictedMap[assetID] = fmt.Sprintf("risk tier %d exceeds %s max tier %d", asset.RiskTier, riskProfile, maxTier)
		}
	}
	if extraExclusionID != "" && extraExclusionID != domain.AssetCashINR {
		if _, exists := restrictedMap[extraExclusionID]; !exists {
			restrictedMap[extraExclusionID] = extraReason
		}
	}

	restrictedList := make([]RestrictedAsset, 0, len(restrictedMap))
	for assetID, reason := range restrictedMap {
		restrictedList = append(restrictedList, RestrictedAsset{AssetID: assetID, Reason: reason})
	}
	sort.Slice(restrictedList, func(i, j int) bool {
		return restrictedList[i].AssetID < restrictedList[j].AssetID
	})

	weights := make(domain.AllocationWeights, len(baseAllocBps))
	for assetID, bps := range baseAllocBps {
		if bps == 0 {
			continue
		}
		if _, blocked := restrictedMap[assetID]; blocked {
			return ClientSeed{}, fmt.Errorf("client %s allocates %d bps to restricted asset %s", clientID, bps, assetID)
		}
		weights[assetID] = bpsToWeight(bps)
	}
	if err := weights.Validate(); err != nil {
		return ClientSeed{}, fmt.Errorf("client %s target weights: %w", clientID, err)
	}

	restrictions := ClientRestriction{
		MaxEquityWeight:      bpsToWeight(maxEquityBps),
		MinCashWeight:        bpsToWeight(minCashBps),
		MaxSingleAssetWeight: bpsToWeight(maxSingleBps),
		MaxDrawdownLimit:     bpsToWeight(maxDrawdownBps).RoundBank(domain.ScaleMetric),
		MaxAnnualVolatility:  bpsToWeight(maxVolBps).RoundBank(domain.ScaleMetric),
		RestrictedAssets:     restrictedList,
	}

	if err := validateSeedConsistency(client, restrictions, weights, catalog); err != nil {
		return ClientSeed{}, err
	}

	portfolio := domain.Portfolio{
		ClientID:       clientID,
		BaseCurrency:   domain.CurrencyINR,
		Cash:           initialCash,
		Positions:      map[domain.AssetID]domain.Position{},
		AccountVersion: 0,
	}
	if err := portfolio.Validate(); err != nil {
		return ClientSeed{}, err
	}

	return ClientSeed{
		Client:            client,
		Restrictions:      restrictions,
		PortfolioID:       portfolioID,
		InitialPortfolio:  portfolio,
		TargetAllocations: weights,
	}, nil
}

func validateSeedConsistency(
	client domain.Client,
	r ClientRestriction,
	w domain.AllocationWeights,
	catalog map[domain.AssetID]domain.Asset,
) error {
	equitySum := decimal.Zero
	cashW := decimal.Zero
	for assetID, weight := range w {
		asset := catalog[assetID]
		if asset.Category == domain.CategoryEquity {
			equitySum = equitySum.Add(weight)
		}
		if assetID == domain.AssetCashINR {
			cashW = weight
			continue
		}
		if weight.GreaterThan(r.MaxSingleAssetWeight) {
			return fmt.Errorf("client %s target %s=%s exceeds max single asset %s", client.ID, assetID, weight.String(), r.MaxSingleAssetWeight.String())
		}
	}
	if equitySum.GreaterThan(r.MaxEquityWeight) {
		return fmt.Errorf("client %s equity target %s exceeds max equity %s", client.ID, equitySum.String(), r.MaxEquityWeight.String())
	}
	if cashW.LessThan(r.MinCashWeight) {
		return fmt.Errorf("client %s cash target %s below min cash %s", client.ID, cashW.String(), r.MinCashWeight.String())
	}
	return nil
}
