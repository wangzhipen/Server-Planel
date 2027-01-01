package ai

import (
	"math"
	"strings"
)

// ModelPrice is what a provider charges for one model, per million tokens.
// Optional cache rates default to the input rate. Explicit zero means free.
type ModelPrice struct {
	CacheRead  *float64 `json:"cacheRead,omitempty"`
	CacheWrite *float64 `json:"cacheWrite,omitempty"`
	ProviderID string   `json:"providerId"`
	Model      string   `json:"model"`
	Input      float64  `json:"input"`
	Output     float64  `json:"output"`
}

const maxModelPrices = 80

func normalizePrices(prices []ModelPrice) ([]ModelPrice, error) {
	seen := map[string]bool{}
	result := make([]ModelPrice, 0, len(prices))
	for _, price := range prices {
		price.ProviderID, price.Model = strings.TrimSpace(price.ProviderID), strings.TrimSpace(price.Model)
		if price.Model == "" || len(price.Model) > 200 || len(price.ProviderID) > 200 {
			continue
		}
		if invalidPrice(price.Input) || invalidPrice(price.Output) || price.CacheRead != nil && invalidPrice(*price.CacheRead) || price.CacheWrite != nil && invalidPrice(*price.CacheWrite) {
			return nil, ErrInvalid
		}
		key := price.ProviderID + "\x00" + price.Model
		if seen[key] || (price.Input == 0 && price.Output == 0) {
			continue
		}
		seen[key] = true
		result = append(result, price)
	}
	if len(result) > maxModelPrices {
		return nil, ErrInvalid
	}
	return result, nil
}

func invalidPrice(value float64) bool {
	return math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100000
}

// priceFor finds a model's price: the exact provider and model first, then
// the same model name priced without a provider.
func priceFor(prices []ModelPrice, providerID, model string) (ModelPrice, bool) {
	var fallback ModelPrice
	found := false
	for _, price := range prices {
		if price.Model != model {
			continue
		}
		if price.ProviderID == providerID {
			return price, true
		}
		if price.ProviderID == "" && !found {
			fallback, found = price, true
		}
	}
	return fallback, found
}

func tokenCost(price ModelPrice, prompt, completion int64) float64 {
	return (float64(prompt)*price.Input + float64(completion)*price.Output) / 1e6
}

func cacheCost(price ModelPrice, prompt, output, read, write int64) float64 {
	read = min(max(0, read), prompt)
	write = min(max(0, write), prompt-read)
	cost := tokenCost(price, prompt-read-write, output)
	readRate, writeRate := price.Input, price.Input
	if price.CacheRead != nil {
		readRate = *price.CacheRead
	}
	if price.CacheWrite != nil {
		writeRate = *price.CacheWrite
	}
	return cost + (float64(read)*readRate+float64(write)*writeRate)/1e6
}
