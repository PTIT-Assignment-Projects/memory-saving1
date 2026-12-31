package gateway

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"kyuc/internal/contracts"
	"kyuc/internal/platform/httpx"
)

// CatalogClient gọi API nội bộ của catalog service (timeout + retry + circuit breaker + trace).
type CatalogClient struct {
	c *httpx.Client
}

func NewCatalogClient(baseURL, token string, timeout time.Duration, retries int) *CatalogClient {
	return &CatalogClient{
		c: httpx.NewClient("catalog", baseURL, token, timeout, retries, httpx.NewBreaker(5, 10*time.Second)),
	}
}

func (c *CatalogClient) ClaimAsset(ctx context.Context, req contracts.ClaimAssetRequest) (contracts.ClaimAssetResponse, error) {
	var out contracts.ClaimAssetResponse
	err := c.c.DoJSON(ctx, http.MethodPost, "/internal/assets/claim", req, &out)
	return out, err
}

func (c *CatalogClient) GetAsset(ctx context.Context, id string) (contracts.AssetResponse, error) {
	var out contracts.AssetResponse
	err := c.c.DoJSON(ctx, http.MethodGet, "/internal/assets/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *CatalogClient) CompleteAsset(ctx context.Context, id string, sizeBytes int64) (contracts.AssetResponse, error) {
	var out contracts.AssetResponse
	err := c.c.DoJSON(ctx, http.MethodPost, "/internal/assets/"+url.PathEscape(id)+"/complete", contracts.CompleteAssetRequest{SizeBytes: sizeBytes}, &out)
	return out, err
}

func (c *CatalogClient) CreateMemory(ctx context.Context, req contracts.CreateMemoryRequest) (contracts.Memory, error) {
	var out contracts.MemoryResponse
	err := c.c.DoJSON(ctx, http.MethodPost, "/internal/memories", req, &out)
	return out.Memory, err
}

func (c *CatalogClient) ListDay(ctx context.Context, date string) (contracts.DayResponse, error) {
	var out contracts.DayResponse
	err := c.c.DoJSON(ctx, http.MethodGet, "/internal/memories?date="+url.QueryEscape(date), nil, &out)
	return out, err
}
