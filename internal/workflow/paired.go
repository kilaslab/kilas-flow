package workflow

// Passed is the nodes in Between.
func (paired *PairedItem) Passed() []string {
	if paired.Between == nil {
		return nil
	}
	return *paired.Between
}

// MadeFrom is the PairedItem of an item that node nodeID made from item, which was
// at index of its input. Items made from the same one may share it.
func MadeFrom(nodeID string, item Item, index int) *PairedItem {
	if item.Paired != nil && !item.Paired.Lost {
		inherited := *item.Paired
		return &inherited
	}
	if item.Paired != nil && len(item.Paired.From) > 0 {
		// The origin was lost upstream, but the hop to the item itself is still
		// exact, and `$('X').item` walks it. It stays lost: outputs that are kept for
		// another run have no hops, and there this node is no origin to go by.
		return &PairedItem{Lost: true, From: item.Paired.From}
	}
	return &PairedItem{SourceNodeID: nodeID, SourcePort: "main", ItemIndex: index}
}

// PairMade stamps what node nodeID made from several items with the item each came
// from: made up to ends[0] from the first, from there up to ends[1] from the second,
// and so on. What comes after the last end came from none of them.
//
// One item for each is left to the runner, which then pairs by position, and so is
// what came from a single item. An item that has a PairedItem keeps it.
func PairMade(nodeID string, items, made []Item, ends []int) {
	if len(items) < 2 {
		return
	}
	oneEach := len(made) == len(items)
	for index, end := range ends {
		oneEach = oneEach && end == index+1
	}
	if oneEach {
		return
	}
	start := 0
	for index, end := range ends {
		var paired *PairedItem
		for at := start; at < end; at++ {
			if made[at].Paired != nil {
				continue
			}
			if paired == nil {
				paired = MadeFrom(nodeID, items[index], index)
			}
			made[at].Paired = paired
		}
		start = end
	}
	for at := start; at < len(made); at++ {
		if made[at].Paired == nil {
			made[at].Paired = &PairedItem{Lost: true}
		}
	}
}
