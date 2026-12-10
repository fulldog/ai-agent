package embed

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

type Client struct {
	baseURL    string
	apiKey     string
	model      string
	dimensions int
	http       *resty.Client
}

func NewClient(baseURL, apiKey, model string, dimensions int) *Client {
	httpClient := resty.New().
		SetTimeout(60*time.Second).
		SetHeader("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		httpClient.SetAuthToken(apiKey)
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		model:      model,
		dimensions: dimensions,
		http:       httpClient,
	}
}

func (c *Client) Dimensions() int { return c.dimensions }
func (c *Client) Model() string   { return c.model }

func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	resp, err := c.http.R().
		SetContext(ctx).
		SetBody(map[string]any{
			"model": c.model,
			"input": texts,
		}).
		Post(c.baseURL + "/embeddings")
	if err != nil {
		return nil, err
	}
	raw := resp.Body()
	if resp.IsError() {
		return nil, fmt.Errorf("embed error %d: %s", resp.StatusCode(), string(raw))
	}
	var parsed embedResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	out := make([][]float32, len(parsed.Data))
	for _, d := range parsed.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	return out, nil
}

func (c *Client) EmbedOne(ctx context.Context, text string) ([]float32, error) {
	vecs, err := c.Embed(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, fmt.Errorf("empty embedding")
	}
	return vecs[0], nil
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}
