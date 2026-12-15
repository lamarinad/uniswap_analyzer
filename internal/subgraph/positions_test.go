package subgraph

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestInRangePositionsPaging(t *testing.T) {
	prev := pageSize
	pageSize = 1
	t.Cleanup(func() { pageSize = prev })

	var pages int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("заголовок %q", r.Header.Get("Authorization"))
		}
		if strings.Contains(r.URL.String(), "secret") {
			t.Error("ключ попал в адрес")
		}
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("тело: %s", raw)
		}
		pages++
		switch pages {
		case 1:
			if !strings.Contains(req.Query, `tickIdx_lte: "10"`) || strings.Contains(req.Query, "liquidity_lt") {
				t.Fatalf("первая страница: %s", req.Query)
			}
			_, _ = w.Write([]byte(`{"data":{"positions":[{"id":"1","liquidity":"5","tickLower":{"tickIdx":"0"},"tickUpper":{"tickIdx":"20"}}]}}`))
		case 2:
			if !strings.Contains(req.Query, `liquidity_lt: "5"`) {
				t.Fatalf("вторая страница: %s", req.Query)
			}
			_, _ = w.Write([]byte(`{"data":{"positions":[{"id":"2","liquidity":"3","tickLower":{"tickIdx":"-2"},"tickUpper":{"tickIdx":"11"}}]}}`))
		default:
			if !strings.Contains(req.Query, `liquidity_lt: "3"`) {
				t.Fatalf("третья страница: %s", req.Query)
			}
			_, _ = w.Write([]byte(`{"data":{"positions":[]}}`))
		}
	}))
	defer srv.Close()

	got, err := inRangePositions(context.Background(), srv.URL, common.HexToAddress("0x88e6A0c2dDD26FEEb64F039a2c41296FcB3f5640"), 10, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TickLower != 0 || got[1].TickLower != -2 || got[1].Liquidity.String() != "3" {
		t.Fatalf("got %+v", got)
	}
}

func TestInRangePositionsNoKey(t *testing.T) {
	_, err := InRangePositions(context.Background(), common.Address{}, 0, "  ")
	if err == nil {
		t.Fatal("пустой ключ")
	}
}

func TestInRangePositionsGraphError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"quota"}]}`))
	}))
	defer srv.Close()
	_, err := inRangePositions(context.Background(), srv.URL, common.Address{}, 0, "secret")
	if err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatal(err)
	}
}
