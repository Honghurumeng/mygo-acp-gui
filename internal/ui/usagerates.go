package ui

import (
	"errors"
	"math"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/usage"
)

// usageRateDraft holds a model group's unsaved rates and currency.
type usageRateDraft struct {
	Input, Output, Read, Write, Currency string
}

func usageRate(rate float64) string {
	return strconv.FormatFloat(rate, 'f', -1, 64)
}

func usageRatesFrom(price *usage.Price) usageRateDraft {
	if price == nil {
		return usageRateDraft{Currency: "USD"}
	}
	return usageRateDraft{
		Input: usageRate(price.Input), Output: usageRate(price.Output),
		Read: usageRate(price.CachedRead), Write: usageRate(price.CachedWrite), Currency: price.CleanCurrency(),
	}
}

// Zero rates are valid: a group may omit/clear its price while keeping the
// group itself.
func (draft usageRateDraft) price(model string) (usage.Price, error) {
	price := usage.Price{Model: model, Currency: strings.ToUpper(strings.TrimSpace(draft.Currency))}
	for _, field := range []struct {
		label string
		text  string
		value *float64
	}{
		{T("Input"), draft.Input, &price.Input}, {T("Output"), draft.Output, &price.Output},
		{T("Cache read"), draft.Read, &price.CachedRead}, {T("Cache write"), draft.Write, &price.CachedWrite},
	} {
		text := strings.TrimSpace(field.text)
		if text == "" {
			continue
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return usage.Price{}, errors.New(Tf("%s must be a finite, nonnegative number.", field.label))
		}
		*field.value = value
	}
	if price.Currency == "" {
		price.Currency = "USD"
	}
	return price, nil
}

func (a *App) usageRatesForm(c *mui.Context, draft *usageRateDraft) {
	mui.Row(c).Gap(8).Children(func() {
		for _, field := range []struct {
			label  string
			value  *string
			access string
		}{
			{T("Input"), &draft.Input, T("Group price input")},
			{T("Output"), &draft.Output, T("Group price output")},
			{T("Cache read"), &draft.Read, T("Group price cache read")},
			{T("Cache write"), &draft.Write, T("Group price cache write")},
		} {
			mui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				mutedText(c, field.label, 9).SingleLine()
				mui.TextInput(c, field.value).Label(field.access).Placeholder("0")
			})
		}
	})
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		mutedText(c, T("Currency"), 10)
		mui.TextInput(c, &draft.Currency).Label(T("Group price currency")).Placeholder("USD").MaxLength(8).Width(80)
		mutedText(c, T("Shown as entered; currencies are never converted."), 9).Grow(1)
	})
}
