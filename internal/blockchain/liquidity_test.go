package blockchain

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestTopicInt24(t *testing.T) {
	if got := topicInt24(int24Topic(200860)); got != 200860 {
		t.Fatalf("положительный тик: %d", got)
	}
	if got := topicInt24(int24Topic(-100)); got != -100 {
		t.Fatalf("отрицательный тик: %d", got)
	}
}

func int24Topic(v int32) common.Hash {
	x := new(big.Int).SetInt64(int64(v))
	if v < 0 {
		x.Add(x, new(big.Int).Lsh(big.NewInt(1), 256))
	}
	var h common.Hash
	x.FillBytes(h[:])
	return h
}
