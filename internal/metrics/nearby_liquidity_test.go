package metrics

import (
	"math"
	"math/big"
	"testing"
)

func TestNearbyLiquidityConstant(t *testing.T) {
	// сырая цена = 1 (тик 0): вся полоса на одной и той же L
	sqrt := new(big.Int).Lsh(big.NewInt(1), 96)
	L := big.NewInt(1_000_000_000_000_000_000) // 1e18
	got := NearbyLiquidity(sqrt, L, nil, 0.01, 1e12)

	usdc := (1 - math.Sqrt(0.99)) * 1e12
	weth := 1 - 1/math.Sqrt(1.01)
	if !closeTo(got.USDC, usdc) || !closeTo(got.WETH, weth) || !closeTo(got.WETHinUSD, weth*1e12) {
		t.Fatalf("got %+v, want usdc %g weth %g", got, usdc, weth)
	}
	if got.Ticks != 0 || !closeTo(got.TotalUSD, got.USDC+got.WETHinUSD) {
		t.Fatalf("got %+v", got)
	}
}

func TestNearbyLiquidityStopsAbove(t *testing.T) {
	// на тике 50 ликвидность кончается: USDC дальше этого тика уже нет, WETH не меняется
	sqrt := new(big.Int).Lsh(big.NewInt(1), 96)
	L := big.NewInt(1_000_000_000_000_000_000)
	steps := []TickLiquidity{{Tick: 50, Net: new(big.Int).Neg(L)}}
	got := NearbyLiquidity(sqrt, L, steps, 0.01, 1e12)

	s := math.Pow(1.0001, 25)
	usdc := (1 - 1/s) * 1e12
	weth := 1 - 1/math.Sqrt(1.01)
	if !closeTo(got.USDC, usdc) || !closeTo(got.WETH, weth) || got.Ticks != 1 {
		t.Fatalf("got %+v, want usdc %g weth %g", got, usdc, weth)
	}
}

func TestBandTicks(t *testing.T) {
	low, high := BandTicks(200_000, 0.01)
	if low > 200_000-90 || high < 200_000+90 || low < 200_000-120 || high > 200_000+120 {
		t.Fatalf("тики полосы +/-1%%: %d..%d", low, high)
	}
}

func closeTo(got, want float64) bool {
	if want == 0 {
		return math.Abs(got) < 1e-9
	}
	return math.Abs(got-want)/math.Abs(want) < 1e-6
}
