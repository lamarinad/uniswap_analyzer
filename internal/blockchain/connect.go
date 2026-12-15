// Подключение к узлу Ethereum (RPC) - "справочной службе" блокчейна
// через которую мы читаем состояние пула и журнал его событий
// Здесь же общий помощник для разбора описаний контрактов (ABI)
//
// У публичного узла соединение иногда обрывается и без предела ожидания висит около минуты.
// Каждый запрос ждем не дольше callTimeout и при обрыве или ответе 5xx повторяем один раз

package blockchain

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

// pc.mevblocker.io — адрес публичного бесплатного узла Ethereum mainnet
// от сервиса MEV Blocker
// через него сервис задает все вопросы блокчейну
const rpcURL = "https://rpc.mevblocker.io"

const callTimeout = 10 * time.Second

// сколько запросов к узлу держим одновременно: больше — и часть из них молчит до таймаута
const rpcAtOnce = 6

// Connect открывает соединение с узлом Ethereum
func Connect() (*ethclient.Client, error) {
	c, err := rpc.DialOptions(context.Background(), rpcURL, rpc.WithHTTPClient(&http.Client{
		Transport: retryTransport{
			base:  http.DefaultTransport,
			limit: callTimeout,
			sem:   make(chan struct{}, rpcAtOnce),
		},
	}))
	if err != nil {
		return nil, err
	}
	return ethclient.NewClient(c), nil
}

// retryTransport повторяет запрос один раз, если связь оборвалась или узел ответил 429/5xx
type retryTransport struct {
	base  http.RoundTripper
	limit time.Duration
	sem   chan struct{}
}

func (t retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.attempt(req)
	if req.Context().Err() != nil || !retryable(resp, err) {
		return resp, err
	}
	if resp != nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	return t.attempt(req)
}

func (t retryTransport) attempt(req *http.Request) (*http.Response, error) {
	if t.sem != nil {
		select {
		case t.sem <- struct{}{}:
			defer func() { <-t.sem }()
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	ctx, cancel := context.WithTimeout(req.Context(), t.limit)
	cloned := req.Clone(ctx)
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			cancel()
			return nil, err
		}
		cloned.Body = body
	}
	resp, err := t.base.RoundTrip(cloned)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

func retryable(resp *http.Response, err error) bool {
	if err != nil {
		return true
	}
	return resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
}

// cancelBody отменяет таймаут попытки, когда тело ответа дочитано и закрыто
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.cancel)
	return err
}

func mustABI(s string) abi.ABI {
	parsed, err := abi.JSON(strings.NewReader(s))
	if err != nil {
		panic(err)
	}
	return parsed
}
