// Ликвидность по тикам: шаг ценовых ступенек и скачок L на каждой занятой ступеньке
// У пула 0.05% шаг равен 10. В полосе +/-1% таких ступенек около двадцати,
// по одной узлу это слишком много, поэтому все ticks() уходят одним вызовом Multicall3

package blockchain

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

// Multicall3 на Ethereum mainnet: один eth_call вызывает много функций контрактов
var multicall3 = common.HexToAddress("0xcA11bde05977b3631167028862bE2a173976CA11")

var tickSpacingABI = mustABI(`[
{"name": "tickSpacing", "type": "function", "stateMutability": "view", "inputs": [], "outputs": [{"name": "", "type": "int24"}]}
]`)

var ticksABI = mustABI(`[
{
	"name": "ticks",
	"type": "function",
	"stateMutability": "view",
	"inputs": [{"name": "tick", "type": "int24"}],
	"outputs": [
		{"name": "liquidityGross", "type": "uint128"},
		{"name": "liquidityNet", "type": "int128"},
		{"name": "feeGrowthOutside0X128", "type": "uint256"},
		{"name": "feeGrowthOutside1X128", "type": "uint256"},
		{"name": "tickCumulativeOutside", "type": "int56"},
		{"name": "secondsPerLiquidityOutsideX128", "type": "uint160"},
		{"name": "secondsOutside", "type": "uint32"},
		{"name": "initialized", "type": "bool"}
	]
}
]`)

var multicallABI = mustABI(`[
{
	"name": "aggregate",
	"type": "function",
	"stateMutability": "payable",
	"inputs": [{
		"name": "calls",
		"type": "tuple[]",
		"components": [
			{"name": "target", "type": "address"},
			{"name": "callData", "type": "bytes"}
		]
	}],
	"outputs": [
		{"name": "blockNumber", "type": "uint256"},
		{"name": "returnData", "type": "bytes[]"}
	]
}
]`)

// TickNet — на сколько меняется активная ликвидность, когда цена пересекает тик снизу вверх
type TickNet struct {
	Tick int32
	Net  *big.Int
}

// TickSpacing возвращает шаг тиков пула
func TickSpacing(ctx context.Context, client *ethclient.Client, pool common.Address) (int32, error) {
	data, err := tickSpacingABI.Pack("tickSpacing")
	if err != nil {
		return 0, err
	}
	out, err := client.CallContract(ctx, ethereum.CallMsg{To: &pool, Data: data}, nil)
	if err != nil {
		return 0, err
	}
	values, err := tickSpacingABI.Unpack("tickSpacing", out)
	if err != nil {
		return 0, err
	}
	return int32(values[0].(*big.Int).Int64()), nil
}

// TickLiquidityNets читает liquidityNet у каждого тика, кратного шагу, в диапазоне (от tickLow до tickHigh включительно)
func TickLiquidityNets(ctx context.Context, client *ethclient.Client, pool common.Address, tickLow, tickHigh, spacing int32) ([]TickNet, error) {
	if spacing <= 0 {
		return nil, fmt.Errorf("шаг тиков равен %d", spacing)
	}
	count := (int64(tickHigh) - int64(tickLow)) / int64(spacing)
	if tickHigh < tickLow || count > 400 {
		return nil, fmt.Errorf("слишком широкий диапазон тиков %d..%d", tickLow, tickHigh)
	}

	var ticks []int32
	for tick := alignUp(tickLow, spacing); tick <= tickHigh; tick += spacing {
		ticks = append(ticks, tick)
	}
	return liquidityNets(ctx, client, pool, ticks)
}

type multicallCall struct {
	Target   common.Address
	CallData []byte
}

func liquidityNets(ctx context.Context, client *ethclient.Client, pool common.Address, ticks []int32) ([]TickNet, error) {
	if len(ticks) == 0 {
		return nil, nil
	}
	calls := make([]multicallCall, len(ticks))
	for i, tick := range ticks {
		data, err := ticksABI.Pack("ticks", big.NewInt(int64(tick)))
		if err != nil {
			return nil, err
		}
		calls[i] = multicallCall{Target: pool, CallData: data}
	}
	packed, err := multicallABI.Pack("aggregate", calls)
	if err != nil {
		return nil, err
	}
	out, err := client.CallContract(ctx, ethereum.CallMsg{To: &multicall3, Data: packed}, nil)
	if err != nil {
		return nil, err
	}
	values, err := multicallABI.Unpack("aggregate", out)
	if err != nil {
		return nil, err
	}
	returns := values[1].([][]byte)

	var nets []TickNet
	for i, raw := range returns {
		tickValues, err := ticksABI.Unpack("ticks", raw)
		if err != nil {
			return nil, err
		}
		if !tickValues[7].(bool) {
			continue
		}
		nets = append(nets, TickNet{Tick: ticks[i], Net: new(big.Int).Set(tickValues[1].(*big.Int))})
	}
	return nets, nil
}

// alignUp — ближайший тик, кратный шагу и не меньше tick
func alignUp(tick, spacing int32) int32 {
	r := tick % spacing
	if r == 0 {
		return tick
	}
	if tick > 0 {
		return tick + (spacing - r)
	}
	return tick - r
}
