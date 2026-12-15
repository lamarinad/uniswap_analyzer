// Метрика 22 "Ликвидность около текущей цены"
// Сколько USDC и ETH пул держит в узкой полосе вокруг текущей цены, и сколько это в долларах
// Ниже текущей цены в полосе лежит USDC, выше — WETH: это глубина ближайшего движения

package metrics

import (
	"math"
	"math/big"
	"sort"
)

// TickLiquidity — скачок активной ликвидности на одном тике (как liquidityNet у пула)
type TickLiquidity struct {
	Tick int32
	Net  *big.Int
}

// NearLiquidity — монеты пула внутри полосы
type NearLiquidity struct {
	USDC      float64 // USDC ниже текущей цены, внутри полосы
	WETH      float64 // ETH выше текущей цены, внутри полосы
	WETHinUSD float64
	TotalUSD  float64
	Ticks     int // сколько занятых тиков попало в полосу
}

// BandTicks — диапазон тиков, который с запасом накрывает цены от P*(1-pct) до P*(1+pct)
func BandTicks(currentTick int32, pct float64) (low, high int32) {
	step := math.Log(1.0001)
	// ETH дороже — тик меньше, ETH дешевле — тик больше
	low = int32(math.Floor(float64(currentTick)-math.Log(1+pct)/step)) - 1
	high = int32(math.Ceil(float64(currentTick)-math.Log(1-pct)/step)) + 1
	return low, high
}

// NearbyLiquidity: pct — половина ширины полосы (0.01 = +/-1%), ethPriceUSDC — текущая цена 1 ETH
func NearbyLiquidity(sqrtPriceX96, activeL *big.Int, steps []TickLiquidity, pct, ethPriceUSDC float64) NearLiquidity {
	sqrtLo, sqrtHi := bandSqrts(sqrtPriceX96, pct)
	L := new(big.Int).Set(activeL)

	type bound struct {
		sqrt *big.Int
		net  *big.Int
	}
	var bounds []bound
	for _, s := range steps {
		if s.Net == nil {
			continue
		}
		sqrtTick := sqrtAtTick(s.Tick)
		if sqrtTick.Cmp(sqrtLo) <= 0 || sqrtTick.Cmp(sqrtHi) >= 0 {
			continue
		}
		bounds = append(bounds, bound{sqrt: sqrtTick, net: s.Net})
		// ниже этого тика его скачок в L еще не входит, а в активной L на текущей цене — уже входит
		if sqrtTick.Cmp(sqrtPriceX96) <= 0 {
			L.Sub(L, s.Net)
		}
	}
	sort.Slice(bounds, func(i, j int) bool { return bounds[i].sqrt.Cmp(bounds[j].sqrt) < 0 })

	sum0 := new(big.Int)
	sum1 := new(big.Int)
	cursor := sqrtLo
	for _, b := range bounds {
		addSegment(sum0, sum1, cursor, b.sqrt, sqrtPriceX96, L)
		L.Add(L, b.net)
		cursor = b.sqrt
	}
	addSegment(sum0, sum1, cursor, sqrtHi, sqrtPriceX96, L)

	usdc := toFloat(sum0, 1e6)
	weth := toFloat(sum1, 1e18)
	wethUSD := weth * ethPriceUSDC
	return NearLiquidity{
		USDC:      usdc,
		WETH:      weth,
		WETHinUSD: wethUSD,
		TotalUSD:  usdc + wethUSD,
		Ticks:     len(bounds),
	}
}

// bandSqrts — границы полосы в формате sqrtPriceX96
// меньший sqrt — это более дорогой ETH (верх полосы), больший sqrt — более дешевый ETH (низ полосы)
func bandSqrts(sqrt *big.Int, pct float64) (lo, hi *big.Int) {
	lo = scaleSqrt(sqrt, 1/math.Sqrt(1+pct))
	hi = scaleSqrt(sqrt, 1/math.Sqrt(1-pct))
	return lo, hi
}

func sqrtAtTick(tick int32) *big.Int {
	return scaleSqrt(new(big.Int).Lsh(big.NewInt(1), 96), math.Pow(1.0001, float64(tick)/2))
}

func scaleSqrt(sqrt *big.Int, factor float64) *big.Int {
	f := new(big.Float).SetPrec(256).SetInt(sqrt)
	f.Mul(f, new(big.Float).SetPrec(256).SetFloat64(factor))
	out, _ := f.Int(nil)
	return out
}

// addSegment добавляет монеты на отрезке постоянной L
// от меньшего sqrt к большему: до текущей цены это WETH (amount1), после — USDC (amount0)
func addSegment(sum0, sum1, sqrtA, sqrtB, sqrtCur, L *big.Int) {
	if sqrtB.Cmp(sqrtA) <= 0 || L.Sign() <= 0 {
		return
	}
	switch {
	case sqrtB.Cmp(sqrtCur) <= 0:
		sum1.Add(sum1, token1(L, sqrtA, sqrtB))
	case sqrtA.Cmp(sqrtCur) >= 0:
		sum0.Add(sum0, token0(L, sqrtA, sqrtB))
	default:
		sum1.Add(sum1, token1(L, sqrtA, sqrtCur))
		sum0.Add(sum0, token0(L, sqrtCur, sqrtB))
	}
}

func token0(L, sqrtA, sqrtB *big.Int) *big.Int {
	diff := new(big.Int).Sub(sqrtB, sqrtA)
	num := new(big.Int).Lsh(new(big.Int).Set(L), 96)
	num.Mul(num, diff)
	den := new(big.Int).Mul(sqrtA, sqrtB)
	return num.Quo(num, den)
}

func token1(L, sqrtA, sqrtB *big.Int) *big.Int {
	diff := new(big.Int).Sub(sqrtB, sqrtA)
	num := new(big.Int).Mul(L, diff)
	return num.Quo(num, new(big.Int).Lsh(big.NewInt(1), 96))
}
