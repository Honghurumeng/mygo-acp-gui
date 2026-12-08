package usage

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
)

func TestPriceValidityRejectsNegativeAndNonfiniteRates(t *testing.T) {
	fields := []struct {
		name string
		set  func(*Price, float64)
		get  func(Price) float64
	}{
		{"input", func(p *Price, v float64) { p.Input = v }, func(p Price) float64 { return p.Input }},
		{"output", func(p *Price, v float64) { p.Output = v }, func(p Price) float64 { return p.Output }},
		{"cachedRead", func(p *Price, v float64) { p.CachedRead = v }, func(p Price) float64 { return p.CachedRead }},
		{"cachedWrite", func(p *Price, v float64) { p.CachedWrite = v }, func(p Price) float64 { return p.CachedWrite }},
	}
	for _, field := range fields {
		for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
			price := Price{Model: " model ", Input: 1, Output: 2, Currency: " usd "}
			field.set(&price, value)
			if price.Valid() {
				t.Errorf("%s accepted invalid rate %v", field.name, value)
			}
			cleaned := price.clean()
			if field.get(cleaned) != 0 || !cleaned.Valid() || cleaned.Model != "model" || cleaned.Currency != "USD" {
				t.Errorf("%s clean(%v) = %+v", field.name, value, cleaned)
			}
			if _, err := json.Marshal(cleaned); err != nil {
				t.Errorf("%s cleaned price cannot be encoded: %v", field.name, err)
			}
		}
	}
	for _, price := range []Price{{Model: "model"}, {Model: " ", Input: 1}, {Model: "model", Input: -1, Output: 1}} {
		if price.Valid() {
			t.Errorf("invalid price accepted: %+v", price)
		}
	}
	for _, price := range []Price{{Model: "model", Input: 0.1}, {Model: "model", Output: 2}, {Model: "model", CachedRead: 1}, {Model: "model", CachedWrite: 1}, {Model: "model", Input: math.MaxFloat64}} {
		if !price.Valid() {
			t.Errorf("finite positive price rejected: %+v", price)
		}
	}
}

func TestSetPriceCleansNonfiniteRates(t *testing.T) {
	file := defaultFile()
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1} {
		file.SetPrice(Price{Model: "invalid", Input: value})
	}
	if len(file.Prices) != 0 {
		t.Errorf("prices with no usable rates were saved: %+v", file.Prices)
	}
	file.SetPrice(Price{Model: "mixed", Input: 1, Output: math.Inf(1), CachedRead: math.NaN(), CachedWrite: -1})
	if len(file.Prices) != 1 || file.Prices[0].Input != 1 || file.Prices[0].Output != 0 || file.Prices[0].CachedRead != 0 || file.Prices[0].CachedWrite != 0 || !file.Prices[0].Valid() {
		t.Errorf("mixed price was not cleaned: %+v", file.Prices)
	}
}

func TestStoreSanitizesNonfiniteRatesBeforeJSONEncoding(t *testing.T) {
	file := File{Version: 1, Prices: []Price{
		{Model: "infinite", Input: math.Inf(1)},
		{Model: "nan", Output: math.NaN()},
		{Model: "negative", CachedRead: math.Inf(-1)},
		{Model: "mixed", Input: 1, Output: math.Inf(1), CachedRead: math.NaN(), CachedWrite: -1},
	}}
	store := Open(filepath.Join(t.TempDir(), "nested", "usage.json"))
	if err := store.Save(file); err != nil {
		t.Fatalf("nonfinite rates made JSON writing fail: %v", err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Prices) != 1 || loaded.Prices[0].Model != "mixed" || loaded.Prices[0].Input != 1 || loaded.Prices[0].Output != 0 || !loaded.Prices[0].Valid() {
		t.Errorf("persisted prices = %+v", loaded.Prices)
	}
	if _, err := json.Marshal(loaded); err != nil {
		t.Errorf("persisted document cannot be encoded: %v", err)
	}
	if !math.IsInf(file.Prices[0].Input, 1) {
		t.Error("Save mutated its caller's prices")
	}
}
