package tui

import (
	"fmt"
	"strings"

	"github.com/adivyoseph/ccd_htop/pkg/htop"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const title = "ccd_view"

// Menu item ids. Those of the views double as their page names.
const (
	summaryItem = "summary"
	ccdItem     = "ccd"
	exitItem    = "exit"
)

// menuItems are the entries of the bottom menu bar, from left to right.
var menuItems = []struct {
	key   tcell.Key
	id    string
	label string
}{
	{tcell.KeyF1, summaryItem, "Summary"},
	{tcell.KeyF2, ccdItem, "CCD"},
	{tcell.KeyF4, exitItem, "Exit"},
}

// newApp builds the UI: a title header, the current view, and a menu bar.
func newApp() *tview.Application {
	app := tview.NewApplication()

	header := tview.NewTextView().
		SetText(title).
		SetTextAlign(tview.AlignCenter).
		SetTextColor(tcell.ColorBlack)
	header.SetBackgroundColor(tcell.ColorGreen)

	summary := newSummaryView(htop.GetTopology())
	go summary.refreshLoop(app)

	pages := tview.NewPages().
		AddPage(summaryItem, summary, true, true).
		AddPage(ccdItem, newPlaceholder("CCD"), true, false)

	menu := newMenu(func(id string) {
		if id == exitItem {
			app.Stop()
			return
		}
		pages.SwitchToPage(id)
	})
	menu.Highlight(summaryItem)
	// Clicking the menu must not take the scroll keys away from the view.
	menu.SetFocusFunc(func() { app.SetFocus(pages) })

	app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		for _, item := range menuItems {
			if event.Key() == item.key {
				menu.Highlight(item.id)
				return nil
			}
		}
		return event
	})

	layout := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(header, 1, 0, false).
		AddItem(pages, 0, 1, true).
		AddItem(menu, 1, 0, false)

	return app.SetRoot(layout, true).EnableMouse(true)
}

// newMenu returns the menu bar. The selected item is the highlighted one, set
// by a mouse click or by calling Highlight; onSelect runs when it changes.
func newMenu(onSelect func(id string)) *tview.TextView {
	var text strings.Builder
	for _, item := range menuItems {
		fmt.Fprintf(&text, `["%s"]%s %s[""]  `, item.id, tcell.KeyNames[item.key], item.label)
	}
	menu := tview.NewTextView().
		SetRegions(true).
		SetWrap(false).
		SetTextColor(tcell.ColorBlack).
		SetText(text.String()).
		SetHighlightedFunc(func(added, _, _ []string) {
			if len(added) > 0 {
				onSelect(added[0])
			}
		})
	menu.SetBackgroundColor(tcell.ColorTeal)
	return menu
}

// newPlaceholder returns an empty bordered view.
// TODO: replace with the real CCD view.
func newPlaceholder(name string) tview.Primitive {
	return tview.NewBox().SetBorder(true).SetTitle(" " + name + " ")
}
