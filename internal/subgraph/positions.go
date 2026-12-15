// Позиции Uniswap V3 из сабграфа: у контракта пула нет списка позиций, его отдает индекс The Graph
// Нужны только живые позиции, чей диапазон включает текущий тик

package subgraph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// сабграф Uniswap V3 на Ethereum mainnet
const endpoint = "https://gateway.thegraph.com/api/subgraphs/id/5zvR82QoaXYFyDEKLZ9t6v9adgnptxYpKpSbxtgVENFV"

// одна страница. У пула USDC/WETH 0.05% живых позиций в диапазоне меньше тысячи
var pageSize = 1000

const maxPages = 10

var httpClient = &http.Client{Timeout: 20 * time.Second}

// Position — одна позиция из сабграфа
type Position struct {
	TickLower int32
	TickUpper int32
	Liquidity *big.Int
}

type graphResponse struct {
	Data struct {
		Positions []struct {
			ID        string `json:"id"`
			Liquidity string `json:"liquidity"`
			TickLower struct {
				TickIdx string `json:"tickIdx"`
			} `json:"tickLower"`
			TickUpper struct {
				TickIdx string `json:"tickIdx"`
			} `json:"tickUpper"`
		} `json:"positions"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// InRangePositions скачивает позиции пула, внутри диапазона которых лежит tick
// apiKey — ключ The Graph, в адрес запроса он не подставляется
func InRangePositions(ctx context.Context, pool common.Address, tick int32, apiKey string) ([]Position, error) {
	return inRangePositions(ctx, endpoint, pool, tick, apiKey)
}

func inRangePositions(ctx context.Context, url string, pool common.Address, tick int32, apiKey string) ([]Position, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("нет ключа GRAPH_API_KEY")
	}
	poolID := strings.ToLower(pool.Hex())
	seen := make(map[string]bool)
	var out []Position
	cursor := ""
	for page := 0; page < maxPages; page++ {
		body, err := queryPositions(ctx, url, apiKey, poolID, tick, cursor)
		if err != nil {
			return nil, err
		}
		if len(body.Errors) > 0 {
			return nil, fmt.Errorf("сабграф: %s", body.Errors[0].Message)
		}
		for _, p := range body.Data.Positions {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			pos, err := parsePosition(p.Liquidity, p.TickLower.TickIdx, p.TickUpper.TickIdx)
			if err != nil {
				return nil, err
			}
			out = append(out, pos)
		}
		if len(body.Data.Positions) < pageSize {
			return out, nil
		}
		cursor = body.Data.Positions[len(body.Data.Positions)-1].Liquidity
	}
	return nil, fmt.Errorf("сабграф вернул слишком много позиций")
}

func queryPositions(ctx context.Context, url, apiKey, poolID string, tick int32, liquidityLt string) (*graphResponse, error) {
	where := fmt.Sprintf(
		`pool: "%s", liquidity_gt: "0", tickLower_: {tickIdx_lte: "%d"}, tickUpper_: {tickIdx_gt: "%d"}`,
		poolID, tick, tick,
	)
	if liquidityLt != "" {
		where += fmt.Sprintf(`, liquidity_lt: "%s"`, liquidityLt)
	}
	query := fmt.Sprintf(
		`{ positions(first: %d, orderBy: liquidity, orderDirection: desc, where: {%s}) { id liquidity tickLower { tickIdx } tickUpper { tickIdx } } }`,
		pageSize, where,
	)
	payload, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сабграф ответил %s", resp.Status)
	}
	var body graphResponse
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return &body, nil
}

func parsePosition(liquidity, lower, upper string) (Position, error) {
	L, ok := new(big.Int).SetString(liquidity, 10)
	if !ok {
		return Position{}, fmt.Errorf("сабграф: ликвидность %q", liquidity)
	}
	lo, err := strconv.ParseInt(lower, 10, 32)
	if err != nil {
		return Position{}, fmt.Errorf("сабграф: нижний тик %q", lower)
	}
	hi, err := strconv.ParseInt(upper, 10, 32)
	if err != nil {
		return Position{}, fmt.Errorf("сабграф: верхний тик %q", upper)
	}
	return Position{TickLower: int32(lo), TickUpper: int32(hi), Liquidity: L}, nil
}
