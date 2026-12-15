// Активная ликвидность пула: число L из функции liquidity()
// В него входят только позиции, чей ценовой диапазон включает текущую цену
// Это внутренние единицы Uniswap, не доллары

package blockchain

import (
	"context"
	"math/big"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

var poolLiquidityABI = mustABI(`[
{"name": "liquidity", "type": "function", "stateMutability": "view", "inputs": [], "outputs": [{"name": "", "type": "uint128"}]}
]`)

// PoolLiquidity возвращает активную ликвидность L
func PoolLiquidity(ctx context.Context, client *ethclient.Client, pool common.Address) (*big.Int, error) {
	data, err := poolLiquidityABI.Pack("liquidity")
	if err != nil {
		return nil, err
	}
	out, err := client.CallContract(ctx, ethereum.CallMsg{To: &pool, Data: data}, nil)
	if err != nil {
		return nil, err
	}
	values, err := poolLiquidityABI.Unpack("liquidity", out)
	if err != nil {
		return nil, err
	}
	return values[0].(*big.Int), nil
}
