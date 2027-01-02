package docedit

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strconv"
)

// Sizes of a tile and the room around it, as the editor draws them.
const (
	tileWidth   = 72.0
	tileHeight  = 68.0
	hubWidth    = 220.0
	hubHeight   = 56.0
	slotWidth   = 48.0
	subHeight   = 48.0
	nameBelow   = 28.0 // the name under a tile
	columnGap   = 80.0
	rowGap      = 50.0
	labelRoom   = 56.0  // the names of several outputs, right of the tile
	manyLabels  = 168.0 // the same for a tile that has rows
	portRow     = 28.0
	portPitch   = 24.0
	portsOnTile = 3
	slotGap     = 128.0 // from a tile to what is attached under it
	subPitch    = 136.0 // from one attached tile to the next
	groupGap    = 90.0  // between parts of a workflow that nothing connects
)

// place is a node while it is laid out. A placeholder, which has no node, keeps
// the way free for a connection that passes a column.
type place struct {
	node          map[string]any
	id            string
	order         int
	width, height float64
	extra         float64 // room for labels, right of the tile
	outputs       []string
	attached      []*place
	out, in       []*wire
	rank          int
	row           int
	middle        float64 // the tile's vertical middle
	x             float64
	set           bool
}

// wire leads from one place to another in the next column.
type wire struct {
	from, to *place
	port     float64 // how far from the tile's middle it leaves, in px
	share    float64 // the same as a part of a row, for putting rows in order
}

// Tidy lays the nodes out from left to right by what leads to what, with an
// agent's model, memory and tools under it, and no two tiles on each other. The
// whole stays where its upper left corner was. Notes move with the nodes they
// stood behind. It reports whether anything moved.
func Tidy(document Document) bool {
	nodes := objects(document["nodes"])
	byID := map[string]*place{}
	var places []*place
	for index, node := range nodes {
		if text(node["type"]) == annotationType {
			continue
		}
		each := &place{node: node, id: text(node["id"]), order: index, width: tileWidth, height: tileHeight}
		byID[each.id] = each
		places = append(places, each)
	}
	flow := attach(connectionsOf(document), byID)
	var steps []*place
	under := map[*place]bool{}
	for _, each := range places {
		for _, sub := range each.attached {
			under[sub] = true
		}
	}
	for _, each := range places {
		if !under[each] {
			steps = append(steps, each)
		}
	}
	top := 0.0
	for _, group := range groups(steps, flow) {
		top = layOut(group, top) + groupGap
	}
	return write(nodes, places)
}

type lead struct {
	from, to *place
	port     string
}

// attach hangs each attached node under the one it is for, and returns the
// connections that items take.
func attach(connections []connection, byID map[string]*place) []lead {
	var flow []lead
	inFlow := map[*place]bool{}
	for _, each := range connections {
		from, to := byID[each.source], byID[each.target]
		if from == nil || to == nil || each.kind != "main" {
			continue
		}
		inFlow[from], inFlow[to] = true, true
		if !slices.Contains(from.outputs, each.sourcePort) {
			from.outputs = append(from.outputs, each.sourcePort)
		}
		if from != to {
			flow = append(flow, lead{from: from, to: to, port: each.sourcePort})
		}
	}
	owner := map[*place]*place{}
	slots := map[*place]int{}
	for _, each := range connections {
		sub, hub := byID[each.source], byID[each.target]
		if sub == nil || hub == nil || sub == hub || each.kind == "main" {
			continue
		}
		slots[hub]++
		// One that also takes part in the flow stays where the flow has it.
		if inFlow[sub] || owner[sub] != nil || holds(owner, hub, sub) {
			continue
		}
		owner[sub] = hub
		hub.attached = append(hub.attached, sub)
	}
	for sub := range owner {
		sub.height = subHeight
	}
	for hub, count := range slots {
		hub.width, hub.height = math.Max(hubWidth, float64(count)*slotWidth), hubHeight
	}
	for _, each := range byID {
		slices.SortStableFunc(each.outputs, comparePorts)
		if count := len(each.outputs); count > portsOnTile {
			each.height = math.Max(each.height, float64(count)*portRow)
			each.extra = manyLabels
		} else if count > 1 {
			each.extra = labelRoom
		}
	}
	return flow
}

// holds reports whether a node hangs, at some depth, under another.
func holds(owner map[*place]*place, node, under *place) bool {
	for ; node != nil; node = owner[node] {
		if node == under {
			return true
		}
	}
	return false
}

// comparePorts puts outputs in the order a tile has them from the top: an IF's
// true first, a loop's done, a Switch's by number, the one for errors last.
func comparePorts(left, right string) int {
	rank := func(port string) int {
		switch port {
		case "error":
			return math.MaxInt
		case "default":
			return math.MaxInt - 1
		case "false", "loop":
			return 1
		}
		number, _ := strconv.Atoi(port)
		return number
	}
	return cmp.Compare(rank(left), rank(right))
}

func (each *place) offset(port string) float64 {
	count := len(each.outputs)
	if count < 2 {
		return 0
	}
	pitch := portPitch
	if count > portsOnTile {
		pitch = portRow
	}
	return (float64(slices.Index(each.outputs, port)) - float64(count-1)/2) * pitch
}

// groups splits the steps into parts that no connection joins, in the order
// the document has them.
func groups(steps []*place, flow []lead) [][]*place {
	parent := map[*place]*place{}
	for _, step := range steps {
		parent[step] = step
	}
	root := func(step *place) *place {
		for parent[step] != step {
			parent[step] = parent[parent[step]]
			step = parent[step]
		}
		return step
	}
	for _, each := range flow {
		parent[root(each.to)] = root(each.from)
		share := 0.0
		if count := len(each.from.outputs); count > 1 {
			share = (float64(slices.Index(each.from.outputs, each.port))+0.5)/float64(count) - 0.5
		}
		lane := &wire{from: each.from, to: each.to, port: each.from.offset(each.port), share: share}
		each.from.out = append(each.from.out, lane)
		each.to.in = append(each.to.in, lane)
	}
	index := map[*place]int{}
	var found [][]*place
	for _, step := range steps {
		top := root(step)
		at, known := index[top]
		if !known {
			at = len(found)
			index[top] = at
			found = append(found, nil)
		}
		found[at] = append(found[at], step)
	}
	return found
}

// layOut places one group below top, and returns where it ends.
func layOut(group []*place, top float64) float64 {
	columns := makeColumns(group)
	orderRows(columns)
	placeRows(columns)
	placeColumns(columns)
	highest, lowest := math.Inf(1), math.Inf(-1)
	for _, step := range group {
		highest = math.Min(highest, step.middle-step.above())
		lowest = math.Max(lowest, step.middle+step.below())
	}
	for _, step := range group {
		step.middle += top - highest
		step.settle()
	}
	return lowest + top - highest
}

// makeColumns cuts what leads back in a loop and gives each step the column
// after the last one that leads to it.
func makeColumns(group []*place) [][]*place {
	const (
		unseen = iota
		open
		closed
	)
	state := map[*place]int{}
	var sorted []*place
	var visit func(step *place)
	visit = func(step *place) {
		state[step] = open
		step.out = slices.DeleteFunc(step.out, func(lane *wire) bool {
			if state[lane.to] == open {
				lane.to.in = slices.DeleteFunc(lane.to.in, func(other *wire) bool { return other == lane })
				return true
			}
			if state[lane.to] == unseen {
				visit(lane.to)
			}
			return false
		})
		state[step] = closed
		sorted = append(sorted, step)
	}
	starts := slices.Clone(group)
	slices.SortStableFunc(starts, func(left, right *place) int {
		return cmp.Compare(min(len(left.in), 1), min(len(right.in), 1))
	})
	for _, step := range starts {
		if state[step] == unseen {
			visit(step)
		}
	}
	slices.Reverse(sorted)
	last := 0
	for _, step := range sorted {
		for _, lane := range step.in {
			step.rank = max(step.rank, lane.from.rank+1)
		}
		last = max(last, step.rank)
	}
	// A start stands beside the first step it leads to, not in front of all.
	for _, step := range sorted {
		if len(step.in) > 0 || len(step.out) == 0 {
			continue
		}
		nearest := last
		for _, lane := range step.out {
			nearest = min(nearest, lane.to.rank-1)
		}
		step.rank = nearest
	}
	columns := make([][]*place, last+1)
	for _, step := range sorted {
		columns[step.rank] = append(columns[step.rank], step)
	}
	for _, step := range sorted {
		for index, lane := range step.out {
			step.out[index] = spread(lane, columns)
		}
	}
	return columns
}

// spread leads a wire that passes columns through a placeholder in each, and
// returns its first part.
func spread(lane *wire, columns [][]*place) *wire {
	target, first := lane.to, lane
	for rank := lane.from.rank + 1; rank < target.rank; rank++ {
		free := &place{rank: rank, order: lane.from.order}
		columns[rank] = append(columns[rank], free)
		lane.to = free
		free.in = []*wire{lane}
		next := &wire{from: free, to: target}
		free.out = []*wire{next}
		lane = next
	}
	if lane != first {
		target.in[slices.Index(target.in, first)] = lane
	}
	return first
}

// orderRows puts the steps of each column in the order of what leads to them
// and where they lead, back and forth, which takes out most crossings.
func orderRows(columns [][]*place) {
	number := func(column []*place) {
		for row, step := range column {
			step.row = row
		}
	}
	best, fewest := snapshot(columns), math.MaxInt
	for _, column := range columns {
		number(column)
	}
	for round := range 12 {
		forward := round%2 == 0
		for index := range columns {
			if !forward {
				index = len(columns) - 1 - index
			}
			weight := map[*place]float64{}
			for _, step := range columns[index] {
				lanes, sum := step.in, 0.0
				if !forward {
					lanes = step.out
				}
				for _, lane := range lanes {
					if forward {
						sum += float64(lane.from.row) + lane.share
					} else {
						sum += float64(lane.to.row) - lane.share
					}
				}
				weight[step] = float64(step.row)
				if len(lanes) > 0 {
					weight[step] = sum / float64(len(lanes))
				}
			}
			slices.SortStableFunc(columns[index], func(left, right *place) int { return cmp.Compare(weight[left], weight[right]) })
			number(columns[index])
		}
		if found := crossings(columns); found < fewest {
			best, fewest = snapshot(columns), found
		}
		if fewest == 0 {
			break
		}
	}
	for index, column := range best {
		copy(columns[index], column)
		number(columns[index])
	}
}

func snapshot(columns [][]*place) [][]*place {
	copied := make([][]*place, len(columns))
	for index, column := range columns {
		copied[index] = slices.Clone(column)
	}
	return copied
}

// crossings counts the wires that cross between neighbouring columns.
func crossings(columns [][]*place) int {
	found := 0
	for _, column := range columns {
		var lanes []*wire
		for _, step := range column {
			lanes = append(lanes, step.out...)
		}
		start := func(lane *wire) float64 { return float64(lane.from.row) + lane.share }
		slices.SortStableFunc(lanes, func(left, right *wire) int {
			return cmp.Or(cmp.Compare(start(left), start(right)), cmp.Compare(left.to.row, right.to.row))
		})
		// Each pair that ends the other way round crosses.
		ends := make([]int, len(lanes))
		for index, lane := range lanes {
			ends[index] = lane.to.row
		}
		_, crossed := countInversions(ends)
		found += crossed
	}
	return found
}

func countInversions(list []int) (sorted []int, found int) {
	if len(list) < 2 {
		return list, 0
	}
	left, one := countInversions(slices.Clone(list[:len(list)/2]))
	right, two := countInversions(slices.Clone(list[len(list)/2:]))
	found = one + two
	for len(left) > 0 && len(right) > 0 {
		if left[0] <= right[0] {
			sorted, left = append(sorted, left[0]), left[1:]
			continue
		}
		found += len(left)
		sorted, right = append(sorted, right[0]), right[1:]
	}
	return append(append(sorted, left...), right...), found
}

// placeRows gives each step the height of what it is connected with, as near as
// the steps above and below it in the column allow.
func placeRows(columns [][]*place) {
	for _, column := range columns {
		below := 0.0
		for _, step := range column {
			step.middle = below + step.above()
			below = step.middle + step.below() + step.gap()
		}
	}
	for round := range 24 {
		forward := round%2 == 1
		for index := range columns {
			if !forward {
				index = len(columns) - 1 - index
			}
			wanted := make([]float64, len(columns[index]))
			for row, step := range columns[index] {
				lanes, sum := step.in, 0.0
				if !forward {
					lanes = step.out
				}
				for _, lane := range lanes {
					if forward {
						sum += lane.from.middle + lane.port
					} else {
						sum += lane.to.middle - lane.port
					}
				}
				wanted[row] = step.middle
				if len(lanes) > 0 {
					wanted[row] = sum / float64(len(lanes))
				}
			}
			settleColumn(columns[index], wanted)
		}
	}
}

// settleColumn puts each step as near to where it wants to be as the order and
// the room between them allow: steps that want the same room move as one block
// around their mean.
func settleColumn(column []*place, wanted []float64) {
	type block struct {
		sum   float64
		count int
	}
	offsets := make([]float64, len(column))
	var blocks []block
	for row, step := range column {
		if row > 0 {
			above := column[row-1]
			offsets[row] = offsets[row-1] + above.below() + math.Max(above.gap(), step.gap()) + step.above()
		}
		blocks = append(blocks, block{sum: wanted[row] - offsets[row], count: 1})
		for len(blocks) > 1 {
			last, before := blocks[len(blocks)-1], blocks[len(blocks)-2]
			if before.sum/float64(before.count) < last.sum/float64(last.count) {
				break
			}
			blocks = append(blocks[:len(blocks)-2], block{sum: before.sum + last.sum, count: before.count + last.count})
		}
	}
	row := 0
	for _, each := range blocks {
		for range each.count {
			column[row].middle = each.sum/float64(each.count) + offsets[row]
			row++
		}
	}
}

// placeColumns puts each column right of the tiles and labels of the one
// before, and right of what hangs under an earlier step where that reaches the
// same height.
func placeColumns(columns [][]*place) {
	x := 0.0
	var earlier []*place
	for _, column := range columns {
		for _, step := range column {
			for _, hub := range earlier {
				if hub.middle+hub.below()+rowGap > step.middle-step.above() && step.middle+step.below()+rowGap > hub.middle+hub.height/2 {
					x = math.Max(x, hub.x+hub.spread()+columnGap)
				}
			}
		}
		next := x
		for _, step := range column {
			if step.x = x; step.node == nil {
				continue
			}
			next = math.Max(next, x+step.width+step.extra+columnGap)
			if len(step.attached) > 0 {
				earlier = append(earlier, step)
			}
		}
		x = math.Max(next, x+tileWidth+columnGap)
	}
}

func (each *place) above() float64 { return each.height / 2 }

// below is how far the step, its name and what hangs under it reach down.
func (each *place) below() float64 {
	if each.node == nil {
		return 0
	}
	deepest := 0.0
	for _, sub := range each.attached {
		deepest = math.Max(deepest, slotGap+sub.height/2+sub.below())
	}
	return each.height/2 + math.Max(nameBelow, deepest)
}

func (each *place) gap() float64 {
	if each.node == nil {
		return rowGap / 2
	}
	return rowGap
}

// spread is the width of the step with what hangs under it.
func (each *place) spread() float64 {
	wide := 0.0
	for _, sub := range each.attached {
		wide += math.Max(subPitch, sub.spread())
	}
	return math.Max(each.width, wide)
}

// settle places what hangs under a step, once it stands itself.
func (each *place) settle() {
	each.set = true
	x := each.x
	for _, sub := range each.attached {
		sub.x, sub.middle = x, each.middle+each.height/2+slotGap+sub.height/2
		sub.settle()
		x += math.Max(subPitch, sub.spread())
	}
}

// saved is the height of the tile as its position is saved. One that grew for
// its outputs grew as much above that place as below.
func (each *place) saved() float64 {
	if len(each.outputs) <= portsOnTile {
		return each.height
	}
	if each.width > tileWidth {
		return hubHeight
	}
	return tileHeight
}

// write stores the positions, and moves each note as far as the nodes it stood
// behind moved on average.
func write(nodes []map[string]any, places []*place) (moved bool) {
	places = slices.DeleteFunc(places, func(each *place) bool { return !each.set })
	type corner struct{ x, y float64 }
	was, is := corner{math.Inf(1), math.Inf(1)}, corner{math.Inf(1), math.Inf(1)}
	for _, each := range places {
		left, top := positionOf(each.node)
		was = corner{math.Min(was.x, left), math.Min(was.y, top)}
		is = corner{math.Min(is.x, math.Round(each.x)), math.Min(is.y, math.Round(each.middle-each.saved()/2))}
	}
	type move struct{ left, top, right, bottom, x, y float64 }
	moves := make([]move, 0, len(places))
	for _, each := range places {
		left, top := positionOf(each.node)
		x, y := math.Round(each.x)+was.x-is.x, math.Round(each.middle-each.saved()/2)+was.y-is.y
		moves = append(moves, move{left: left, top: top, right: left + each.width, bottom: top + each.saved(), x: x - left, y: y - top})
		moved = setPosition(each.node, x, y) || moved
	}
	for _, node := range nodes {
		if text(node["type"]) != annotationType {
			continue
		}
		left, top := positionOf(node)
		parameters := object(node["parameters"])
		right, bottom := left+size(parameters["width"], 240), top+size(parameters["height"], 160)
		x, y, covered := 0.0, 0.0, 0.0
		for _, each := range moves {
			if left < each.right && each.left < right && top < each.bottom && each.top < bottom {
				x, y, covered = x+each.x, y+each.y, covered+1
			}
		}
		if covered > 0 {
			moved = setPosition(node, math.Round(left+x/covered), math.Round(top+y/covered)) || moved
		}
	}
	return moved
}

func positionOf(node map[string]any) (x, y float64) {
	position := object(node["position"])
	return size(position["x"], 0), size(position["y"], 0)
}

func setPosition(node map[string]any, x, y float64) bool {
	if left, top := positionOf(node); left == x && top == y {
		return false
	}
	node["position"] = map[string]any{"x": number(x), "y": number(y)}
	return true
}

func number(value float64) json.Number {
	if value == 0 {
		value = 0 // not -0
	}
	return json.Number(strconv.FormatFloat(value, 'f', -1, 64))
}

// size reads a number of the document, or what stands in for one.
func size(value any, otherwise float64) float64 {
	if written, ok := value.(json.Number); ok {
		if found, err := written.Float64(); err == nil {
			return found
		}
	}
	return otherwise
}
