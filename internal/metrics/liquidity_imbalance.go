// Метрика 23 "Liquidity imbalance"
// Перекос ликвидности в полосе вокруг текущей цены: сверху против снизу
// Сверху в полосе лежит ETH, снизу — USDC. Покупка ETH съедает верх и толкает цену вверх, продажа съедает низ и толкает цену вниз
// Число от -1 до +1: +1 — вся ликвидность сверху, -1 — вся снизу, 0 — поровну

package metrics

// LiquidityImbalance = (сверху - снизу) / (сверху + снизу)
// aboveUSD — доллары выше текущей цены, belowUSD — доллары ниже
// ok = false, если в полосе нет ни того ни другого и делить не на что
func LiquidityImbalance(aboveUSD, belowUSD float64) (imbalance float64, ok bool) {
	total := aboveUSD + belowUSD
	if total <= 0 {
		return 0, false
	}
	return (aboveUSD - belowUSD) / total, true
}
