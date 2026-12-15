package metrics

import (
	"math/big"
	"testing"
)

func TestLiquidityDistribution(t *testing.T) {
	eth := func(n int64) *big.Int { return new(big.Int).Mul(big.NewInt(n), big.NewInt(1e18)) }
	usdc := func(n int64) *big.Int { return big.NewInt(n * 1e6) }

	changes := []LiquidityChange{
		{Added: true, TickLower: -50, TickUpper: 50, Amount0: usdc(1000), Amount1: eth(1)},  // задевает -100..100
		{Added: false, TickLower: 200, TickUpper: 300, Amount0: usdc(400), Amount1: eth(0)}, // целиком дешевле полосы
		{Added: true, TickLower: -300, TickUpper: -150, Amount0: usdc(0), Amount1: eth(2)},  // целиком дороже полосы
		{Added: false, TickLower: -10, TickUpper: 10, Amount0: usdc(0), Amount1: eth(0)},    // пустой Burn в полосе не считается
	}
	near, far := LiquidityDistribution(changes, -100, 100, 3000)

	if near.Adds != 1 || near.Removes != 0 || near.NetUSD != 1000+3000 {
		t.Fatalf("рядом: %+v", near)
	}
	if far.Adds != 1 || far.Removes != 1 || far.NetUSD != 2*3000-400 {
		t.Fatalf("далеко: %+v", far)
	}
	total := NetLiquidityFlow(changes, 3000)
	if near.NetUSD+far.NetUSD != total.NetUSD {
		t.Fatalf("сумма корзин %g, весь поток %g", near.NetUSD+far.NetUSD, total.NetUSD)
	}
}
