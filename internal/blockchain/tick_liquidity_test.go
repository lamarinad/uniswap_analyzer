package blockchain

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestAggregatePack(t *testing.T) {
	data, err := ticksABI.Pack("ticks", big.NewInt(10))
	if err != nil {
		t.Fatal(err)
	}
	calls := []multicallCall{{Target: common.Address{1}, CallData: data}}
	if _, err := multicallABI.Pack("aggregate", calls); err != nil {
		t.Fatal(err)
	}
}
