package desktop

import (
	"container/heap"
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type gitLaneRun struct {
	first, last int // Half-row coordinates. An open run has last == -1.
}

type gitGraphRow struct {
	lane    int
	forks   []int
	shallow bool
}

type gitHistoryGraph struct {
	rows    []gitGraphRow
	lanes   [][]gitLaneRun
	free    gitFreeLanes
	targets map[string]int
}

type gitFreeLanes []int

func (p gitFreeLanes) Len() int           { return len(p) }
func (p gitFreeLanes) Less(i, j int) bool { return p[i] < p[j] }
func (p gitFreeLanes) Swap(i, j int)      { p[i], p[j] = p[j], p[i] }
func (p *gitFreeLanes) Push(v any)        { *p = append(*p, v.(int)) }
func (p *gitFreeLanes) Pop() any {
	end := len(*p) - 1
	value := (*p)[end]
	*p = (*p)[:end]
	return value
}

func (g *gitHistoryGraph) takeLane() int {
	if len(g.free) != 0 {
		return heap.Pop(&g.free).(int)
	}
	lane := len(g.lanes)
	g.lanes = append(g.lanes, nil)
	return lane
}

func (g *gitHistoryGraph) appendRows(commits []sdk.Commit) {
	if g.targets == nil {
		g.targets = make(map[string]int)
	}
	for _, commit := range commits {
		row := 2*len(g.rows) + 1
		lane, pending := g.targets[commit.OID]
		if pending {
			runs := g.lanes[lane]
			runs[len(runs)-1].last = row
			delete(g.targets, commit.OID)
		} else {
			lane = g.takeLane()
		}
		entry := gitGraphRow{lane: lane, shallow: commit.Shallow}
		reused := false
		for _, parent := range commit.ParentOIDs {
			next, pending := g.targets[parent]
			if !pending {
				if !reused {
					next, reused = lane, true
				} else {
					next = g.takeLane()
				}
				start := row
				if next != lane {
					start++
				}
				g.targets[parent] = next
				g.lanes[next] = append(g.lanes[next], gitLaneRun{first: start, last: -1})
			}
			if next != lane && !slices.Contains(entry.forks, next) {
				entry.forks = append(entry.forks, next)
			}
		}
		if !reused {
			heap.Push(&g.free, lane)
		}
		g.rows = append(g.rows, entry)
	}
}

func (g *gitHistoryGraph) width() float32 {
	return max(60, 20+12*float32(len(g.lanes)))
}

func (g *gitHistoryGraph) draw(c *ui.Context, row int) {
	colors := paletteColors(c)
	windowWidth, _ := c.Size()
	inks := [...]ui.Color{colors.action, colors.muted, colors.focus, colors.text}
	entry := g.rows[row]
	ui.Box(c).FillWidth().FillHeight().PassThrough().Draw(func(p *ui.Painter, bounds ui.Rect) {
		first, last := 2*row, 2*row+2
		x := func(lane int) float32 { return bounds.X + 6 + 12*float32(lane) }
		y := func(halfRow int) float32 { return bounds.Y + bounds.H*float32(halfRow-first)/2 }
		startLane := max(0, int(-bounds.X/12)-1)
		endLane := min(len(g.lanes), int((windowWidth-bounds.X)/12)+2)
		for lane := startLane; lane < endLane; lane++ {
			runs := g.lanes[lane]
			index := sort.Search(len(runs), func(i int) bool { return runs[i].last < 0 || runs[i].last >= first })
			for _, run := range runs[index:] {
				if run.first > last {
					break
				}
				end := last
				if run.last >= 0 {
					end = min(last, run.last)
				}
				start := max(first, run.first)
				if start < end {
					p.Line(x(lane), y(start), x(lane), y(end), 1.5, inks[lane%len(inks)])
				}
			}
		}
		for _, lane := range entry.forks {
			p.StrokePolyline([][2]float32{{x(entry.lane), y(first + 1)}, {x(lane), y(last)}},
				1.5, inks[lane%len(inks)])
		}
		dot := ui.Rect{X: x(entry.lane) - 3.5, Y: y(first+1) - 3.5, W: 7, H: 7}
		ink := inks[entry.lane%len(inks)]
		p.Fill(dot, ink, 4)
		if entry.shallow {
			p.Fill(ui.Rect{X: dot.X + 2, Y: dot.Y + 2, W: 3, H: 3}, colors.surface, 2)
		}
	})
}
