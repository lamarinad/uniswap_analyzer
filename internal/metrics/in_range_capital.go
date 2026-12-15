// Метрика 24 "Доля капитала in range"
// Какая часть TVL лежит в позициях, чей диапазон включает текущую цену
// Только эти позиции получают комиссию. Позиция в диапазоне, когда нижний тик не выше текущего, а верхний — выше
// В такой позиции от нижней границы до цены лежит WETH, от цены до верхней — USDC. Несобранные комиссии в сумму не входят

package metrics

import "math/big"

// RangePosition — живая позиция пула: границы диапазона и ее ликвидность L
type RangePosition struct {
	TickLower int32
	TickUpper int32
	Liquidity *big.Int
}

// InRangeCapital — деньги позиций, внутри диапазона которых текущая цена
type InRangeCapital struct {
	USDC      float64
	WETH      float64
	WETHinUSD float64
	TotalUSD  float64
	Liquidity *big.Int // сумма L этих позиций, чтобы сверить со значением пула
	Positions int
}

// CapitalInRange складывает монеты позиций, чей диапазон включает tick
func CapitalInRange(sqrtPriceX96 *big.Int, tick int32, ethPriceUSDC float64, positions []RangePosition) InRangeCapital {
	sum0 := new(big.Int)
	sum1 := new(big.Int)
	sumL := new(big.Int)
	n := 0
	for _, p := range positions {
		if p.Liquidity == nil || p.Liquidity.Sign() <= 0 || p.TickLower > tick || p.TickUpper <= tick {
			continue
		}
		sqrtLo := sqrtAtTick(p.TickLower)
		sqrtHi := sqrtAtTick(p.TickUpper)
		// погрешность степени 1.0001 не должна уводить границу за текущую цену
		if sqrtLo.Cmp(sqrtPriceX96) > 0 {
			sqrtLo = new(big.Int).Set(sqrtPriceX96)
		}
		if sqrtHi.Cmp(sqrtPriceX96) < 0 {
			sqrtHi = new(big.Int).Set(sqrtPriceX96)
		}
		sum1.Add(sum1, token1(p.Liquidity, sqrtLo, sqrtPriceX96))
		sum0.Add(sum0, token0(p.Liquidity, sqrtPriceX96, sqrtHi))
		sumL.Add(sumL, p.Liquidity)
		n++
	}
	usdc := toFloat(sum0, 1e6)
	weth := toFloat(sum1, 1e18)
	wethUSD := weth * ethPriceUSDC
	return InRangeCapital{
		USDC:      usdc,
		WETH:      weth,
		WETHinUSD: wethUSD,
		TotalUSD:  usdc + wethUSD,
		Liquidity: sumL,
		Positions: n,
	}
}

// InRangeShare = деньги в диапазоне / TVL
// ok = false, если TVL нулевой и делить не на что
func InRangeShare(inRangeUSD, tvlUSD float64) (share float64, ok bool) {
	if tvlUSD <= 0 {
		return 0, false
	}
	return inRangeUSD / tvlUSD, true
}

// LiquidityAgrees — сумма L позиций близка к активной ликвидности пула
// rel — допустимая относительная разница, 0.05 = 5%
func LiquidityAgrees(sum, active *big.Int, rel float64) bool {
	if sum == nil || active == nil || active.Sign() <= 0 || rel < 0 {
		return false
	}
	diff := new(big.Int).Sub(sum, active)
	diff.Abs(diff)
	limit := new(big.Float).SetPrec(256).SetInt(active)
	limit.Mul(limit, big.NewFloat(rel))
	limInt, _ := limit.Int(nil)
	return diff.Cmp(limInt) <= 0
}
