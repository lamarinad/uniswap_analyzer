package metrics

import (
	"math"
	"math/big"
	"testing"
)

func TestCapitalInRangeSymmetric(t *testing.T) {
	// тик 0, позиция -100..100: USDC и ETH в долларах совпадают
	sqrt := new(big.Int).Lsh(big.NewInt(1), 96)
	L := big.NewInt(1_000_000_000_000_000_000)
	got := CapitalInRange(sqrt, 0, 1e12, []RangePosition{{TickLower: -100, TickUpper: 100, Liquidity: L}})

	s := math.Pow(1.0001, 50)
	part := 1 - 1/s
	if !closeTo(got.WETH, part) || !closeTo(got.USDC, part*1e12) || !closeTo(got.TotalUSD, 2*part*1e12) {
		t.Fatalf("got %+v, want part %g", got, part)
	}
	if got.Positions != 1 || got.Liquidity.Cmp(L) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestCapitalInRangeSkipsOutside(t *testing.T) {
	sqrt := new(big.Int).Lsh(big.NewInt(1), 96)
	L := big.NewInt(1_000_000_000_000_000_000)
	positions := []RangePosition{
		{TickLower: -100, TickUpper: 0, Liquidity: L},   // верхняя граница равна тику: уже вне диапазона
		{TickLower: 10, TickUpper: 20, Liquidity: L},    // целиком ниже цены
		{TickLower: -50, TickUpper: 50, Liquidity: nil}, // без L
	}
	got := CapitalInRange(sqrt, 0, 1e12, positions)
	if got.Positions != 0 || got.TotalUSD != 0 || got.Liquidity.Sign() != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestInRangeShare(t *testing.T) {
	share, ok := InRangeShare(25, 100)
	if !ok || !closeTo(share, 0.25) {
		t.Fatalf("share %g ok %v", share, ok)
	}
	if _, ok := InRangeShare(1, 0); ok {
		t.Fatal("нулевой TVL")
	}
}

func TestLiquidityAgrees(t *testing.T) {
	active := big.NewInt(1000)
	if !LiquidityAgrees(big.NewInt(960), active, 0.05) {
		t.Fatal("4% должно сойтись")
	}
	if LiquidityAgrees(big.NewInt(900), active, 0.05) {
		t.Fatal("10% не должно сойтись")
	}
	if LiquidityAgrees(big.NewInt(1000), big.NewInt(0), 0.05) {
		t.Fatal("нулевая L пула")
	}
}
