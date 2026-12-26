package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/adivyoseph/ccd_htop/pkg/htop"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	refreshInterval = 1500 * time.Millisecond

	maxCCDsPerRow = 8
	ccdGap        = 1 // blank columns between CCDs
	// minCCDWidth fits a caption and "[100.0% 5000MHz]". CCDs that would get
	// narrower than this wrap to another row.
	minCCDWidth = 20
)

type summaryCCD struct {
	id   int
	cpus []int // SMT siblings are adjacent
}

type summaryNode struct {
	id   int
	ccds []summaryCCD
}

// summaryView shows a usage bar per CPU, grouped by NUMA node and CCD.
type summaryView struct {
	*tview.Box
	nodes  []summaryNode
	meters []htop.CPUMeter // indexed by CPU number; nil until the first refresh
	err    error           // from the last refresh
	scroll int             // first content line shown
}

func newSummaryView(topology htop.TopologyStruct) *summaryView {
	v := &summaryView{Box: tview.NewBox()}
	v.SetBorder(true).SetTitle(" Summary ")
	for _, node := range topology.Nodes {
		n := summaryNode{id: node.ID}
		for _, ccd := range node.CCDs {
			c := summaryCCD{id: ccd.ID}
			for _, core := range ccd.Cores {
				for _, cpu := range core.CPUs {
					if cpu != htop.NoCPU {
						c.cpus = append(c.cpus, cpu)
					}
				}
			}
			n.ccds = append(n.ccds, c)
		}
		v.nodes = append(v.nodes, n)
	}
	return v
}

// refreshLoop samples the CPUs every refreshInterval and redraws. It never
// returns; sampling runs here so that slow reads do not block the UI.
func (v *summaryView) refreshLoop(app *tview.Application) {
	for range time.Tick(refreshInterval) {
		err := htop.UpdateUsage()
		var meters []htop.CPUMeter
		if err == nil {
			meters = htop.GetMeters()
		}
		app.QueueUpdateDraw(func() {
			v.err = err
			if err == nil {
				v.meters = meters
			}
		})
	}
}

// Draw implements tview.Primitive.
func (v *summaryView) Draw(screen tcell.Screen) {
	v.DrawForSubclass(screen, v)
	x, y, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	if v.err != nil {
		tview.Print(screen, tview.Escape("update failed: "+v.err.Error()), x, y, width, tview.AlignLeft, tcell.ColorRed)
		y++
		height--
	}

	perRow := v.ccdsPerRow(width)
	v.scroll = max(0, min(v.scroll, v.contentHeight(perRow)-height))
	ccdWidth := (width+ccdGap)/perRow - ccdGap

	// line is the content line being drawn; only those in view are printed.
	line := 0
	visible := func(l int) (int, bool) {
		row := l - v.scroll
		return y + row, row >= 0 && row < height
	}
	for i, node := range v.nodes {
		if i > 0 {
			line++
		}
		if sy, ok := visible(line); ok {
			tview.Print(screen, fmt.Sprintf("[::b]NUMA node %d", node.id), x, sy, width, tview.AlignLeft, tcell.ColorYellow)
		}
		line++
		for start := 0; start < len(node.ccds); start += perRow {
			row := node.ccds[start:min(start+perRow, len(node.ccds))]
			for col, ccd := range row {
				cx := x + col*(ccdWidth+ccdGap)
				if sy, ok := visible(line); ok {
					tview.Print(screen, fmt.Sprintf("CCD %d", ccd.id), cx, sy, ccdWidth, tview.AlignLeft, tcell.ColorTeal)
				}
				for j, cpu := range ccd.cpus {
					if sy, ok := visible(line + 1 + j); ok {
						v.drawMeter(screen, cx, sy, ccdWidth, cpu)
					}
				}
			}
			line += rowHeight(row)
		}
	}
}

// ccdsPerRow returns how many CCDs to place side by side. It is the same for
// all nodes, so that their columns line up.
func (v *summaryView) ccdsPerRow(width int) int {
	most := 1
	for _, node := range v.nodes {
		most = max(most, len(node.ccds))
	}
	fit := max(1, (width+ccdGap)/(minCCDWidth+ccdGap))
	return min(most, fit, maxCCDsPerRow)
}

// contentHeight returns the number of lines Draw needs to show everything.
func (v *summaryView) contentHeight(perRow int) int {
	lines := len(v.nodes) - 1 // blank lines between nodes
	for _, node := range v.nodes {
		lines++
		for start := 0; start < len(node.ccds); start += perRow {
			lines += rowHeight(node.ccds[start:min(start+perRow, len(node.ccds))])
		}
	}
	return lines
}

// rowHeight returns the lines used by CCDs placed side by side.
func rowHeight(ccds []summaryCCD) int {
	most := 0
	for _, ccd := range ccds {
		most = max(most, len(ccd.cpus))
	}
	return most + 1 // the CCD title
}

// drawMeter draws one CPU in the style of htop's bar meter:
//
//	12[||||||      31.4% 4500MHz]
func (v *summaryView) drawMeter(screen tcell.Screen, x, y, width, cpu int) {
	plain := tcell.StyleDefault.Background(tview.Styles.PrimitiveBackgroundColor)
	put := func(x int, s string, style tcell.Style) {
		for i, r := range s {
			screen.SetContent(x+i, y, r, nil, style)
		}
	}

	caption := fmt.Sprintf("%3d", cpu)
	barWidth := width - len(caption) - 2
	if barWidth < 1 {
		return
	}
	put(x, caption, plain.Foreground(tcell.ColorTeal))
	x += len(caption)
	put(x, "[", plain.Bold(true))
	put(x+1+barWidth, "]", plain.Bold(true))
	x++

	if cpu >= len(v.meters) {
		return // no sample yet
	}
	meter := v.meters[cpu]
	text := "offline"
	if meter.Online {
		freq := "N/A"
		if meter.FreqMHz > 0 {
			freq = fmt.Sprintf("%4dMHz", meter.FreqMHz)
		}
		text = fmt.Sprintf("%.1f%% %s", meter.Percent(), freq)
	}
	text = text[:min(len(text), barWidth)]
	bar := []byte(strings.Repeat(" ", barWidth-len(text)) + text)

	// Each share colors its part of the bar, including any text over it.
	offset := 0
	for _, part := range []struct {
		percent float64
		color   tcell.Color
	}{
		{meter.Nice, tcell.ColorBlue},
		{meter.User, tcell.ColorGreen},
		{meter.System, tcell.ColorRed},
		{meter.Virtual, tcell.ColorTeal},
	} {
		size := int(math.Ceil(part.percent / 100 * float64(barWidth)))
		for end := min(offset+size, barWidth); offset < end; offset++ {
			if bar[offset] == ' ' {
				bar[offset] = '|'
			}
			put(x+offset, string(bar[offset]), plain.Foreground(part.color))
		}
	}
	put(x+offset, string(bar[offset:]), plain.Foreground(tcell.ColorGray))
}

// InputHandler scrolls the view when it does not fit the screen.
func (v *summaryView) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return v.WrapInputHandler(func(event *tcell.EventKey, _ func(tview.Primitive)) {
		_, _, _, page := v.GetInnerRect()
		switch event.Key() {
		case tcell.KeyUp:
			v.scrollBy(-1)
		case tcell.KeyDown:
			v.scrollBy(1)
		case tcell.KeyPgUp:
			v.scrollBy(-page)
		case tcell.KeyPgDn:
			v.scrollBy(page)
		}
	})
}

// MouseHandler scrolls with the mouse wheel.
func (v *summaryView) MouseHandler() func(tview.MouseAction, *tcell.EventMouse, func(tview.Primitive)) (bool, tview.Primitive) {
	return v.WrapMouseHandler(func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(tview.Primitive)) (bool, tview.Primitive) {
		if !v.InRect(event.Position()) {
			return false, nil
		}
		switch action {
		case tview.MouseLeftDown:
			setFocus(v)
		case tview.MouseScrollUp:
			v.scrollBy(-3)
		case tview.MouseScrollDown:
			v.scrollBy(3)
		default:
			return false, nil
		}
		return true, nil
	})
}

// scrollBy moves the view by lines; Draw limits it to the content.
func (v *summaryView) scrollBy(lines int) {
	v.scroll = max(0, v.scroll+lines)
}
