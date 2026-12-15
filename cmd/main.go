package main

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"os"
	"strings"
	"sync"
	"time"

	"trading/internal/blockchain"
	"trading/internal/exchanges"
	"trading/internal/metrics"
	"trading/internal/pool"
	"trading/internal/subgraph"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

// Uniswap V3 USDC/WETH
const poolAddress = "0x88e6A0c2dDD26FEEb64F039a2c41296FcB3f5640"

// ~12 сек на блок -> ~300 блоков ~= 1 час
const blocksPerHour = 300

// пункт 18: обмен от этого размера в USDC считаем крупным ("китом")
const whaleThresholdUSDC = 100_000

// пункт 22: полоса вокруг текущей цены, 0.01 = +/-1%
const nearbyBand = 0.01

// пункт 24: сабграф знает NFT-позиции и может отставать на блок-два, поэтому несколько процентов L допустимы
const inRangeLiqSlack = 0.05

func main() {
	loadEnvFile(".env")
	ctx := context.Background()

	client, err := blockchain.Connect()
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	poolAddr := common.HexToAddress(poolAddress)

	// первая волна: эти запросы друг от друга не зависят
	var (
		sqrtNow        *big.Int
		tickNow        int32
		priceErr       error
		activeLiq      *big.Int
		activeLiqErr   error
		spacing        int32
		spacingErr     error
		token0, token1 common.Address
		tokensErr      error
		feePips        uint32
		feeErr         error
		feeProtocol    uint8
		feeProtocolErr error
		header         *types.Header
		headerErr      error
		binance        exchanges.BidAsk
		binanceErr     error
		bybit          exchanges.BidAsk
		bybitErr       error
	)
	parallel(
		func() { sqrtNow, tickNow, priceErr = blockchain.PoolSlot0(ctx, client, poolAddr) },
		func() { activeLiq, activeLiqErr = blockchain.PoolLiquidity(ctx, client, poolAddr) },
		func() { spacing, spacingErr = blockchain.TickSpacing(ctx, client, poolAddr) },
		func() { token0, token1, tokensErr = blockchain.PoolTokens(ctx, client, poolAddr) },
		func() { feePips, feeErr = blockchain.PoolFee(ctx, client, poolAddr) },
		func() { feeProtocol, feeProtocolErr = blockchain.PoolFeeProtocol(ctx, client, poolAddr) },
		func() { header, headerErr = client.HeaderByNumber(ctx, nil) },
		func() { binance, binanceErr = exchanges.BinanceBidAsk(ctx, "ETHUSDC") },
		func() { bybit, bybitErr = exchanges.BybitBidAsk(ctx, "ETHUSDC") },
	)
	if headerErr != nil {
		log.Fatal(headerErr)
	}
	toBlock := header.Number.Uint64()
	fromBlock := toBlock - blocksPerHour
	hourStart := time.Unix(int64(header.Time), 0).Add(-time.Duration(blocksPerHour)*12*time.Second - 2*time.Minute)
	hourEnd := time.Unix(int64(header.Time), 0).Add(time.Minute)

	// вторая волна: каждому уже хватает ответа из первой
	var (
		tickNets                   []blockchain.TickNet
		tickNetsErr                error
		usdcRaw, wethRaw           *big.Int
		usdcErr, wethErr           error
		impacts                    []impactQuote
		impactErr                  error
		gasFees                    blockchain.RecentFees
		gasErr                     error
		swaps                      []blockchain.Swap
		swapsErr                   error
		liqEvents                  []blockchain.LiquidityEvent
		liqErr                     error
		binanceMin, bybitMin       []exchanges.MinutePrice
		binanceMinErr, bybitMinErr error
		rangePositions             []subgraph.Position
		rangeErr                   error
	)
	parallel(
		// тики для пунктов 22 и 23: полоса +/-1%
		func() {
			if priceErr != nil || activeLiqErr != nil || spacingErr != nil {
				return
			}
			low, high := metrics.BandTicks(tickNow, nearbyBand)
			tickNets, tickNetsErr = blockchain.TickLiquidityNets(ctx, client, poolAddr, low, high, spacing)
		},
		// для TVL: сколько монет лежит на адресе пула
		func() {
			if tokensErr != nil {
				return
			}
			parallel(
				func() { usdcRaw, usdcErr = blockchain.TokenBalance(ctx, client, token0, poolAddr) },
				func() { wethRaw, wethErr = blockchain.TokenBalance(ctx, client, token1, poolAddr) },
			)
		},
		// для пункта 14: на каждый размер сделки спрашиваем Quoter покупку и продажу
		func() {
			switch {
			case priceErr != nil:
				impactErr = fmt.Errorf("нет текущей цены: %w", priceErr)
			case tokensErr != nil:
				impactErr = fmt.Errorf("не удалось узнать монеты пула: %w", tokensErr)
			case feeErr != nil:
				impactErr = fmt.Errorf("не удалось узнать ставку комиссии: %w", feeErr)
			default:
				impacts, impactErr = quoteImpacts(ctx, client, token0, token1, feePips, sqrtNow)
			}
		},
		func() { gasFees, gasErr = blockchain.GasFees(ctx, client, header.Number) },
		func() { swaps, swapsErr = blockchain.FetchSwaps(ctx, client, poolAddr, fromBlock, toBlock) },
		func() {
			liqEvents, liqErr = blockchain.FetchLiquidityEvents(ctx, client, poolAddr, fromBlock, toBlock)
		},
		func() { binanceMin, binanceMinErr = exchanges.BinanceMinutePrices(ctx, "ETHUSDC", hourStart, hourEnd) },
		func() { bybitMin, bybitMinErr = exchanges.BybitMinutePrices(ctx, "ETHUSDC", hourStart, hourEnd) },
		// пункт 24: позиции, внутри диапазона которых текущая цена
		func() {
			if priceErr != nil {
				return
			}
			rangePositions, rangeErr = subgraph.InRangePositions(ctx, poolAddr, tickNow, os.Getenv("GRAPH_API_KEY"))
		},
	)
	if swapsErr != nil {
		log.Fatal(swapsErr)
	}
	liqChanges := make([]metrics.LiquidityChange, 0, len(liqEvents))
	for _, e := range liqEvents {
		liqChanges = append(liqChanges, metrics.LiquidityChange{
			Added: e.Added, TickLower: e.TickLower, TickUpper: e.TickUpper, Amount0: e.Amount0, Amount1: e.Amount1,
		})
	}

	amounts := make([]*big.Int, 0, len(swaps))
	// цена после последнего обмена в каждом блоке: обмены внутри одного блока (например, сэндвичи ботов)
	// мгновенно дергают цену туда-обратно и завышали бы волатильность
	var blockPrices []float64
	feeSwaps := make([]metrics.FeeSwap, 0, len(swaps))
	// для пункта 17: разные транзакции с обменами (в одной транзакции может быть несколько обменов)
	var txHashes []common.Hash
	seenTx := make(map[common.Hash]bool)
	for i, s := range swaps {
		amounts = append(amounts, s.Amount0)
		if !seenTx[s.TxHash] {
			seenTx[s.TxHash] = true
			txHashes = append(txHashes, s.TxHash)
		}

		price := pool.ETHPriceUSDC(s.SqrtPriceX96)
		feeSwaps = append(feeSwaps, metrics.FeeSwap{Amount0: s.Amount0, Amount1: s.Amount1, ETHPriceUSDC: price})
		if i > 0 && s.Block == swaps[i-1].Block {
			blockPrices[len(blockPrices)-1] = price
		} else {
			blockPrices = append(blockPrices, price)
		}
	}
	volume := metrics.VolumeUSDC(amounts)
	flow := metrics.BuySellUSDC(amounts)

	// для пункта 19: время блоков с обменами. Свечи бирж уже скачаны во второй волне
	var swapBlocks []uint64
	seenBlock := make(map[uint64]bool)
	for _, s := range swaps {
		if !seenBlock[s.Block] {
			seenBlock[s.Block] = true
			swapBlocks = append(swapBlocks, s.Block)
		}
	}
	// отправители транзакций и время блоков друг от друга не зависят
	var (
		txSenders    []common.Address
		sendersErr   error
		blockTime    map[uint64]uint64
		blockTimeErr error
	)
	parallel(
		func() { txSenders, sendersErr = blockchain.TxSenders(ctx, client, txHashes) },
		func() { blockTime, blockTimeErr = blockchain.BlockTimestamps(ctx, client, swapBlocks) },
	)
	var arbSwaps []metrics.ArbSwap
	var arbErr error
	switch {
	case feeErr != nil:
		arbErr = fmt.Errorf("нет комиссии пула: %w", feeErr)
	case blockTimeErr != nil:
		arbErr = fmt.Errorf("нет времени блоков: %w", blockTimeErr)
	case binanceMinErr != nil && bybitMinErr != nil:
		arbErr = fmt.Errorf("Binance: %v; Bybit: %v", binanceMinErr, bybitMinErr)
	default:
		// цена до обмена - цена после предыдущего; у первого обмена часа ее нет
		var prev float64
		for i, s := range swaps {
			price := pool.ETHPriceUSDC(s.SqrtPriceX96)
			if i > 0 {
				ext, ok := exchanges.ExternalMinutePrice(binanceMin, bybitMin, blockTime[s.Block])
				if ok {
					arbSwaps = append(arbSwaps, metrics.ArbSwap{
						Amount0: s.Amount0, PriceBefore: prev, PriceAfter: price, ExternalPrice: ext,
					})
				}
			}
			prev = price
		}
	}

	// выводим пул
	fmt.Printf("Пул USDC/WETH (Uniswap V3) %s\n", poolAddress)
	// вывыодим 1 пункт
	fmt.Println("Сейчас:")
	if priceErr != nil {
		fmt.Printf("1. Цена ETH: ошибка — %v\n", priceErr)
	} else {
		fmt.Printf("1. Цена ETH: %.2f USDC\n", pool.ETHPriceUSDC(sqrtNow))
	}
	// выводим 2 пункт
	fmt.Printf("За последний час (блоки %d .. %d):\n", fromBlock, toBlock)
	if len(swaps) > 0 {
		firstPrice := pool.ETHPriceUSDC(swaps[0].SqrtPriceX96)
		lastPrice := pool.ETHPriceUSDC(swaps[len(swaps)-1].SqrtPriceX96)
		fmt.Printf("2. Доходность цены: %+.4f%% (%.2f -> %.2f USDC, логарифмическая %+.6f)\n",
			metrics.SimpleReturn(firstPrice, lastPrice)*100,
			firstPrice, lastPrice,
			metrics.LogReturn(firstPrice, lastPrice))
	} else {
		fmt.Println("2. Доходность цены: нет обменов за час")
	}
	// выводим 3 пункт
	if len(blockPrices) > 1 {
		vol := metrics.RealizedVol(metrics.StepLogReturns(blockPrices))
		fmt.Printf("3. Реализованная волатильность: %.4f%% за час (в пересчете на год %.1f%%, по %d блокам с обменами)\n",
			vol*100, metrics.AnnualizeHourlyVol(vol)*100, len(blockPrices))
	} else {
		fmt.Println("3. Реализованная волатильность: мало блоков с обменами")
	}
	// выводим 4 пункт
	fmt.Printf("4. Volume (Объем торгов): %.2f USDC\n", volume)
	// выводим 5 пункт
	fmt.Printf("5. Swap count: %d\n", flow.Count)
	// выводим 6 пункт
	fmt.Printf("6. Средний swap size: %.2f USDC\n", metrics.AvgSwapUSDC(volume, flow.Count))
	// выводим 7 пункт
	fmt.Printf("7. Buy volume: %.2f USDC\n", flow.BuyUSDC)
	// выводим 8 пункт
	fmt.Printf("8. Sell volume: %.2f USDC\n", flow.SellUSDC)
	// выводим 9 пункт
	fmt.Printf("9. Order-flow imbalance: %+.3f\n",
		metrics.OrderFlowImbalance(flow.BuyUSDC, flow.SellUSDC))
	// выводим 10 пункт
	// tvlUSD запоминаем для пункта 13, при ошибке остается 0
	var tvlUSD float64
	switch {
	case priceErr != nil:
		fmt.Printf("10. TVL сейчас: нет текущей цены — %v\n", priceErr)
	case tokensErr != nil:
		fmt.Printf("10. TVL сейчас: не удалось узнать монеты пула — %v\n", tokensErr)
	case usdcErr != nil:
		fmt.Printf("10. TVL сейчас: ошибка баланса USDC — %v\n", usdcErr)
	case wethErr != nil:
		fmt.Printf("10. TVL сейчас: ошибка баланса WETH — %v\n", wethErr)
	default:
		tvl := metrics.PoolTVL(usdcRaw, wethRaw, pool.ETHPriceUSDC(sqrtNow))
		tvlUSD = tvl.TotalUSD
		fmt.Printf("10. TVL сейчас: %.2f USDC (в пуле %.2f USDC и %.4f ETH ≈ %.2f USDC)\n",
			tvl.TotalUSD, tvl.USDC, tvl.WETH, tvl.WETHinUSD)
	}
	// выводим 11 пункт
	switch {
	case liqErr != nil:
		fmt.Printf("11. Net liquidity flow: ошибка загрузки Mint/Burn — %v\n", liqErr)
	case priceErr != nil:
		fmt.Printf("11. Net liquidity flow: нет текущей цены — %v\n", priceErr)
	default:
		lf := metrics.NetLiquidityFlow(liqChanges, pool.ETHPriceUSDC(sqrtNow))
		fmt.Printf("11. Net liquidity flow: %+.2f USDC (добавлений %d: %.2f USDC и %.4f ETH; изъятий %d: %.2f USDC и %.4f ETH)\n",
			lf.NetUSD, lf.Adds, lf.AddedUSDC, lf.AddedWETH, lf.Removes, lf.RemovedUSDC, lf.RemovedWETH)
	}
	// выводим 12 пункт
	switch {
	case feeErr != nil:
		fmt.Printf("12. Fees: не удалось узнать ставку комиссии пула — %v\n", feeErr)
	case feeProtocolErr != nil:
		fmt.Printf("12. Fees: не удалось узнать долю протокола — %v\n", feeProtocolErr)
	default:
		fees := metrics.PoolFees(feeSwaps, feePips, feeProtocol)
		fmt.Printf("12. Fees поставщикам: %.2f USDC (ставка %.2f%%, протокол берет: с USDC %s, с WETH %s; в USDC %.2f, в WETH %.6f ETH ≈ %.2f USDC)\n",
			fees.TotalUSD, float64(feePips)/1e4, protocolCut(feeProtocol%16), protocolCut(feeProtocol>>4), fees.USDC, fees.WETH, fees.WETHinUSD)
	}
	// выводим 13 пункт
	if ratio, ok := metrics.VolumeTVL(volume, tvlUSD); ok {
		fmt.Printf("13. Volume/TVL: %.4f (за час через обмены прошло %.2f%% денег пула)\n", ratio, ratio*100)
	} else {
		fmt.Println("13. Volume/TVL: нет TVL, причина в пункте 10")
	}
	// выводим 14 пункт
	if impactErr != nil {
		fmt.Printf("14. Price impact: ошибка — %v\n", impactErr)
	} else {
		priceNow := pool.ETHPriceUSDC(sqrtNow)
		fmt.Println("14. Price impact:")
		for _, q := range impacts {
			buy := metrics.PriceImpact(priceNow, q.buy)
			sell := metrics.PriceImpact(priceNow, q.sell)
			fmt.Printf("   купить ETH на %.0f USDC (%.4f ETH): цена %.2f -> %.2f (%+.4f%%), средняя цена %.2f, тиков пересечено %d\n",
				q.usd, buy.ETH, priceNow, q.buy.PriceAfter, buy.PriceChange*100, buy.AvgPrice, q.buyTicks)
			fmt.Printf("   продать ETH на %.0f USDC (%.4f ETH): цена %.2f -> %.2f (%+.4f%%), средняя цена %.2f, тиков пересечено %d\n",
				q.usd, sell.ETH, priceNow, q.sell.PriceAfter, sell.PriceChange*100, sell.AvgPrice, q.sellTicks)
		}
	}
	// выводим 15 пункт
	if priceErr != nil {
		fmt.Printf("15. Отклонение от внешней цены: нет цены пула — %v\n", priceErr)
	} else {
		poolPrice := pool.ETHPriceUSDC(sqrtNow)
		fmt.Printf("15. Отклонение от внешней цены (пул %.2f USDC:\n", poolPrice)
		for _, ex := range []struct {
			name string
			q    exchanges.BidAsk
			err  error
		}{
			{"Binance ETH/USDC", binance, binanceErr},
			{"Bybit ETH/USDC", bybit, bybitErr},
		} {
			if ex.err != nil {
				fmt.Printf("   %s: ошибка — %v\n", ex.name, ex.err)
				continue
			}
			mid := metrics.MidPrice(ex.q.Bid, ex.q.Ask)
			fmt.Printf("   %s %.2f (bid %.2f / ask %.2f): %+.4f%%\n",
				ex.name, mid, ex.q.Bid, ex.q.Ask, metrics.ExternalPriceDeviation(poolPrice, mid)*100)
		}
	}
	// выводим 16 пункт
	switch {
	case gasErr != nil:
		// без eth_feeHistory показываем хотя бы base fee последнего блока из уже загруженного заголовка
		fmt.Printf("16. Gas price: base fee последнего блока %.4f gwei (base fee следующего блока и чаевые узнать не удалось — %v)\n",
			metrics.GasPrice(header.BaseFee, nil, 0).BaseGwei, gasErr)
	case priceErr != nil:
		gas := metrics.GasPrice(gasFees.NextBaseFee, gasFees.Tips, 0)
		fmt.Printf("16. Gas price: %.4f gwei (base fee %.4f + чаевые %.4f; обмен на Uniswap ~%d газа ≈ %.6f ETH, в доллары не перевести — нет цены)\n",
			gas.TotalGwei, gas.BaseGwei, gas.TipGwei, metrics.SwapGas, gas.SwapCostETH)
	default:
		gas := metrics.GasPrice(gasFees.NextBaseFee, gasFees.Tips, pool.ETHPriceUSDC(sqrtNow))
		fmt.Printf("16. Gas price: %.4f gwei (base fee %.4f + чаевые %.4f; обмен на Uniswap ~%d газа ≈ %.6f ETH ≈ %.2f USDC)\n",
			gas.TotalGwei, gas.BaseGwei, gas.TipGwei, metrics.SwapGas, gas.SwapCostETH, gas.SwapCostUSD)
	}
	// выводим 17 пункт
	if sendersErr != nil {
		fmt.Printf("17. Уникальные traders: не удалось узнать отправителей транзакций — %v\n", sendersErr)
	} else {
		fmt.Printf("17. Уникальные traders: %d (разных адресов-отправителей; транзакций с обменами: %d)\n",
			metrics.UniqueTraders(txSenders), len(txHashes))
	}
	// выводим 18 пункт
	whale := metrics.WhaleVolume(amounts, whaleThresholdUSDC)
	fmt.Printf("18. Whale volume: %.2f USDC (сделок от %.0f USDC: %d; это %.1f%% всего объема)\n",
		whale.VolumeUSDC, float64(whaleThresholdUSDC), whale.Count, whale.Share*100)
	// выводим 19 пункт
	if arbErr != nil {
		fmt.Printf("19. Arbitrage volume: %v\n", arbErr)
	} else {
		arb := metrics.ArbitrageVolume(arbSwaps, float64(feePips)/1e6, volume)
		src := "Binance и Bybit"
		switch {
		case binanceMinErr != nil:
			src = fmt.Sprintf("Bybit (Binance: %v)", binanceMinErr)
		case bybitMinErr != nil:
			src = fmt.Sprintf("Binance (Bybit: %v)", bybitMinErr)
		}
		fmt.Printf("19. Arbitrage volume: %.2f USDC (%d сделок; %.1f%% всего объема; к цене %s, расхождение до сделки больше комиссии пула)\n",
			arb.VolumeUSDC, arb.Count, arb.Share*100, src)
	}
	// выводим 20 пункт
	if sendersErr != nil {
		fmt.Printf("20. MEV activity: не удалось узнать отправителей транзакций — %v\n", sendersErr)
	} else {
		senderByTx := make(map[common.Hash]common.Address, len(txHashes))
		for i, h := range txHashes {
			senderByTx[h] = txSenders[i]
		}
		mevSwaps := make([]metrics.MEVSwap, 0, len(swaps))
		for _, s := range swaps {
			mevSwaps = append(mevSwaps, metrics.MEVSwap{
				Block: s.Block, TxIndex: s.TxIndex, TxHash: s.TxHash, From: senderByTx[s.TxHash], Amount0: s.Amount0,
			})
		}
		mev := metrics.MEVActivity(mevSwaps)
		if mev.Sandwiches == 0 {
			fmt.Println("20. MEV activity: сэндвичей 0")
		} else {
			fmt.Printf("20. MEV activity: сэндвичей %d (объем ботов %.2f USDC, объем жертв %.2f USDC)\n",
				mev.Sandwiches, mev.BotUSDC, mev.VictimUSDC)
		}
	}
	// выводим 21 пункт
	switch {
	case activeLiqErr != nil:
		fmt.Printf("21. Active liquidity: не удалось узнать L — %v\n", activeLiqErr)
	case priceErr != nil:
		fmt.Printf("21. Active liquidity: нет тика — %v\n", priceErr)
	default:
		fmt.Printf("21. Active liquidity: L = %s (тик %d; позиции, внутри диапазона которых текущая цена)\n",
			activeLiq.String(), tickNow)
	}
	// выводим 22 пункт
	switch {
	case priceErr != nil:
		fmt.Printf("22. Ликвидность около цены: нет текущей цены — %v\n", priceErr)
	case activeLiqErr != nil:
		fmt.Printf("22. Ликвидность около цены: нет активной ликвидности — %v\n", activeLiqErr)
	case spacingErr != nil:
		fmt.Printf("22. Ликвидность около цены: не удалось узнать шаг тиков — %v\n", spacingErr)
	case tickNetsErr != nil:
		fmt.Printf("22. Ликвидность около цены: не удалось прочитать тики — %v\n", tickNetsErr)
	default:
		price := pool.ETHPriceUSDC(sqrtNow)
		steps := make([]metrics.TickLiquidity, len(tickNets))
		for i, n := range tickNets {
			steps[i] = metrics.TickLiquidity{Tick: n.Tick, Net: n.Net}
		}
		near := metrics.NearbyLiquidity(sqrtNow, activeLiq, steps, nearbyBand, price)
		fmt.Printf("22. Ликвидность около цены (+/-%.0f%%, %.2f .. %.2f USDC): %.2f USDC и %.4f ETH ≈ %.2f USDC, всего %.2f USDC (занятых тиков: %d)\n",
			nearbyBand*100, price*(1-nearbyBand), price*(1+nearbyBand),
			near.USDC, near.WETH, near.WETHinUSD, near.TotalUSD, near.Ticks)
		if imb, ok := metrics.LiquidityImbalance(near.WETHinUSD, near.USDC); ok {
			fmt.Printf("23. Liquidity imbalance: %+.3f (сверху %.2f USDC, снизу %.2f USDC)\n",
				imb, near.WETHinUSD, near.USDC)
		} else {
			fmt.Println("23. Liquidity imbalance: в полосе нет ликвидности")
		}
	}
	if priceErr != nil || activeLiqErr != nil || spacingErr != nil || tickNetsErr != nil {
		fmt.Println("23. Liquidity imbalance: нет данных полосы, причина в пункте 22")
	}
	// выводим 24 пункт
	switch {
	case rangeErr != nil:
		fmt.Printf("24. Доля капитала in range: %v\n", rangeErr)
	case priceErr != nil:
		fmt.Printf("24. Доля капитала in range: нет текущей цены — %v\n", priceErr)
	case activeLiqErr != nil:
		fmt.Printf("24. Доля капитала in range: нет активной ликвидности — %v\n", activeLiqErr)
	case tokensErr != nil:
		fmt.Printf("24. Доля капитала in range: не удалось узнать монеты пула — %v\n", tokensErr)
	case usdcErr != nil:
		fmt.Printf("24. Доля капитала in range: ошибка баланса USDC — %v\n", usdcErr)
	case wethErr != nil:
		fmt.Printf("24. Доля капитала in range: ошибка баланса WETH — %v\n", wethErr)
	default:
		price := pool.ETHPriceUSDC(sqrtNow)
		tvl := metrics.PoolTVL(usdcRaw, wethRaw, price)
		positions := make([]metrics.RangePosition, len(rangePositions))
		for i, p := range rangePositions {
			positions[i] = metrics.RangePosition{TickLower: p.TickLower, TickUpper: p.TickUpper, Liquidity: p.Liquidity}
		}
		inRange := metrics.CapitalInRange(sqrtNow, tickNow, price, positions)
		switch {
		case !metrics.LiquidityAgrees(inRange.Liquidity, activeLiq, inRangeLiqSlack):
			fmt.Printf("24. Доля капитала in range: список позиций не сходится с активной ликвидностью (позиции %s, пул %s)\n",
				inRange.Liquidity, activeLiq)
		default:
			share, ok := metrics.InRangeShare(inRange.TotalUSD, tvl.TotalUSD)
			if !ok {
				fmt.Println("24. Доля капитала in range: TVL нулевой")
				break
			}
			fmt.Printf("24. Доля капитала in range: %.3f (%.2f USDC из TVL %.2f, позиций %d: %.2f USDC и %.4f ETH ≈ %.2f USDC)\n",
				share, inRange.TotalUSD, tvl.TotalUSD, inRange.Positions, inRange.USDC, inRange.WETH, inRange.WETHinUSD)
		}
	}
	// выводим 25 пункт
	switch {
	case liqErr != nil:
		fmt.Printf("25. Изменение распределения ликвидности: ошибка загрузки Mint/Burn — %v\n", liqErr)
	case priceErr != nil:
		fmt.Printf("25. Изменение распределения ликвидности: нет текущей цены — %v\n", priceErr)
	default:
		low, high := metrics.BandTicks(tickNow, nearbyBand)
		near, far := metrics.LiquidityDistribution(liqChanges, low, high, pool.ETHPriceUSDC(sqrtNow))
		fmt.Printf("25. Изменение распределения ликвидности (+/-%.0f%%):\n", nearbyBand*100)
		fmt.Printf("   рядом с ценой: %+.2f USDC (добавлений %d: %.2f USDC и %.4f ETH; изъятий %d: %.2f USDC и %.4f ETH)\n",
			near.NetUSD, near.Adds, near.AddedUSDC, near.AddedWETH, near.Removes, near.RemovedUSDC, near.RemovedWETH)
		fmt.Printf("   далеко: %+.2f USDC (добавлений %d: %.2f USDC и %.4f ETH; изъятий %d: %.2f USDC и %.4f ETH)\n",
			far.NetUSD, far.Adds, far.AddedUSDC, far.AddedWETH, far.Removes, far.RemovedUSDC, far.RemovedWETH)
	}
}

// impactQuote - ответы Quoter для одного размера сделки (пункт 14)
type impactQuote struct {
	usd                 float64
	buy, sell           metrics.ImpactTrade
	buyTicks, sellTicks uint32
}

// toRaw - перевод суммы в сырое число монеты: 1.5 ETH -> 1.5 * 10^18
func toRaw(amount, decimals float64) *big.Int {
	raw, _ := new(big.Float).Mul(big.NewFloat(amount), big.NewFloat(decimals)).Int(nil)
	return raw
}

// loadEnvFile подхватывает ключи из .env в текущей директории. Уже заданные переменные не перезаписывает
func loadEnvFile(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" || os.Getenv(key) != "" {
			continue
		}
		os.Setenv(key, strings.TrimSpace(val))
	}
}

// parallel запускает независимые запросы одновременно и ждет, пока закончатся все
func parallel(fns ...func()) {
	var wg sync.WaitGroup
	wg.Add(len(fns))
	for _, fn := range fns {
		go func(fn func()) {
			defer wg.Done()
			fn()
		}(fn)
	}
	wg.Wait()
}

// quoteImpacts спрашивает Quoter покупку и продажу для каждого размера сразу, а не по очереди
func quoteImpacts(ctx context.Context, client *ethclient.Client, token0, token1 common.Address, feePips uint32, sqrtNow *big.Int) ([]impactQuote, error) {
	ethPrice := pool.ETHPriceUSDC(sqrtNow)
	sizes := []float64{10_000, 100_000, 1_000_000}
	out := make([]impactQuote, len(sizes))
	errs := make([]error, len(sizes))
	var wg sync.WaitGroup
	for i, usd := range sizes {
		wg.Add(1)
		go func(i int, usd float64) {
			defer wg.Done()
			usdcIn := toRaw(usd, 1e6)
			wethIn := toRaw(usd/ethPrice, 1e18)
			var buy, sell blockchain.Quote
			var buyErr, sellErr error
			parallel(
				func() { buy, buyErr = blockchain.QuoteExactInput(ctx, client, token0, token1, feePips, usdcIn) },
				func() { sell, sellErr = blockchain.QuoteExactInput(ctx, client, token1, token0, feePips, wethIn) },
			)
			switch {
			case buyErr != nil:
				errs[i] = buyErr
			case sellErr != nil:
				errs[i] = sellErr
			default:
				out[i] = impactQuote{
					usd:       usd,
					buy:       metrics.ImpactTrade{USDCRaw: usdcIn, WETHRaw: buy.AmountOut, PriceAfter: pool.ETHPriceUSDC(buy.SqrtPriceX96After)},
					sell:      metrics.ImpactTrade{USDCRaw: sell.AmountOut, WETHRaw: wethIn, PriceAfter: pool.ETHPriceUSDC(sell.SqrtPriceX96After)},
					buyTicks:  buy.TicksCrossed,
					sellTicks: sell.TicksCrossed,
				}
			}
		}(i, usd)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// protocolCut - подпись доли протокола для вывода: 0 = "ничего", N = "1/N"
func protocolCut(n uint8) string {
	if n == 0 {
		return "ничего"
	}
	return fmt.Sprintf("1/%d", n)
}
