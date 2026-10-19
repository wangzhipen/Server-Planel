package ai

import (
	"math"
	"strings"
)

// ModelPrice is what a provider charges for one model, per million tokens.
// Cached prompt tokens are not priced separately: providers discount them
// differently, so the estimate errs on the high side.
type ModelPrice struct {
	ProviderID string  `json:"providerId"`
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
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
		if invalidPrice(price.Input) || invalidPrice(price.Output) {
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
