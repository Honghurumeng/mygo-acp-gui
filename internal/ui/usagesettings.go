package ui

import (
	"slices"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/usage"
)

const (
	usageTabGroups      = "groups"
	usageTabAssignments = "assignments"
)

func (a *App) openUsageSettings() {
	if a.UsageTab != usageTabGroups && a.UsageTab != usageTabAssignments {
		a.UsageTab = usageTabGroups
	}
	a.UsageNotice = ""
	a.UsageModelFilter = ""
	a.resetUsageGroupDraft()
	a.UsageSettingsOpen = true
}

func (a *App) usageSettingsDialog(c *mui.Context) {
	width, height := c.Size()
	c.Key("usage-settings")
	mui.Modal(c, &a.UsageSettingsOpen, func() {
		mui.Column(c).Gap(12).Width(min(float32(880), width-80)).
			Height(min(float32(530), height-96)).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, T("Usage settings")).FontSize(18).Bold().Grow(1)
				if quietButton(c, T("Back to usage")).FontSize(11).Clicked() {
					a.UsageSettingsOpen = false
				}
				if primaryButton(c, T("Close")).Clicked() {
					a.UsageSettingsOpen = false
					a.UsageOpen = false
				}
			})
			mui.Row(c).Gap(4).Shrink(0).Children(func() {
				a.usageTabButton(c, usageTabGroups, T("Model groups"))
				a.usageTabButton(c, usageTabAssignments, T("Model assignments"))
			})
			mui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				c.Key("usage-settings-tab:" + a.UsageTab)
				switch a.UsageTab {
				case usageTabAssignments:
					a.usageAssignmentsTab(c)
				default:
					a.usageGroupsTab(c)
				}
			})
			if notice := strings.TrimSpace(a.UsageNotice); notice != "" {
				mui.Text(c, notice).FontSize(10).TextColor(c.Theme().Danger).Selectable()
			}
		})
	})
}

func (a *App) usageTabButton(c *mui.Context, id, label string) {
	// Subtract the new outline from the old padding to keep the footprint.
	b := choiceButton(c, label, a.UsageTab == id).Padding(4, 9).FontSize(11).
		Role(mui.RoleTab).AccessSelected(a.UsageTab == id)
	if b.Clicked() {
		a.UsageTab = id
		a.UsageNotice = ""
	}
}

func (a *App) usageGroupsTab(c *mui.Context) {
	t := c.Theme()
	mui.Row(c).Fill().Gap(12).Children(func() {
		mui.Column(c).Width(320).FillHeight().Gap(6).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Model groups")).FontSize(12).Bold().Grow(1)
				if quietButton(c, T("New group")).FontSize(10).Clicked() {
					a.resetUsageGroupDraft()
				}
			})
			mutedText(c, T("Groups are the models shown in the chart. Assigned model values share this name and price."), 10)
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(2).FillWidth().Children(func() {
					if len(a.Usage.Groups) == 0 {
						mutedText(c, T("No groups yet. Create one, then assign recorded models to it."), 10).Padding(8, 4)
					}
					// A delete mutates the original slice during this build;
					// iterate a snapshot to keep later row keys unique.
					for i, group := range slices.Clone(a.Usage.Groups) {
						c.Key("group:" + group.Name)
						row := mui.Row(c).FillWidth().Gap(6).AlignItems(mui.Center).Radius(6)
						fill := t.Background
						if a.UsageGroupIndex == i {
							fill = t.Accent.Alpha(0.12).Over(t.Background)
						} else if row.Hovered() {
							fill = t.SurfaceHover.Over(t.Background)
						}
						row.Background(fill).TextColor(controlTextColor(t.Text, fill))
						row.Children(func() {
							edit := mui.ButtonBase(c).Grow(1).MinWidth(0).Padding(6, 8).
								Label(Tf("Edit group: %s", group.Name))
							edit.Children(func() {
								mui.Column(c).Gap(2).FillWidth().Children(func() {
									mui.Text(c, group.Name).FontSize(11).Bold().SingleLine()
									count := a.usageGroupModelCount(group.Name)
									label := Tf("%d assigned models", count)
									if count == 1 {
										label = T("1 assigned model")
									}
									mutedText(c, label, 9).TextColor(controlTextColor(t.TextMuted, fill))
									if price := a.Usage.PriceByKey(group.Name); price != nil {
										mutedText(c, Tf("In %s · Out %s · %s", usageRate(price.Input), usageRate(price.Output), price.CleanCurrency()), 9).TextColor(controlTextColor(t.TextMuted, fill)).SingleLine()
									}
								})
							})
							if edit.Clicked() {
								a.startUsageGroupDraft(i)
							}
							if dangerButton(c, T("Delete")).FontSize(9).
								Label(Tf("Delete group: %s", group.Name)).Clicked() {
								a.deleteUsageGroup(i)
							}
						})
					}
				})
			})
		})
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Scroll(c).Grow(1).FillHeight().Children(func() {
			mui.Column(c).FillWidth().Gap(8).Children(func() { a.usageGroupForm(c) })
		})
	})
}

func (a *App) usageGroupForm(c *mui.Context) {
	title := T("Add a group")
	if a.UsageGroupIndex >= 0 {
		title = T("Edit group")
	}
	mui.Text(c, title).FontSize(12).Bold()
	settingsHeading(c, T("Name"), T("The model name this group shows in the chart."))
	mui.TextInput(c, &a.UsageGroupName).Label(T("Group name")).Placeholder("Claude")
	mui.Column(c).Gap(6).Padding(10, 12).Radius(8).Background(c.Theme().Surface).Children(func() {
		mui.Text(c, T("Price per million tokens")).FontSize(11).Bold()
		mutedText(c, T("Leave all rates blank or zero to keep the group unpriced. Reasoning tokens are included in output."), 9)
		a.usageRatesForm(c, &a.UsageGroupRates)
	})
	mutedText(c, T("Saved full model prices override the group price."), 9)
	if a.UsageGroupIndex >= 0 {
		mutedText(c, T("Use Model assignments to choose which recorded models belong to this group."), 10)
		if a.UsageGroupModels != "" {
			mutedText(c, T("Existing model matching rules are preserved; individual assignments take priority."), 9)
		}
	}
	if notice := strings.TrimSpace(a.UsageGroupNotice); notice != "" {
		mui.Text(c, notice).FontSize(10).TextColor(c.Theme().Danger).Selectable()
	}
	mui.Row(c).Gap(8).Children(func() {
		if primaryButton(c, T("Save group")).Clicked() {
			a.saveUsageGroupDraft()
		}
		if a.UsageGroupIndex >= 0 && quietButton(c, T("Cancel")).FontSize(10).Clicked() {
			a.resetUsageGroupDraft()
		}
	})
}

func (a *App) usageGroupModelCount(name string) int {
	count := 0
	for _, row := range a.usageRecordedModels() {
		if group := a.Usage.GroupFor(row.Label); group != nil && strings.EqualFold(group.Name, name) {
			count++
		}
	}
	return count
}

func (a *App) startUsageGroupDraft(index int) {
	if index < 0 || index >= len(a.Usage.Groups) {
		a.resetUsageGroupDraft()
		return
	}
	group := a.Usage.Groups[index]
	a.UsageGroupIndex = index
	a.UsageGroupName = group.Name
	// Preserve legacy patterns; new groups use explicit model assignments.
	a.UsageGroupModels = strings.Join(group.Models, ", ")
	a.UsageGroupRates = usageRatesFrom(a.Usage.PriceByKey(group.Name))
	a.UsageGroupNotice = ""
}

func (a *App) resetUsageGroupDraft() {
	a.UsageGroupIndex = -1
	a.UsageGroupName = ""
	a.UsageGroupModels = ""
	a.UsageGroupRates = usageRatesFrom(nil)
	a.UsageGroupNotice = ""
}

// Validate the entire name/rate draft before mutating either the group or its
// price. Empty groups are useful: create first, then assign recorded models.
func (a *App) saveUsageGroupDraft() {
	group := usage.CleanGroup(usage.Group{Name: a.UsageGroupName, Models: usage.SplitModels(a.UsageGroupModels)})
	if group.Name == "" {
		a.UsageGroupNotice = T("A group needs a name.")
		return
	}
	if existing := a.Usage.GroupIndex(group.Name); existing >= 0 && existing != a.UsageGroupIndex {
		a.UsageGroupNotice = T("A group with this name already exists.")
		return
	}
	oldName := ""
	if a.UsageGroupIndex >= 0 && a.UsageGroupIndex < len(a.Usage.Groups) {
		oldName = a.Usage.Groups[a.UsageGroupIndex].Name
	}
	// Legacy prices share a namespace with model names. Do not silently
	// adopt, overwrite or later delete an unrelated price while creating or
	// renaming a group; editing that group's existing key remains allowed.
	if !strings.EqualFold(oldName, group.Name) && a.Usage.PriceByKey(group.Name) != nil {
		a.UsageGroupNotice = T("This name is already used by a saved price. Choose another group name.")
		return
	}
	price, err := a.UsageGroupRates.price(group.Name)
	if err != nil {
		a.UsageGroupNotice = err.Error()
		return
	}
	a.Usage.SetGroup(a.UsageGroupIndex, group)
	if price.Valid() {
		a.Usage.SetPrice(price)
	} else {
		a.Usage.RemovePrice(group.Name)
	}
	a.startUsageGroupDraft(a.Usage.GroupIndex(group.Name))
	a.UsageRow = ""
	a.saveUsage()
}

func (a *App) deleteUsageGroup(index int) {
	if index < 0 || index >= len(a.Usage.Groups) {
		return
	}
	name := a.Usage.Groups[index].Name
	// Also explicitly ungroup recorded legacy-pattern members, so deleting
	// a group does not unexpectedly move them into another wildcard group.
	for _, row := range a.usageRecordedModels() {
		if group := a.Usage.GroupFor(row.Label); group != nil && strings.EqualFold(group.Name, name) {
			a.Usage.AssignModel(row.Label, "")
		}
	}
	a.Usage.RemoveGroup(index)
	if a.UsageGroupIndex >= index {
		a.resetUsageGroupDraft()
	}
	a.UsageRow = ""
	a.saveUsage()
}

func (a *App) usageAssignmentsTab(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Fill().Gap(8).Children(func() {
		mui.Text(c, T("Recorded models")).FontSize(12).Bold()
		mutedText(c, T("Assign any model with recorded usage, across all months and years. Ungrouped models still appear in the chart."), 10)
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			merged := a.Usage.MergeModels
			if mui.Switch(c, &merged).Label(T("Merge same model names")).Changed() {
				a.Usage.MergeModels = merged
				a.UsageRow = ""
				a.saveUsage()
			}
			mutedText(c, T("Only ungrouped models are affected. Custom groups always stay together."), 9).Grow(1)
		})
		mui.TextInput(c, &a.UsageModelFilter).Label(T("Find a model")).Placeholder(T("Filter recorded models…"))
		mui.Row(c).Gap(12).FillWidth().Padding(4, 8).Children(func() {
			mutedText(c, T("Full model values"), 9).Bold().Grow(1)
			mutedText(c, T("Tokens"), 9).Bold().Width(82).TextAlign(mui.End)
			mutedText(c, T("Group"), 9).Bold().Width(190)
		})
		mui.Scroll(c).Grow(1).Children(func() {
			mui.Column(c).FillWidth().Gap(2).Children(func() {
				filter := strings.ToLower(strings.TrimSpace(a.UsageModelFilter))
				count := 0
				for _, row := range a.usageRecordedModels() {
					if filter != "" && !strings.Contains(strings.ToLower(row.Label), filter) {
						continue
					}
					count++
					c.Key(row.Key)
					item := mui.Row(c).FillWidth().Gap(12).AlignItems(mui.Center).Padding(4, 8).Radius(6)
					if item.Hovered() {
						item.Background(t.SurfaceHover)
					}
					item.Children(func() {
						mui.Text(c, row.Label).FontSize(11).Grow(1).MinWidth(0).SingleLine().Tooltip(row.Label)
						mutedText(c, formatCount(row.Tokens.Total()), 10).Width(82).Shrink(0).TextAlign(mui.End)
						a.usageModelGroupSelect(c, row.Label)
					})
				}
				if count == 0 {
					message := T("No recorded models match this filter.")
					if len(a.usageRecordedModels()) == 0 {
						message = T("No models with recorded usage yet.")
					}
					mutedText(c, message, 10).Padding(8)
				}
			})
		})
	})
}

func (a *App) usageModelGroupSelect(c *mui.Context, model string) {
	t := c.Theme()
	selected := ""
	if group := a.Usage.GroupFor(model); group != nil {
		selected = group.Name
	}
	sel := mui.SelectBase(c, &selected)
	sel.Trigger.Width(190).Shrink(0).Gap(6).Padding(5, 8).Radius(6).
		Background(t.Surface).Label(Tf("Model group: %s", model)).Children(func() {
		label := selected
		if label == "" {
			label = T("Ungrouped")
		}
		mui.Text(c, label).FontSize(10).Grow(1).MinWidth(0).SingleLine()
		expandArrow(c, true, 10)
	})
	sel.Popup(func(panel mui.Element) {
		panel.Width(190).Padding(4).Radius(8).Background(t.Background).Border(1, t.Border)
		mui.Scroll(c).MaxHeight(240).Children(func() {
			mui.Column(c).FillWidth().Gap(1).Children(func() {
				option := func(value, label string) {
					item := sel.Item(value).Padding(6, 8).Radius(5).Label(label)
					if item.Highlighted() {
						item.Background(t.SurfaceHover)
					}
					item.Children(func() { mui.Text(c, label).FontSize(10).SingleLine() })
				}
				option("", T("Ungrouped"))
				for _, group := range a.Usage.Groups {
					option(group.Name, group.Name)
				}
			})
		})
	})
	if sel.Trigger.Changed() && a.Usage.AssignModel(model, selected) {
		a.UsageRow = ""
		a.saveUsage()
	}
}
