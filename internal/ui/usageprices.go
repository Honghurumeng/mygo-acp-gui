package ui

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/usage"
)

// Group and standalone price editors keep independent rate drafts, so changing
// a tab cannot save a model price with the previous group's rates.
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

// Zero rates are valid draft values. The standalone editor requires a positive
// rate; a group may omit/clear its price while keeping the group itself.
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

func (a *App) usageRatesForm(c *mui.Context, draft *usageRateDraft, group bool) {
	mui.Row(c).Gap(8).Children(func() {
		for _, field := range []struct {
			label       string
			value       *string
			access      string
			groupAccess string
		}{
			{T("Input"), &draft.Input, T("Price input"), T("Group price input")},
			{T("Output"), &draft.Output, T("Price output"), T("Group price output")},
			{T("Cache read"), &draft.Read, T("Price cache read"), T("Group price cache read")},
			{T("Cache write"), &draft.Write, T("Price cache write"), T("Group price cache write")},
		} {
			mui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				mutedText(c, field.label, 9).SingleLine()
				label := field.access
				if group {
					label = field.groupAccess
				}
				mui.TextInput(c, field.value).Label(label).Placeholder("0")
			})
		}
	})
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		mutedText(c, T("Currency"), 10)
		label := T("Price currency")
		if group {
			label = T("Group price currency")
		}
		mui.TextInput(c, &draft.Currency).Label(label).Placeholder("USD").MaxLength(8).Width(80)
		mutedText(c, T("Shown as entered; currencies are never converted."), 9).Grow(1)
	})
}

func (a *App) usagePricesTab(c *mui.Context) {
	t := c.Theme()
	mui.Row(c).Fill().Gap(12).Children(func() {
		mui.Column(c).Width(320).FillHeight().Gap(6).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Saved prices")).FontSize(12).Bold().Grow(1)
				if quietButton(c, T("New price")).FontSize(10).Clicked() {
					a.resetUsagePriceDraft()
				}
			})
			mutedText(c, T("Full model prices override group prices; bare model names are the fallback."), 9)
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).FillWidth().Gap(2).Children(func() {
					if len(a.Usage.Prices) == 0 {
						mutedText(c, T("No prices yet. Add one on the right."), 10).Padding(8, 4)
					}
					for _, price := range slices.Clone(a.Usage.Prices) {
						c.Key(price.Model)
						row := mui.Row(c).FillWidth().Gap(6).AlignItems(mui.Center).Radius(6)
						if strings.EqualFold(a.UsagePriceDraftKey, price.Model) {
							row.Background(t.Accent.Alpha(0.12))
						} else if row.Hovered() {
							row.Background(t.SurfaceHover)
						}
						row.Children(func() {
							edit := mui.ButtonBase(c).Grow(1).MinWidth(0).Padding(6, 8).
								Label(Tf("Edit price: %s", price.Model))
							edit.Children(func() {
								mui.Column(c).FillWidth().Gap(2).Children(func() {
									mui.Text(c, price.Model).FontSize(11).SingleLine()
									mutedText(c, Tf("In %s · Out %s · Cache read %s · Cache write %s · %s",
										usageRate(price.Input), usageRate(price.Output), usageRate(price.CachedRead),
										usageRate(price.CachedWrite), price.CleanCurrency()), 9)
								})
							})
							if edit.Clicked() {
								a.startUsagePriceDraft(price.Model, price.Model)
							}
							if dangerButton(c, T("Delete")).FontSize(9).
								Label(Tf("Delete price: %s", price.Model)).Clicked() {
								a.Usage.RemovePrice(price.Model)
								if strings.EqualFold(a.UsagePriceDraftKey, price.Model) {
									a.resetUsagePriceDraft()
								}
								a.saveUsage()
							}
						})
					}
				})
			})
		})
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Scroll(c).Grow(1).FillHeight().Children(func() {
			mui.Column(c).FillWidth().Gap(8).Children(func() { a.usagePriceForm(c) })
		})
	})
}

func (a *App) usagePriceForm(c *mui.Context) {
	title := T("Add a price")
	if a.UsagePriceDraftKey != "" {
		title = T("Edit a price")
	}
	mui.Text(c, title).FontSize(12).Bold()
	mutedText(c, T("Rates are per million tokens, in the currency you type. A blank rate is free."), 9)
	mui.Column(c).Gap(8).Padding(10, 12).Radius(8).Background(c.Theme().Surface).Children(func() {
		settingsHeading(c, T("Model"), T("A full model value (provider/model), a bare model name, or a group name."))
		mui.TextInput(c, &a.UsagePriceModel).Label(T("Price model")).Placeholder("claude-sonnet-4")
		a.usageRatesForm(c, &a.UsagePriceRates, false)
		if notice := strings.TrimSpace(a.UsagePriceNotice); notice != "" {
			mui.Text(c, notice).FontSize(10).TextColor(c.Theme().Danger).Selectable()
		}
		mui.Row(c).Gap(8).Children(func() {
			if primaryButton(c, T("Save price")).Clicked() {
				a.saveUsagePriceDraft()
			}
			if a.UsagePriceDraftKey != "" && quietButton(c, T("Cancel")).FontSize(10).Clicked() {
				a.resetUsagePriceDraft()
			}
		})
	})
}

func (a *App) startUsagePriceDraft(key, model string) {
	a.UsagePriceDraftKey = strings.TrimSpace(key)
	a.UsagePriceNotice = ""
	price := a.Usage.PriceByKey(a.UsagePriceDraftKey)
	a.UsagePriceModel = strings.TrimSpace(model)
	if price != nil {
		a.UsagePriceModel = price.Model
	}
	a.UsagePriceRates = usageRatesFrom(price)
}

func (a *App) resetUsagePriceDraft() {
	a.startUsagePriceDraft("", "")
}

func (a *App) saveUsagePriceDraft() {
	name := strings.TrimSpace(a.UsagePriceModel)
	if name == "" {
		a.UsagePriceNotice = T("A price needs a model name.")
		return
	}
	price, err := a.UsagePriceRates.price(name)
	if err != nil {
		a.UsagePriceNotice = err.Error()
		return
	}
	if !price.Valid() {
		a.UsagePriceNotice = T("A price needs at least one positive rate.")
		return
	}
	if key := a.UsagePriceDraftKey; key != "" && !strings.EqualFold(key, name) {
		a.Usage.RemovePrice(key)
	}
	a.Usage.SetPrice(price)
	a.startUsagePriceDraft(name, name)
	a.saveUsage()
}
